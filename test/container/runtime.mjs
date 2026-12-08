import { createServer } from "node:net";
import { resolve } from "node:path";

export const root = resolve(import.meta.dir, "../..");
export const composeFile = resolve(import.meta.dir, "compose.yaml");
export const containerEnv = Object.freeze({
  TEST_PASSWORD: "row37-container-password",
  OIDC_CLIENT_SECRET: "row37-container-oidc-secret",
});

function parseCookies(response, jar) {
  for (const value of response.headers.getSetCookie()) {
    const pair = value.split(";", 1)[0];
    const separator = pair.indexOf("=");
    if (separator > 0) jar.set(pair.slice(0, separator), pair.slice(separator + 1));
  }
}

export class HttpClient {
  constructor(origin) {
    this.origin = origin;
    this.cookies = new Map();
  }

  async request(path, options = {}) {
    const headers = new Headers(options.headers);
    if (this.cookies.size > 0) {
      headers.set("cookie", [...this.cookies].map(([name, value]) => `${name}=${value}`).join("; "));
    }
    const response = await fetch(new URL(path, this.origin), {
      ...options,
      headers,
      redirect: "manual",
    });
    parseCookies(response, this.cookies);
    return response;
  }

  async json(path, options = {}) {
    const response = await this.request(path, options);
    const payload = await response.json();
    return { response, payload };
  }

  cookieHeader() {
    return [...this.cookies].map(([name, value]) => `${name}=${value}`).join("; ");
  }
}

export class ContainerSuite {
  constructor() {
    const suffix = crypto.randomUUID().replaceAll("-", "").slice(0, 12);
    this.project = `row37-${suffix}`;
    this.webchatPort = 28180;
    this.idpPort = 28181;
    this.modelControlPort = 28199;
    this.webchat = null;
    this.idpOrigin = null;
    this.modelOrigin = null;
    this.started = false;
    this.composeFile = composeFile;
    this.extraComposeFiles = [];
    this.extraEnv = {};
    this.modelScriptWaiters = new Map();
  }

  async start() {
    await assertPortsAvailable([this.webchatPort, this.idpPort, this.modelControlPort]);
    this.webchat = new HttpClient(`http://127.0.0.1:${this.webchatPort}`);
    this.idpOrigin = `http://127.0.0.1:${this.idpPort}`;
    this.modelOrigin = `http://127.0.0.1:${this.modelControlPort}`;
    this.started = true;
    try {
      const started = await this.compose([
        "up", "--detach", "--build", "--wait", "--wait-timeout", "300",
      ]);
      requireSuccess(started, "compose up");
    } catch (error) {
      await this.stop();
      throw error;
    }
  }

  spawn(args, options = {}) {
    return Bun.spawn(["docker",
      "compose", "--project-name", this.project, "--file", this.composeFile,
      ...this.extraComposeFiles.flatMap((file) => ["--file", file]),
      ...args,
    ], {
      cwd: root,
      env: {
        ...process.env,
        ...containerEnv,
        ...this.extraEnv,
      },
      stdin: "ignore",
      stdout: "pipe",
      stderr: "pipe",
      timeout: 900000,
      ...options,
    });
  }

  async compose(args, options = {}) {
    const child = this.spawn(args, options);
    const [stdout, stderr, exitCode] = await Promise.all([
      new Response(child.stdout).text(),
      new Response(child.stderr).text(),
      child.exited,
    ]);
    return { stdout, stderr, exitCode };
  }

  async exec(...args) {
    const result = await this.compose(["exec", "-T", "webchat", ...args]);
    return result;
  }

  async shell(command) {
    return this.exec("bash", "-lc", command);
  }

  async stop() {
    if (!this.started) return;
    const waiters = [...this.modelScriptWaiters.values()];
    for (const waiter of waiters) waiter.cancel();
    this.modelScriptWaiters.clear();
    await Promise.allSettled(waiters.map((waiter) => waiter.requests));
    const result = await this.compose(["down", "--volumes", "--remove-orphans"]);
    this.started = false;
    requireSuccess(result, "compose down");
  }
}

