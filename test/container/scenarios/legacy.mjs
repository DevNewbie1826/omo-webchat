import { expect } from "bun:test";
import { chmod, mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  ChatSocket,
  assertChatToolResult,
  createProject,
  putSharedCredential,
} from "../client.mjs";
import { ContainerSuite, queueModelScript } from "../runtime.mjs";
import { signIn } from "../oidc-client.mjs";
import { configureEngine } from "../client.mjs";
import { projectPath } from "../fixture.mjs";

export async function legacyImportSupportsTakeover(fixture) {
  const source = await firstSessionFile(fixture, fixture.people.A.account);
  const temp = await mkdtemp(join(tmpdir(), "row37-legacy-"));
  const stateDir = join(temp, "state");
  const agentDir = join(temp, "agent");
  await mkdir(stateDir);
  await mkdir(join(agentDir, "sessions"), { recursive: true });
  await chmod(temp, 0o755);
  await chmod(stateDir, 0o755);
  await chmod(agentDir, 0o755);
  await chmod(join(agentDir, "sessions"), 0o755);
  try {
    const copiedSession = join(agentDir, "sessions", "legacy-row37.jsonl");
    const copy = await fixture.suite.compose([
      "cp", `webchat:${source}`, copiedSession,
    ]);
    expect(copy.exitCode).toBe(0);
    const rawSession = await Bun.file(copiedSession).text();
    await chmod(copiedSession, 0o444);
    const sessionLines = rawSession.trimEnd().split("\n").map((line) => JSON.parse(line));
    const header = sessionLines[0];
    const durableID = header?.type === "session" && typeof header.id === "string" ? header.id : "";
    const beforeCursor = [...sessionLines].reverse().find((entry) =>
      entry.type === "message" && typeof entry.id === "string")?.id;
    expect(durableID).not.toBe("");
    expect(beforeCursor).toBeDefined();

    const oldProjectPath = "/legacy-projects/row37-legacy";
    const legacyAgentFile = "/host/.omo/agent/sessions/legacy-row37.jsonl";
    const state = {
      workspaces: [{ id: "legacy-row37", name: "Legacy Row37", path: oldProjectPath }],
      chats: {
        "legacy-chat-row37": {
          id: "legacy-chat-row37",
          workspaceId: "legacy-row37",
          cwd: oldProjectPath,
          sessionFile: legacyAgentFile,
          durableSessionId: durableID,
          name: "Imported row37 chat",
          nameSource: "user",
          createdAt: 1,
        },
      },
    };
    await writeFile(join(stateDir, "state-v2.json"), JSON.stringify(state), { mode: 0o444 });

    const suite = new ContainerSuite();
    suite.project = `row37-legacy-${crypto.randomUUID().replaceAll("-", "").slice(0, 10)}`;
    suite.extraComposeFiles = [join(import.meta.dir, "../legacy.override.yaml")];
    suite.extraEnv = {
      LEGACY_STATE_HOST: stateDir,
      LEGACY_AGENT_HOST: agentDir,
    };
    const stoppedMain = await fixture.suite.compose(["stop"]);
    expect(stoppedMain.exitCode).toBe(0);
    try {
      await suite.start();
      const admin = await signIn(suite, "row37-admin", "Row37Admin");
      const bootstrap = await createProject(
        suite, admin.client, "Temporary account bootstrap", projectPath("row37-bootstrap"),
      );
      const removedBootstrap = await admin.client.request(`/api/workspaces/${bootstrap.id}`, {
        method: "DELETE",
      });
      expect(removedBootstrap.status).toBe(204);
      const users = await admin.client.json("/api/admin/users");
      const account = users.payload.find((user) => user.email === "row37-admin@example.test");
      expect(account?.osAccount).toBeTruthy();
      await configureEngine(suite, account.osAccount);
      await putSharedCredential(admin.client, "row37-shared-provider-key");

      const workspaces = await admin.client.json("/api/workspaces");
      const imported = workspaces.payload.find((row) => row.id === "legacy-row37");
      expect(imported?.path).toBe("/projects/row37-legacy");
      expect(imported?.name).toBe("Legacy Row37");
      const takeover = await admin.client.json(
        "/api/workspaces/legacy-row37/chats/legacy-chat-row37/takeover",
        { method: "POST" },
      );
      if (takeover.response.status !== 200) await failWithServerLogs(suite, "Legacy takeover", takeover);
      expect(takeover.payload.engineOwner).toBe(admin.userId);

      const history = await admin.client.json(
        `/api/workspaces/legacy-row37/chats/legacy-chat-row37/history?session=${encodeURIComponent(durableID)}&before=${encodeURIComponent(beforeCursor)}`,
      );
      if (history.response.status !== 200) await failWithServerLogs(suite, "Legacy history", history);
      expect(history.payload.sessionId).toBe(durableID);
      expect(history.payload.entries.length).toBeGreaterThan(0);

      const reset = await fetch(`${suite.modelOrigin}/__reset`, { method: "POST" });
      expect(reset.status).toBe(204);
      const legacyScript = {
        id: "scenario-10-new-turn",
        command: "printf row37-legacy-new-turn",
        expectedResult: "row37-legacy-new-turn",
        completion: "row37-legacy-turn-complete",
        failureCompletion: "row37-legacy-turn-failed",
      };
      await queueModelScript(suite, legacyScript);
      const socket = new ChatSocket(admin.client);
      try {
        await socket.connect();
        expect(await socket.bind("legacy-row37", "legacy-chat-row37")).toMatchObject({ type: "ready" });
        await socket.setModel();
        socket.sendPrompt("legacy-chat-row37", "Run a new turn after legacy takeover scenario-10-new-turn");
        const { result } = await assertChatToolResult(suite, socket, legacyScript);
        expect(result).toContain("row37-legacy-new-turn");
      } finally {
        socket.close();
      }
    } finally {
      await suite.stop();
      const resumedMain = await fixture.suite.compose([
        "up", "--detach", "--wait", "--wait-timeout", "120",
      ]);
      expect(resumedMain.exitCode).toBe(0);
    }
  } finally {
    await rm(temp, { recursive: true, force: true });
  }
}

async function failWithServerLogs(suite, label, result) {
  const logs = await suite.compose(["logs", "--no-color", "--tail", "40", "webchat"]);
  const serverLines = logs.stdout.split("\n").filter((line) => !line.includes("supervisor op") || line.includes('"ok":false'));
  throw new Error(
    `${label} returned ${result.response.status}: ${JSON.stringify(result.payload)}\n${serverLines.join("\n")}`,
  );
}

async function firstSessionFile(fixture, account) {
  const result = await fixture.suite.shell(
    `find '/home/omo/${account}/.omo/agent/sessions' -type f -name '*.jsonl' -print -quit`,
  );
  if (result.exitCode !== 0 || result.stdout.trim() === "") {
    throw new Error("No persisted Omo session is available as a legacy history fixture");
  }
  return result.stdout.trim();
}
