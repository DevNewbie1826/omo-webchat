import { expect, test } from "bun:test";
import { startFakeModelServer } from "./fake-model.mjs";

function events(response) {
  return response.text().then((body) => body
    .split("\n")
    .filter((line) => line.startsWith("data: "))
    .map((line) => line.slice(6))
    .filter((data) => data !== "[DONE]")
    .map((data) => JSON.parse(data)));
}

test("scripts an Omo eval call and records the fake authorization header", async () => {
  const fixture = await startFakeModelServer(0);
  const command = "printf 'scripted output'";
  const userMessage = "row37 fake-model fixture request unit-script";

  try {
    const queued = await fetch(`${fixture.url}/__script`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        id: "unit-script",
        authorization: "Bearer fake-model-test-key",
        command,
        marker: "unit-marker",
        expectedResult: "scripted output",
        completion: "fake model completed",
      }),
    });
    expect(queued.status).toBe(202);

    const watchRegistration = await fetch(`${fixture.url}/__watch`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ scriptId: "unit-script" }),
    });
    expect(watchRegistration.status).toBe(202);
    const { watchId } = await watchRegistration.json();
    const watchedResponse = await fetch(`${fixture.url}/__watch/${watchId}`);
    expect(watchedResponse.status).toBe(200);
    const watchedRequests = watchedResponse.json();

    const toolResponse = await fetch(`${fixture.url}/v1/chat/completions`, {
      method: "POST",
      headers: {
        authorization: "Bearer fake-model-test-key",
        "content-type": "application/json",
      },
      body: JSON.stringify({
        model: "fake-model",
        stream: true,
        messages: [{ role: "user", content: userMessage }],
      }),
    });
    const toolEvents = await events(toolResponse);
    const toolCall = toolEvents[0]?.choices[0]?.delta.tool_calls[0];
    if (toolCall === undefined) throw new Error("Missing scripted eval tool call");
    const evalArguments = JSON.parse(toolCall.function.arguments);

    expect(toolResponse.status).toBe(200);
    expect(toolEvents[0]?.model).toBe("fake-model");
    expect(toolEvents[0]?.created).toBe(1);
    expect(toolCall).toMatchObject({ type: "function", function: { name: "eval" } });
    expect(evalArguments).toMatchObject({ language: "js" });
    if (typeof evalArguments !== "object" || evalArguments === null || !("code" in evalArguments)) {
      throw new Error("Missing eval code payload");
    }
    expect(evalArguments.code).toContain("tool.bash");
    expect(evalArguments.code).toContain(command);
    expect(toolEvents[1]?.choices[0]?.finish_reason).toBe("tool_calls");
    expect(toolEvents[1]?.usage).toEqual({
      prompt_tokens: 1,
      completion_tokens: 1,
      total_tokens: 2,
    });

    const completionResponse = await fetch(`${fixture.url}/v1/chat/completions`, {
      method: "POST",
      headers: {
        authorization: "Bearer fake-model-test-key",
        "content-type": "application/json",
      },
      body: JSON.stringify({
        model: "fake-model",
        stream: true,
        messages: [
          { role: "user", content: userMessage },
          { role: "assistant", tool_calls: [toolCall] },
          { role: "tool", tool_call_id: toolCall.id, content: "scripted output\n" },
        ],
      }),
    });
    const completionEvents = await events(completionResponse);
    expect(completionResponse.status).toBe(200);
    expect(completionEvents[0]?.model).toBe("fake-model");
    expect(completionEvents[0]?.choices[0]?.delta.content).toBe("fake model completed");
    expect(completionEvents[1]?.choices[0]?.finish_reason).toBe("stop");
    expect(completionEvents[1]?.usage).toEqual({
      prompt_tokens: 1,
      completion_tokens: 1,
      total_tokens: 2,
    });

    const recorded = await (await fetch(`${fixture.url}/__requests`)).json();
    expect(recorded.map((request) => request.authorization)).toEqual([
      "Bearer fake-model-test-key",
      "Bearer fake-model-test-key",
    ]);
    expect(recorded.map((request) => request.messageRoles)).toEqual([
      ["user"],
      ["user", "assistant", "tool"],
    ]);
    expect((await watchedRequests).map((request) => request.scriptId)).toEqual([
      "unit-script",
      "unit-script",
    ]);
  } finally {
    await new Promise((resolve, reject) => {
      fixture.server.close((error) => error ? reject(error) : resolve());
    });
  }
});

test("routes queued scripts by authorization regardless of request arrival order", async () => {
  const fixture = await startFakeModelServer(0);
  const scripts = [
    { id: "script-alpha", authorization: "Bearer key-alpha", command: "printf alpha" },
    { id: "script-beta", authorization: "Bearer key-beta", command: "printf beta" },
  ];

  try {
    for (const script of scripts) {
      const queued = await fetch(`${fixture.url}/__script`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(script),
      });
      expect(queued.status).toBe(202);
    }

    for (const script of [...scripts].reverse()) {
      const response = await fetch(`${fixture.url}/v1/chat/completions`, {
        method: "POST",
        headers: {
          authorization: script.authorization,
          "content-type": "application/json",
        },
        body: JSON.stringify({
          model: "fake-model",
          stream: true,
          messages: [{ role: "user", content: `Run ${script.id}` }],
        }),
      });
      const chunks = await events(response);
      const toolCall = chunks[0]?.choices[0]?.delta.tool_calls[0];
      if (toolCall === undefined) throw new Error(`Missing tool call for ${script.id}`);
      const args = JSON.parse(toolCall.function.arguments);

      expect(response.status).toBe(200);
      expect(toolCall.id).toBe(`call-${script.id}`);
      expect(args.code).toContain(script.command);
    }
  } finally {
    await new Promise((resolve, reject) => {
      fixture.server.close((error) => error ? reject(error) : resolve());
    });
  }
});

test("keeps an account-scoped script for its prompt instead of startup onboarding", async () => {
  const fixture = await startFakeModelServer(0);
  const script = {
    id: "scripted-user-prompt",
    authorization: "Bearer account-key",
    command: "printf scripted",
  };

  try {
    const queued = await fetch(`${fixture.url}/__script`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(script),
    });
    expect(queued.status).toBe(202);

    const bootstrapResponse = await fetch(`${fixture.url}/v1/chat/completions`, {
      method: "POST",
      headers: {
        authorization: script.authorization,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        model: "fake-model",
        stream: true,
        messages: [{ role: "user", content: "Read the onboarding skill and greet the user" }],
      }),
    });
    const bootstrapEvents = await events(bootstrapResponse);
    expect(bootstrapEvents[0]?.choices[0]?.delta.tool_calls).toBeUndefined();
    expect(bootstrapEvents[1]?.choices[0]?.finish_reason).toBe("stop");

    const promptResponse = await fetch(`${fixture.url}/v1/chat/completions`, {
      method: "POST",
      headers: {
        authorization: script.authorization,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        model: "fake-model",
        stream: true,
        messages: [{ role: "user", content: `Run ${script.id}` }],
      }),
    });
    const promptEvents = await events(promptResponse);
    expect(promptEvents[0]?.choices[0]?.delta.tool_calls[0]?.id).toBe(`call-${script.id}`);
  } finally {
    await new Promise((resolve, reject) => {
      fixture.server.close((error) => error ? reject(error) : resolve());
    });
  }
});
