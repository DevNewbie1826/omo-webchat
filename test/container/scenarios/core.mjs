import { expect } from "bun:test";
import {
  ChatSocket,
  assertChatToolResult,
  createChat,
  waitForProject,
} from "../client.mjs";
import { person, refreshSessions, rootExec } from "../fixture.mjs";
import { queueModelScript } from "../runtime.mjs";

export async function authMethods(fixture) {
  const { response, payload } = await fixture.suite.webchat.json("/api/auth/methods");
  expect(response.status).toBe(200);
  expect(payload.oidc).toBe(true);
}

export async function accountsAndRestart(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const c = person(fixture, "C");
  const ownA = await a.client.json("/api/workspaces");
  const ownB = await b.client.json("/api/workspaces");
  const ownC = await c.client.json("/api/workspaces");
  expect(ownA.payload.find((row) => row.id === fixture.pa.id)?.role).toBe("owner");
  expect(ownB.payload.find((row) => row.id === fixture.pb.id)?.role).toBe("owner");
  expect(ownC.payload.find((row) => row.id === fixture.pc.id)?.role).toBe("owner");
  expect(ownA.payload.some((row) => row.id === fixture.pb.id)).toBe(false);
  expect(ownB.payload.some((row) => row.id === fixture.pa.id)).toBe(false);
  expect(ownA.payload.some((row) => row.id === fixture.pc.id)).toBe(false);
  expect(ownB.payload.some((row) => row.id === fixture.pc.id)).toBe(false);
  expect(ownC.payload.some((row) => row.id === fixture.pa.id)).toBe(false);
  expect(ownC.payload.some((row) => row.id === fixture.pb.id)).toBe(false);
  const projectRootListing = await userExec(fixture, a, "ls -A /projects");
  expect(projectRootListing.exitCode).not.toBe(0);
  expect(projectRootListing.stderr).toContain("Permission denied");

  const users = [a, b, c];
  const before = await Promise.all(users.map(async (user) => {
    const account = await fixture.suite.exec("getent", "passwd", user.account);
    expect(account.exitCode).toBe(0);
    const uid = Number(account.stdout.split(":")[2]);
    expect(uid).toBeGreaterThanOrEqual(20000);
    expect(uid).toBeLessThanOrEqual(59999);
    return uid;
  }));
  expect(new Set(before).size).toBe(3);

  const file = `${fixture.pa.path}/uid-persisted.txt`;
  const write = await userExec(fixture, a, `printf row37-acl-check > '${file}'`);
  expect(write.exitCode).toBe(0);
  const restart = await fixture.suite.compose(["restart", "webchat"]);
  expect(restart.exitCode).toBe(0);
  const healthy = await fixture.suite.compose(["up", "--wait", "--wait-timeout", "120"]);
  expect(healthy.exitCode).toBe(0);
  await refreshSessions(fixture);

  const after = await Promise.all(users.map(async (user) => {
    const account = await fixture.suite.exec("getent", "passwd", user.account);
    expect(account.exitCode).toBe(0);
    return Number(account.stdout.split(":")[2]);
  }));
  expect(after).toEqual(before);
  await waitForProject(fixture.suite, a.client, fixture.pa.id, "ready");
  await waitForProject(fixture.suite, b.client, fixture.pb.id, "ready");
  await waitForProject(fixture.suite, c.client, fixture.pc.id, "ready");
  const denied = await userExec(fixture, b, `cat '${file}'`);
  expect(denied.exitCode).not.toBe(0);
}

export async function projectFileIsolation(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const secret = "row37-private-project-payload";
  const file = `${fixture.pa.path}/secret.txt`;
  fixture.secretFile = file;
  fixture.secret = secret;
  const write = await userExec(fixture, a, `printf '${secret}' > '${file}'`);
  expect(write.exitCode).toBe(0);

  const projectAChat = await createChat(a.client, fixture.pa.id, "owner ACL probe");
  const projectBChat = await createChat(b.client, fixture.pb.id, "follower ACL probe");
  expect(projectAChat.engineOwner).toBe(a.userId);
  expect(projectBChat.engineOwner).toBe(b.userId);
  const persistedWorkspace = await a.client.json("/api/workspaces");
  const persistedProjectA = persistedWorkspace.payload.find((row) => row.id === fixture.pa.id);
  const persistedChatA = persistedProjectA?.chats.find((chat) => chat.id === projectAChat.id);
  expect(persistedChatA?.engineOwner).toBe(a.userId);
  fixture.pbChat = projectBChat;
  const deniedProbe = {
    id: "scenario-2-b-denied",
    command: `id -un && cat '${file}'`,
    expectedResult: "Permission denied",
    expectedAccount: b.account,
    completion: "row37-denied-as-expected",
    failureCompletion: "row37-acl-violation",
  };
  const widenAcl = process.env.ROW37_ACL_SENSITIVITY === "1";
  if (widenAcl) {
    const opened = await rootExec(fixture.suite, `chmod o+rx '${fixture.pa.path}' && chmod o+r '${file}'`);
    expect(opened.exitCode).toBe(0);
  }
  try {
    await exerciseTool(fixture, {
      user: b, projectId: fixture.pb.id, chatId: projectBChat.id, script: deniedProbe,
    });
  } finally {
    if (widenAcl) {
      const restored = await rootExec(fixture.suite, `chmod o-rx '${fixture.pa.path}' && chmod o-r '${file}'`);
      expect(restored.exitCode).toBe(0);
    }
  }
  await exerciseTool(fixture, {
    user: a,
    projectId: fixture.pa.id,
    chatId: projectAChat.id,
    script: {
      id: "scenario-2-a-allowed",
      command: `id -un && cat '${file}'`,
      expectedResult: secret,
      expectedAccount: a.account,
      completion: "row37-owner-read-confirmed",
      failureCompletion: "row37-owner-read-failed",
    },
  });
}

export async function exerciseTool(fixture, probe) {
  const reset = await fetch(`${fixture.suite.modelOrigin}/__reset`, { method: "POST" });
  expect(reset.status).toBe(204);
  await queueModelScript(fixture.suite, {
    ...probe.script,
    authorization: `Bearer row37-direct-provider-key-${probe.user.account}`,
  });
  const socket = new ChatSocket(probe.user.client);
  try {
    await socket.connect();
    expect(await socket.bind(probe.projectId, probe.chatId)).toMatchObject({ type: "ready" });
    await socket.setModel();
    socket.sendPrompt(probe.chatId, `Run scripted isolation probe ${probe.script.id}`);
    const { result, requests } = await assertChatToolResult(
      fixture.suite, socket, probe.script,
    );
    expect(requests.length).toBe(2);
    expect(result).toContain(probe.script.expectedResult);
    if (typeof probe.script.expectedAccount === "string") {
      expect(result).toContain(probe.script.expectedAccount);
    }
  } finally {
    socket.close();
  }
}

async function userExec(fixture, user, command) {
  return fixture.suite.compose([
    "exec", "-T", "--user", user.account, "webchat", "bash", "-lc", command,
  ]);
}
