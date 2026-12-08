import { once } from "node:events";
import { createServer } from "node:http";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

const DEFAULT_SCRIPT = {
  id: "row37-default",
  summary: "Run the row-37 container isolation probe",
  marker: "row37-default-result",
  completion: "fake model completed",
};

function sendEvent(response, payload) {
  response.write(`data: ${JSON.stringify(payload)}\n\n`);
}

function toolCallResponse(script, model) {
  const code = [
    `const result = await tool.bash({ command: ${JSON.stringify(script.command)} });`,
    `print(JSON.stringify({ marker: ${JSON.stringify(script.marker)}, result }));`,
  ].join("\n");
  const args = JSON.stringify({
    language: "js",
    summary: script.summary,
    code,
  });
  const callId = `call-${script.id}`;
  return [
    {
      id: `chatcmpl-${script.id}`,
      object: "chat.completion.chunk",
      created: 1,
      model,
      choices: [{
        index: 0,
        delta: {
          role: "assistant",
          tool_calls: [{
            index: 0,
            id: callId,
            type: "function",
            function: { name: "eval", arguments: args },
          }],
        },
        finish_reason: null,
      }],
    },
    {
      id: `chatcmpl-${script.id}`,
      object: "chat.completion.chunk",
      created: 1,
      model,
      choices: [{ index: 0, delta: {}, finish_reason: "tool_calls" }],
      usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
    },
  ];
}

function completionResponse(script, toolResult, model) {
  const matches = script.expectedResult === undefined
    || toolResult.includes(script.expectedResult);
  const content = matches ? script.completion : script.failureCompletion;
  return [
    {
      id: `chatcmpl-${script.id}-done`,
      object: "chat.completion.chunk",
      created: 1,
      model,
      choices: [{
        index: 0,
        delta: { role: "assistant", content },
        finish_reason: null,
      }],
    },
    {
      id: `chatcmpl-${script.id}-done`,
      object: "chat.completion.chunk",
      created: 1,
      model,
      choices: [{ index: 0, delta: {}, finish_reason: "stop" }],
      usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
    },
  ];
}

async function readBody(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return JSON.parse(Buffer.concat(chunks).toString("utf8"));
}

function parseScript(value, sequence) {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return null;
  const command = value.command;
  if (typeof command !== "string" || command.trim() === "") return null;
  const id = value.id;
  const summary = value.summary;
  const marker = value.marker;
  const completion = value.completion;
  const expectedResult = value.expectedResult;
  const failureCompletion = value.failureCompletion;
  const authorization = value.authorization;
  return {
    id: typeof id === "string" && id !== "" ? id : `row37-${sequence}`,
    summary: typeof summary === "string" && summary !== ""
      ? summary
      : DEFAULT_SCRIPT.summary,
    command,
    marker: typeof marker === "string" && marker !== ""
      ? marker
      : `row37-marker-${sequence}`,
    completion: typeof completion === "string" && completion !== ""
      ? completion
      : DEFAULT_SCRIPT.completion,
    ...(typeof authorization === "string" ? { authorization } : {}),
    ...(typeof expectedResult === "string" ? { expectedResult } : {}),
    failureCompletion: typeof failureCompletion === "string" && failureCompletion !== ""
      ? failureCompletion
      : `row37-result-mismatch-${sequence}`,
  };
}

function messageText(value) {
  return typeof value === "string" ? value : JSON.stringify(value);
}

