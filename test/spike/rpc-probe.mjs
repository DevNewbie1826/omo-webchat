import fs from "node:fs";
import net from "node:net";

const [mode, socketPath, lateSkillPath] = process.argv.slice(2);
const connection = net.createConnection(socketPath);
let buffer = "";
let sequence = 0;
const responses = new Map();
const events = [];
const listeners = new Map();

connection.on("data", (chunk) => {
  buffer += chunk;
  let newline = buffer.indexOf("\n");
  while (newline >= 0) {
    const line = buffer.slice(0, newline);
    buffer = buffer.slice(newline + 1);
    if (line.trim()) {
      const message = JSON.parse(line);
      if (message.type === "response" && responses.has(message.id)) {
        responses.get(message.id)(message);
        responses.delete(message.id);
      } else {
        events.push(message);
        listeners.get(message.type)?.();
      }
    }
    newline = buffer.indexOf("\n");
  }
});

function request(body) {
  const id = `t40-${++sequence}`;
  connection.write(`${JSON.stringify({ ...body, id })}\n`);
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => {
      responses.delete(id);
      reject(new Error(`timeout waiting for ${body.type}`));
    }, 30000);
    responses.set(id, (message) => {
      clearTimeout(timeout);
      if (!message.success) reject(new Error(message.error ?? `${body.type} failed`));
      else resolve(message);
    });
  });
}

function waitForEvent(type) {
  if (events.some((event) => event.type === type)) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => {
      listeners.delete(type);
      reject(new Error(`timeout waiting for event ${type}`));
    }, 60000);
    listeners.set(type, () => {
      clearTimeout(timeout);
      listeners.delete(type);
      resolve();
    });
  });
}

async function main() {
  await new Promise((resolve, reject) => {
    connection.once("connect", resolve);
    connection.once("error", reject);
  });
  await request({ type: "get_protocol_info" });
  connection.write(`${JSON.stringify({ type: "set_client_info", id: "t40-client", width: 80, capabilities: [] })}\n`);
  const opened = await request({ type: "open_session", cwd: "/projects" });
  const sessionId = opened.data.sessionId;

  if (mode === "reload") {
    const before = await request({ type: "get_commands", sessionId });
    fs.mkdirSync(`${lateSkillPath}/t40-late-skill`, { recursive: true });
    fs.writeFileSync(
      `${lateSkillPath}/t40-late-skill/SKILL.md`,
      "---\nname: t40-late-skill\ndescription: added after engine start\n---\nLate skill.\n",
    );
    const reloaded = await request({ type: "reload", sessionId });
    const after = await request({ type: "get_commands", sessionId });
    const encodedBefore = JSON.stringify(before.data);
    const encodedAfter = JSON.stringify(after.data);
    process.stdout.write(`${JSON.stringify({
      groupSkillAtStart: encodedBefore.includes("t40-group-skill"),
      lateSkillBeforeReload: encodedBefore.includes("t40-late-skill"),
      reloadSuccess: reloaded.success && reloaded.command === "reload",
      groupSkillAfterReload: encodedAfter.includes("t40-group-skill"),
      lateSkillAfterReload: encodedAfter.includes("t40-late-skill"),
    })}\n`);
  } else if (mode === "commands") {
    const result = await request({ type: "get_commands", sessionId });
    process.stdout.write(`${JSON.stringify(result.data)}\n`);
  } else if (mode === "turn") {
    const agentEnd = waitForEvent("agent_end");
    await request({ type: "set_model", sessionId, provider: "t40fake", modelId: "fake" });
    await request({ type: "prompt", sessionId, message: "run the t40 fake-provider marker" });
    await agentEnd;
    const state = await request({ type: "get_state", sessionId });
    const toolEnd = events.findLast((event) => event.type === "tool_execution_end");
    const evalOutput = JSON.stringify(toolEnd?.result ?? null);
    process.stdout.write(`${JSON.stringify({
      sessionFile: state.data.sessionFile,
      toolBashSucceeded: toolEnd?.toolName === "eval" && evalOutput.includes("OUT-21101-"),
      evalOutput,
      providerEvents: events.map((event) => event.type),
    })}\n`);
  } else {
    throw new Error(`unknown probe mode: ${mode}`);
  }
}

try {
  await main();
} finally {
  connection.end();
}
