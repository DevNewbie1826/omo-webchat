import { expect } from "bun:test";
import { resolve } from "node:path";
import { ChatSocket, assertChatToolResult, createChat } from "../client.mjs";
import { exerciseTool } from "./core.mjs";
import { person } from "../fixture.mjs";
import { ContainerSuite, containerEnv, queueModelScript, redact } from "../runtime.mjs";

export async function runtimeHardening(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const c = person(fixture, "C");
  const path = fixture.pa.path;
  // B's engine is running before the grant; opening B's chat in PA applies the
  // gained group through the idle-restart path, revocation restarts it at once.
  const socket = new ChatSocket(b.client);
  try {
    await socket.connect();
    expect(await socket.bind(fixture.pb.id, fixture.pbChat.id)).toMatchObject({ type: "ready" });
    await enginePID(fixture, b.account);
  } finally {
    socket.close();
  }

  await addProjectMember(c.client, fixture.pa.id, b.userId, "editor");
  const bProjectAChat = await createChat(b.client, fixture.pa.id, "editor grant probe");
  await exerciseTool(fixture, {
    user: b,
    projectId: fixture.pa.id,
    chatId: bProjectAChat.id,
    script: {
      id: "scenario-9-granted",
      command: `cat '${fixture.secretFile}'`,
      expectedResult: fixture.secret,
      completion: "row37-grant-visible-to-existing-engine",
      failureCompletion: "row37-grant-missing",
    },
  });

  const wrote = await a.client.request(
    `/api/workspaces/${fixture.pa.id}/fs/write?path=f`,
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ content: "initial-a\n" }),
    },
  );
  expect(wrote.status).toBe(204);
  const edited = await b.client.request(
    `/api/workspaces/${fixture.pa.id}/fs/write?path=f`,
    {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ content: "edited-by-b\n" }),
    },
  );
  expect(edited.status).toBe(204);

  const upload = new FormData();
  upload.set("files", new Blob(["row37-web-upload"]), "row37-upload.txt");
  const uploaded = await b.client.json(
    `/api/workspaces/${fixture.pa.id}/chats/${fixture.followerChat.id}/upload`,
    { method: "POST", body: upload },
  );
  expect(uploaded.response.status).toBe(200);
  expect(uploaded.payload.uploaded).toEqual(["row37-upload.txt"]);

  await exerciseTool(fixture, {
    user: a,
    projectId: fixture.pa.id,
    chatId: fixture.followerChat.id,
    script: {
      id: "scenario-9-owner-write",
      command: `cd '${path}' && echo x >> f && printf ROW37-A-WRITE-0`,
      expectedResult: "ROW37-A-WRITE-0",
      completion: "row37-owner-wrote-editor-file",
      failureCompletion: "row37-owner-write-failed",
    },
  });

  const directory = await a.client.json(`/api/workspaces/${fixture.pa.id}/fs/mkdir`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ path: "", name: "row37-web-created" }),
  });
  expect(directory.response.status).toBe(201);
  await exerciseTool(fixture, {
    user: b,
    projectId: fixture.pb.id,
    chatId: fixture.pbChat.id,
    script: {
      id: "scenario-9-web-dir-acl",
      command: `touch '${path}/row37-web-created/b.txt' && printf ROW37-TOUCH-0`,
      expectedResult: "ROW37-TOUCH-0",
      completion: "row37-web-directory-is-group-writable",
      failureCompletion: "row37-web-directory-write-failed",
    },
  });

  await exerciseTool(fixture, {
    user: a,
    projectId: fixture.pa.id,
    chatId: fixture.followerChat.id,
    script: {
      id: "scenario-9-git-init",
      command: `cd '${path}' && git init -q && git config user.name Row37A && git config user.email row37-a@example.test && git commit --allow-empty -m seed && printf ROW37-GIT-INIT-0`,
      expectedResult: "ROW37-GIT-INIT-0",
      completion: "row37-git-repository-ready",
      failureCompletion: "row37-git-init-failed",
    },
  });
  await exerciseTool(fixture, {
    user: b,
    projectId: fixture.pb.id,
    chatId: fixture.pbChat.id,
    script: {
      id: "scenario-9-git-editor",
      command: `cd '${path}' && git commit --allow-empty -m b && printf ROW37-GIT-COMMIT-0`,
      expectedResult: "ROW37-GIT-COMMIT-0",
      completion: "row37-editor-git-commit-succeeded",
      failureCompletion: "row37-editor-git-commit-failed",
    },
  });

  const revoked = await c.client.request(
    `/api/workspaces/${fixture.pa.id}/members/${encodeURIComponent(`user:${b.userId}`)}`,
    { method: "DELETE" },
  );
  expect(revoked.status).toBe(204);
  await exerciseTool(fixture, {
    user: b,
    projectId: fixture.pb.id,
    chatId: fixture.pbChat.id,
    script: {
      id: "scenario-9-revoked",
      command: `cat '${fixture.secretFile}'`,
      expectedResult: "Permission denied",
      completion: "row37-revocation-visible-to-existing-engine",
      failureCompletion: "row37-revoked-access-leaked",
    },
  });

  const transfer = await c.client.request(`/api/workspaces/${fixture.pa.id}/owner`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ userId: a.userId, keepAs: "follower" }),
  });
  expect(transfer.status).toBe(200);
  for (const endpoint of ["goal", "tasks"]) {
    const response = await c.client.request(
      `/api/workspaces/${fixture.pa.id}/chats/${fixture.followerChat.id}/${endpoint}`,
    );
    expect(response.status).toBe(200);
  }

  const remotePassword = await fetch(`${fixture.suite.webchat.origin}/api/login`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ password: containerEnv.TEST_PASSWORD }),
    redirect: "manual",
  });
  expect(remotePassword.status).toBe(404);

  const childScript = {
    id: "scenario-9-disabled-child",
    authorization: `Bearer row37-direct-provider-key-${b.account}`,
    command: "setsid sleep 600 >/dev/null 2>&1 & printf ROW37-CHILD-0",
    expectedResult: "ROW37-CHILD-0",
    completion: "row37-detached-child-started",
    failureCompletion: "row37-detached-child-failed",
  };
  const reset = await fetch(`${fixture.suite.modelOrigin}/__reset`, { method: "POST" });
  expect(reset.status).toBe(204);
  await queueModelScript(fixture.suite, childScript);
  const childSocket = new ChatSocket(b.client);
  try {
    await childSocket.connect();
    expect(await childSocket.bind(fixture.pb.id, fixture.pbChat.id)).toMatchObject({ type: "ready" });
    await childSocket.setModel();
    childSocket.sendPrompt(fixture.pbChat.id, `Run scripted process probe ${childScript.id}`);
    const { result } = await assertChatToolResult(fixture.suite, childSocket, childScript);
    expect(result).toContain(childScript.expectedResult);
  } finally {
    childSocket.close();
  }
  expect((await processLines(fixture, b.account, "sleep 600")).length).toBeGreaterThan(0);
  const disabled = await fixture.admin.client.request(`/api/admin/users/${encodeURIComponent(b.userId)}`, {
    method: "PATCH",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ disabled: true }),
  });
  expect(disabled.status).toBe(200);
  expect(await processIDs(fixture, b.account)).toEqual([]);

  for (let restart = 0; restart < 3; restart += 1) {
    const stopped = await fixture.suite.compose(["restart", "webchat"]);
    expect(stopped.exitCode).toBe(0);
    const ready = await fixture.suite.compose(["up", "--wait", "--wait-timeout", "120"]);
    expect(ready.exitCode).toBe(0);
  }
  const zombies = await fixture.suite.shell("ps -eo stat | awk '$1 ~ /^Z/ { n++ } END { print n + 0 }'");
  expect(zombies.exitCode).toBe(0);
  expect(zombies.stdout.trim()).toBe("0");
  await noACLStartupFailsWithACLMessage();
}

