import { waitForContainerState } from "./runtime.mjs";

export async function createProject(suite, client, name, path) {
  const { response, payload } = await client.json("/api/workspaces", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ name, path }),
  });
  if (response.status !== 201) throw new Error(`Project creation returned ${response.status}`);
  return waitForProject(suite, client, payload.id, "ready");
}

export async function waitForProject(suite, client, id, expectedStatus) {
  await waitForContainerState(suite, "project", id, expectedStatus);
  const { response, payload } = await client.json("/api/workspaces");
  if (!response.ok || !Array.isArray(payload)) {
    throw new Error(`Workspace state request returned ${response.status}`);
  }
  const project = payload.find((row) => row.id === id);
  if (project?.status !== expectedStatus) {
    throw new Error(`Workspace state changed after its ${expectedStatus} event`);
  }
  return project;
}

export async function configureEngine(suite, account) {
  const providerKey = `row37-direct-provider-key-${account}`;
  const source = [
    "const fs = require('node:fs');",
    "const path = require('node:path');",
    "const home = path.join('/home/omo', process.argv[1], '.omo', 'agent');",
    "fs.mkdirSync(home, { recursive: true });",
    "const compat = { supportsDeveloperRole: false, supportsReasoningEffort: false };",
    "fs.writeFileSync(path.join(home, 'settings.json'), JSON.stringify({ defaultProvider: 't40fake', defaultModel: 'fake' }));",
    "fs.writeFileSync(path.join(home, 'models.json'), JSON.stringify({ providers: { t40fake: { baseUrl: 'http://127.0.0.1:18799/v1', api: 'openai-completions', apiKey: " + JSON.stringify(providerKey) + ", compat, models: [{ id: 'fake' }] }, openai: { baseUrl: 'http://127.0.0.1:18799/v1', api: 'openai-completions', compat, models: [{ id: 'fake' }] } } }));",
  ].join("");
  const result = await suite.compose([
    "exec", "-T", "--user", "root", "webchat", "node", "-e", source, account,
  ]);
  if (result.exitCode !== 0) throw new Error("Writing per-user fake-model configuration failed");
}

export async function putSharedCredential(client, key) {
  const response = await client.request("/api/admin/shared-credentials/openai", {
    method: "PUT",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ apiKey: key, baseUrl: "http://127.0.0.1:18799", audience: "all" }),
  });
  if (response.status !== 200) {
    throw new Error(`Shared credential update returned ${response.status}`);
  }
}

export async function createChat(client, projectId, name) {
  const { response, payload } = await client.json(`/api/workspaces/${projectId}/chats`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ name, provider: "omo" }),
  });
  if (response.status !== 201) throw new Error(`Chat creation returned ${response.status}`);
  return payload;
}

export function socketURL(origin) {
  return origin.replace(/^http:/, "ws:") + "/api/v2/ws";
}

export class ChatSocket {
  constructor(client) {
    this.frames = [];
    this.waiters = [];
    this.frameOrder = new WeakMap();
    this.latestFrameOrder = 0;
    this.lastPromptOrder = 0;
    this.chatId = "";
    this.socket = new WebSocket(socketURL(client.origin), {
      headers: { Cookie: client.cookieHeader(), Origin: client.origin },
    });
    this.socket.addEventListener("message", (event) => {
      const frame = JSON.parse(String(event.data));
      this.latestFrameOrder += 1;
      this.frameOrder.set(frame, this.latestFrameOrder);
      this.frames.push(frame);
      this.resolveWaiters(frame);
    });
  }

  async connect() {
    if (this.socket.readyState === WebSocket.CONNECTING) {
      try {
        await withTimeout(new Promise((resolve, reject) => {
          this.socket.addEventListener("open", resolve, { once: true });
          this.socket.addEventListener("error", () => reject(new Error("WebSocket connect failed")), { once: true });
        }), "WebSocket handshake");
      } catch (error) {
        if (!(error instanceof Error)) throw error;
        const frameTypes = this.frames.map((frame) => frame.type).join(",");
        throw new Error(`${error.message} (readyState=${this.socket.readyState}, frames=${frameTypes})`, { cause: error });
      }
    } else if (this.socket.readyState !== WebSocket.OPEN) {
      throw new Error(`WebSocket cannot connect from state ${this.socket.readyState}`);
    }
    await this.next((frame) => frame.type === "hello");
    this.socket.send(JSON.stringify({ type: "hello", version: 4 }));
  }