export async function startFakeModelServer(port, { host = "127.0.0.1" } = {}) {
  const requests = [];
  const scripts = [];
  const activeScripts = new Map();
  const requestWatchers = new Map();
  let scriptSequence = 0;
  let watcherSequence = 0;

  function recordRequest(record) {
    requests.push(record);
    for (const [watchId, watcher] of requestWatchers) {
      if (record.scriptId !== watcher.scriptId) continue;
      watcher.records.push(record);
      if (watcher.records.length < 2) continue;
      if (watcher.response !== null) {
        requestWatchers.delete(watchId);
        watcher.response.end(JSON.stringify(watcher.records));
      }
    }
  }

  const server = createServer(async (request, response) => {
    const path = request.url ?? "/";
    if (request.method === "GET" && path === "/__health") {
      response.writeHead(200, { "content-type": "application/json" });
      response.end(JSON.stringify({ status: "ready" }));
      return;
    }
    if (request.method === "POST" && path === "/__script") {
      let input;
      try {
        input = await readBody(request);
      } catch (error) {
        if (!(error instanceof Error)) throw error;
        response.writeHead(400).end();
        return;
      }
      scriptSequence += 1;
      const script = parseScript(input, scriptSequence);
      if (script === null) {
        response.writeHead(400).end();
        return;
      }
      scripts.push(script);
      response.writeHead(202, { "content-type": "application/json" });
      response.end(JSON.stringify({ queued: scripts.length }));
      return;
    }
    if (request.method === "POST" && path === "/__watch") {
      let input;
      try {
        input = await readBody(request);
      } catch (error) {
        if (!(error instanceof Error)) throw error;
        response.writeHead(400).end();
        return;
      }
      if (typeof input.scriptId !== "string" || input.scriptId === "") {
        response.writeHead(400).end();
        return;
      }
      const watchId = `row37-watch-${++watcherSequence}`;
      requestWatchers.set(watchId, {
        scriptId: input.scriptId,
        records: requests.filter((entry) => entry.scriptId === input.scriptId).slice(0, 2),
        response: null,
      });
      response.writeHead(202, { "content-type": "application/json" });
      response.end(JSON.stringify({ watchId }));
      return;
    }
    if (request.method === "GET" && path.startsWith("/__watch/")) {
      const watchId = path.slice("/__watch/".length);
      const watcher = requestWatchers.get(watchId);
      if (watcher === undefined) {
        response.writeHead(404).end();
        return;
      }
      if (watcher.records.length >= 2) {
        requestWatchers.delete(watchId);
        response.writeHead(200, { "content-type": "application/json" });
        response.end(JSON.stringify(watcher.records));
        return;
      }
      watcher.response = response;
      response.writeHead(200, {
        "content-type": "application/json",
        "cache-control": "no-cache",
        connection: "keep-alive",
      });
      response.on("close", () => {
        if (requestWatchers.get(watchId) === watcher) requestWatchers.delete(watchId);
      });
      response.flushHeaders();
      return;
    }
    if (request.method === "GET" && path === "/__requests") {
      response.writeHead(200, { "content-type": "application/json" });
      response.end(JSON.stringify(requests));
      return;
    }
    if (request.method === "POST" && path === "/__reset") {
      requests.length = 0;
      scripts.length = 0;
      activeScripts.clear();
      for (const watcher of requestWatchers.values()) watcher.response?.destroy();
      requestWatchers.clear();
      response.writeHead(204).end();
      return;
    }
    if (request.method !== "POST") {
      response.writeHead(404).end();
      return;
    }

    let body;
    try {
      body = await readBody(request);
    } catch (error) {
      if (!(error instanceof Error)) throw error;
      response.writeHead(400).end();
      return;
    }
    const messages = Array.isArray(body.messages) ? body.messages : [];
    const serializedBody = JSON.stringify(body);
    const lastUserIndex = messages.findLastIndex(
      (message) => typeof message === "object" && message !== null && message.role === "user",
    );
    const toolResults = lastUserIndex < 0
      ? []
      : messages.slice(lastUserIndex + 1)
        .filter((message) => typeof message === "object" && message !== null && message.role === "tool")
        .map((message) => messageText(message.content ?? ""));
    const hasToolResult = toolResults.length > 0;
    const authorization = request.headers.authorization ?? null;
    const scriptMatches = (candidate) => serializedBody.includes(candidate.id)
      && (candidate.authorization === undefined || candidate.authorization === authorization);
    let script;
    if (hasToolResult) {
      const activeScript = [...activeScripts.values()].find(scriptMatches);
      script = activeScript ?? DEFAULT_SCRIPT;
      if (activeScript !== undefined) activeScripts.delete(activeScript.id);
    } else {
      const scriptIndex = scripts.findIndex(scriptMatches);
      script = scriptIndex < 0 ? DEFAULT_SCRIPT : scripts.splice(scriptIndex, 1)[0];
      if (script !== DEFAULT_SCRIPT) activeScripts.set(script.id, script);
    }
    const model = typeof body.model === "string" ? body.model : "fake";
    recordRequest({
      method: request.method,
      path,
      authorization: request.headers.authorization ?? null,
      model: body.model ?? null,
      stream: body.stream ?? false,
      messageRoles: messages.map((message) => message.role ?? null),
      toolResults,
      scriptId: script.id,
    });

    response.writeHead(200, {
      "content-type": "text/event-stream",
      "cache-control": "no-cache",
      connection: "keep-alive",
    });
    const events = hasToolResult || script === DEFAULT_SCRIPT
      ? completionResponse(script, toolResults.join("\n"), model)
      : toolCallResponse(script, model);
    for (const event of events) sendEvent(response, event);
    response.end("data: [DONE]\n\n");
  });

  server.listen(port, host);
  await once(server, "listening");
  const address = server.address();
  if (address === null || typeof address === "string") {
    throw new Error("Fake model server did not bind a TCP address");
  }
  return {
    server,
    requests,
    url: `http://127.0.0.1:${address.port}`,
  };
}

if (process.argv[1] !== undefined && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  const portArgument = process.argv[2];
  const port = Number(portArgument);
  const host = process.argv[3] ?? process.env["FAKEMODEL_HOST"] ?? "0.0.0.0";
  if (portArgument === undefined || !Number.isInteger(port) || port < 0 || port > 65535) {
    throw new Error("Usage: fake-model.mjs <port> [host]");
  }

  const fixture = await startFakeModelServer(port, { host });
  process.stdout.write(`${JSON.stringify({ listening: fixture.url, host })}\n`);
}