async function addProjectMember(client, projectId, userId, role) {
  const response = await client.request(`/api/workspaces/${projectId}/members`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ userId, role }),
  });
  expect(response.status).toBe(201);
}

async function enginePID(fixture, account) {
  // The engine retitles itself OmO; its MCP helpers are node children.
  const result = await fixture.suite.shell(`pgrep -o -u '${account}' -x OmO`);
  if (result.exitCode !== 0 || result.stdout.trim() === "") {
    const table = await fixture.suite.shell("ps -eo pid,uid,user:20,args");
    throw new Error(`User RPC engine process is unavailable for ${account}:\n${table.stdout}`);
  }
  return result.stdout.trim();
}

async function processIDs(fixture, account) {
  const result = await fixture.suite.shell(`pgrep -u '${account}' || true`);
  if (result.exitCode !== 0) throw new Error("User process lookup failed");
  return result.stdout.split(/\s+/).filter(Boolean);
}

async function processLines(fixture, account, pattern) {
  const result = await fixture.suite.shell(`pgrep -u '${account}' -af '${pattern}' || true`);
  if (result.exitCode !== 0) throw new Error("User process detail lookup failed");
  return result.stdout.split("\n").filter(Boolean);
}

async function noACLStartupFailsWithACLMessage() {
  const noACL = new ContainerSuite();
  noACL.project = `row37-noacl-${crypto.randomUUID().replaceAll("-", "").slice(0, 10)}`;
  noACL.composeFile = resolve(import.meta.dir, "../noacl.compose.yaml");
  try {
    const result = await noACL.compose([
      "up", "--build", "--abort-on-container-exit", "--exit-code-from", "webchat",
    ], { timeout: 30000 });
    const output = redact(`${result.stdout}\n${result.stderr}`);
    expect(result.exitCode).not.toBe(0);
    expect(output).toContain("ACL");
  } finally {
    await noACL.compose(["down", "--volumes", "--remove-orphans"]);
  }
}