  async bind(projectId, chatId) {
    this.chatId = chatId;
    this.socket.send(JSON.stringify({ type: "chat.create", wsId: projectId, chatId }));
    const frame = await this.next((candidate) => candidate.type === "ready" || candidate.type === "error");
    if (frame.type === "ready" && frame.sessionId !== chatId) {
      throw new Error(`WebSocket bound ${frame.sessionId} instead of ${chatId}`);
    }
    return frame;
  }

  async setModel(provider = "t40fake", modelId = "fake") {
    const requestId = `row37-model-${crypto.randomUUID()}`;
    this.socket.send(JSON.stringify({
      type: "chat.set",
      sessionId: this.chatId,
      requestId,
      model: { provider, modelId },
    }));
    const ack = await this.next((frame) =>
      frame.type === "ack" && frame.requestId === requestId);
    if (ack.command !== "set_model") throw new Error(`Unexpected model-control acknowledgement ${ack.command}`);
    const result = await this.next((frame) =>
      frame.type === "control.result" && frame.requestId === requestId);
    if (!result.success) throw new Error(`Model selection failed: ${result.message ?? "unknown error"}`);
  }

  sendPrompt(chatId, message) {
    this.lastPromptOrder = this.latestFrameOrder;
    this.socket.send(JSON.stringify({
      type: "chat.send",
      sessionId: chatId,
      requestId: `row37-${crypto.randomUUID()}`,
      run: { kind: "prompt", message },
    }));
  }

  orderOf(frame) {
    return this.frameOrder.get(frame) ?? 0;
  }

  async next(predicate, timeoutMs = 60000) {
    const existing = this.frames.find(predicate);
    if (existing !== undefined) {
      this.frames.splice(this.frames.indexOf(existing), 1);
      return existing;
    }
    return withTimeout(new Promise((resolve) => {
      this.waiters.push({ predicate, resolve });
    }), "WebSocket event", timeoutMs);
  }

  close() {
    this.socket.close(1000, "row37 cleanup");
  }

  resolveWaiters(frame) {
    const pending = this.waiters.splice(0);
    for (const waiter of pending) {
      if (waiter.predicate(frame)) waiter.resolve(frame);
      else this.waiters.push(waiter);
    }
  }
}

export async function assertChatToolResult(suite, socket, script) {
  const expectedFragment = script.expectedResult;
  if (typeof expectedFragment !== "string") {
    throw new Error(`Fake model script ${script.id} has no expected tool result`);
  }
  const watcher = suite.modelScriptWaiters.get(script.id);
  if (watcher === undefined) throw new Error(`Fake model script ${script.id} has no request watcher`);
  let requests;
  try {
    requests = await withTimeout(watcher.requests, `Fake model script ${script.id} requests`, 60000);
  } finally {
    suite.modelScriptWaiters.delete(script.id);
    watcher.cancel();
  }
  if (requests.length !== 2) {
    throw new Error(`Fake model script ${script.id} produced ${requests.length} requests`);
  }
  const runStartOrder = socket.frames
    .filter((frame) => frame.type === "run.started" && frame.sessionId === socket.chatId
      && socket.orderOf(frame) > socket.lastPromptOrder)
    .reduce((latest, frame) => Math.max(latest, socket.orderOf(frame)), socket.lastPromptOrder);
  await socket.next((frame) => frame.type === "run.done" && frame.sessionId === socket.chatId
    && socket.orderOf(frame) > runStartOrder);
  const result = requests.flatMap((request) => request.toolResults ?? []).join("\n");
  if (!result.includes(expectedFragment)) {
    throw new Error(`Tool result for ${script.id} did not include ${JSON.stringify(expectedFragment)}: ${result}`);
  }
  return { requests, result };
}

function withTimeout(promise, label, timeoutMs = 30000) {
  let timer;
  const timeout = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error(`${label} circuit breaker expired`)), timeoutMs);
  });
  return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