export async function queueModelScript(suite, script) {
  const response = await fetch(`${suite.modelOrigin}/__script`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(script),
  });
  if (response.status !== 202) throw new Error(`Fake model rejected a script (${response.status})`);
  const registration = await fetch(`${suite.modelOrigin}/__watch`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ scriptId: script.id }),
  });
  if (registration.status !== 202) {
    throw new Error(`Fake model rejected a request watch (${registration.status})`);
  }
  const { watchId } = await registration.json();
  const controller = new AbortController();
  const watched = await fetch(`${suite.modelOrigin}/__watch/${watchId}`, { signal: controller.signal });
  if (!watched.ok) throw new Error(`Fake model request watch returned ${watched.status}`);
  suite.modelScriptWaiters.set(script.id, {
    requests: watched.json(),
    cancel: () => controller.abort(),
  });
}

export async function waitForContainerState(suite, mode, ...args) {
  const result = await suite.exec("node", "/row37/wait-state.mjs", mode, ...args);
  requireSuccess(result, `wait for container ${mode} state`);
  return JSON.parse(result.stdout.trim());
}

export function startFifoGate(suite, fifoPath) {
  const controller = new AbortController();
  const child = suite.spawn([
    "exec", "-T", "-i", "webchat", "node", "/row37/hold-fifo.mjs", fifoPath,
  ], {
    stdin: "pipe",
    signal: controller.signal,
    timeout: 120000,
  });
  const reader = child.stdout.getReader();
  const ready = readFifoReady(reader);
  let readyState = "pending";
  let readyError;
  const readySignal = ready.then(
    () => { readyState = "ready"; },
    (error) => { readyState = "failed"; readyError = error; },
  );
  let released = false;

  async function waitUntilReady() {
    await readySignal;
    if (readyState !== "ready") throw readyError;
  }

  return {
    waitUntilReady,
    async release(value) {
      if (released) return;
      await waitUntilReady();
      released = true;
      child.stdin.write(`${value}\n`);
      child.stdin.end();
      const [stderr, exitCode] = await Promise.all([
        new Response(child.stderr).text(),
        child.exited,
      ]);
      if (exitCode !== 0) throw new Error(`FIFO writer exited ${exitCode}: ${redact(stderr)}`);
    },
    async cancel() {
      if (released) return;
      released = true;
      controller.abort();
      child.stdin.end();
      await readySignal;
      await child.exited;
    },
  };
}

async function readFifoReady(reader) {
  const decoder = new TextDecoder();
  let output = "";
  while (!output.includes("\n")) {
    const { value, done } = await reader.read();
    if (done) throw new Error("FIFO writer exited before opening the pipe");
    output += decoder.decode(value, { stream: true });
  }
  const line = output.slice(0, output.indexOf("\n"));
  reader.releaseLock();
  if (line !== "READY") throw new Error(`FIFO writer returned ${line}`);
}

export function requireSuccess(result, label) {
  if (result.exitCode !== 0) {
    const output = redact(`${result.stderr}\n${result.stdout}`);
    throw new Error(`${label} failed with exit ${result.exitCode}: ${output}`);
  }
}

export function redact(value) {
  return value
    .replaceAll(containerEnv.TEST_PASSWORD, "[redacted]")
    .replaceAll(containerEnv.OIDC_CLIENT_SECRET, "[redacted]")
    .replaceAll("row37-shared-provider-key", "[redacted]")
    .replace(/(?:set-cookie|cookie|authorization):[^\r\n]*/gi, "[redacted header]");
}

async function assertPortsAvailable(ports) {
  for (const port of ports) {
    const server = createServer();
    await new Promise((resolve, reject) => {
      server.once("error", (error) => reject(new Error(`Required loopback port ${port} is unavailable`, { cause: error })));
      server.listen(port, "127.0.0.1", resolve);
    });
    await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
  }
}

