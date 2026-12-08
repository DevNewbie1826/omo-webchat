import http from "node:http";

let calls = 0;

const server = http.createServer((request, response) => {
  let body = "";
  request.on("data", (chunk) => {
    body += chunk;
  });
  request.on("end", () => {
    calls += 1;
    const parsed = JSON.parse(body);
    response.writeHead(200, { "content-type": "text/event-stream" });
    const send = (chunk) => response.write(`data: ${JSON.stringify(chunk)}\n\n`);
    const base = {
      id: `t40-${calls}`,
      object: "chat.completion.chunk",
      created: 1,
      model: "fake",
    };
    if (calls % 2 === 1) {
      const args = JSON.stringify({
        language: "js",
        summary: "Read the supervisor-spawned engine environment",
        code: 'const result = await tool.bash({ command: "printf OUT-$(id -u)-$HOME-$TMPDIR" }); print(JSON.stringify(result)); print("t40-bash-marker");',
      });
      send({
        ...base,
        choices: [{
          index: 0,
          delta: {
            role: "assistant",
            tool_calls: [{
              index: 0,
              id: "t40-bash-call",
              type: "function",
              function: { name: "eval", arguments: args },
            }],
          },
          finish_reason: null,
        }],
      });
      send({
        ...base,
        choices: [{ index: 0, delta: {}, finish_reason: "tool_calls" }],
        usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
      });
    } else {
      const sawMarker = JSON.stringify(parsed.messages ?? []).includes("t40-bash-marker");
      send({
        ...base,
        choices: [{
          index: 0,
          delta: { role: "assistant", content: sawMarker ? "done t40" : "tool marker missing" },
          finish_reason: null,
        }],
      });
      send({
        ...base,
        choices: [{ index: 0, delta: {}, finish_reason: "stop" }],
        usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 },
      });
    }
    response.end("data: [DONE]\n\n");
  });
});

server.listen(18799, "127.0.0.1", () => {
  process.stdout.write("fake provider listening\n");
});
