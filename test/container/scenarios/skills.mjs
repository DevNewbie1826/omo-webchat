import { expect } from "bun:test";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { ChatSocket, assertChatToolResult, createChat } from "../client.mjs";
import { person } from "../fixture.mjs";
import { queueModelScript, startFifoGate, waitForContainerState } from "../runtime.mjs";

export async function skillsAreLayeredByScope(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const teamResponse = await a.client.json("/api/teams", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ name: "Row37 A-only skill team" }),
  });
  expect(teamResponse.response.status).toBe(201);
  fixture.teamId = teamResponse.payload.id;
  await installSkill(fixture.admin.client, "global", "global-g", "row37-global-g");
  await installSkill(a.client, `team:${fixture.teamId}`, "team-t", "row37-team-t");
  const globalSkill = `/var/lib/omo-webchat/resources/global/skills/global-g/SKILL.md`;
  const teamSkill = `/var/lib/omo-webchat/resources/teams/${fixture.teamId}/skills/team-t/SKILL.md`;
  const [aGlobal, aTeam, bGlobal, bTeam] = await Promise.all([
    canReadResource(fixture, a.account, globalSkill),
    canReadResource(fixture, a.account, teamSkill),
    canReadResource(fixture, b.account, globalSkill),
    canReadResource(fixture, b.account, teamSkill),
  ]);
  expect(aGlobal.exitCode).toBe(0);
  expect(aTeam.exitCode).toBe(0);
  expect(bGlobal.exitCode).toBe(0);
  expect(bTeam.exitCode).not.toBe(0);
  const stateListing = await fixture.suite.compose([
    "exec", "-T", "--user", a.account, "webchat", "ls", "/var/lib/omo-webchat",
  ]);
  expect(stateListing.exitCode).not.toBe(0);
  await installUserSkillWhileEngineRuns(fixture, a);

  const bChat = await createChat(b.client, fixture.pb.id, "skills scope probe");
  const aSocket = new ChatSocket(a.client);
  const bSocket = new ChatSocket(b.client);
  try {
    await aSocket.connect();
    expect(await aSocket.bind(fixture.pa.id, fixture.ownerEngineChat.id)).toMatchObject({ type: "ready" });
    await bSocket.connect();
    expect(await bSocket.bind(fixture.pb.id, bChat.id)).toMatchObject({ type: "ready" });

    const aCommands = await commandsFor(fixture, a.account);
    const bCommands = await commandsFor(fixture, b.account);
    for (const name of ["row37-global-g", "row37-team-t", "row37-user-u"]) {
      expect(JSON.stringify(aCommands)).toContain(name);
    }
    expect(JSON.stringify(bCommands)).toContain("row37-global-g");
    expect(JSON.stringify(bCommands)).not.toContain("row37-team-t");
    expect(JSON.stringify(bCommands)).not.toContain("row37-user-u");
  } finally {
    aSocket.close();
    bSocket.close();
  }
}

async function installUserSkillWhileEngineRuns(fixture, user) {
  const fifo = `/tmp/row37-skill-release-${crypto.randomUUID()}`;
  const created = await fixture.suite.exec("mkfifo", fifo);
  expect(created.exitCode).toBe(0);
  const owned = await fixture.suite.exec("chown", user.account, fifo);
  expect(owned.exitCode).toBe(0);
  const privateFIFO = await fixture.suite.exec("chmod", "0600", fifo);
  expect(privateFIFO.exitCode).toBe(0);
  const rpcSocket = `/home/omo/${user.account}/.omo/agent/rpc/rpc.sock`;
  const beforeSocket = await fixture.suite.exec("stat", "-c", "%i", rpcSocket);
  expect(beforeSocket.exitCode).toBe(0);
  const previousInode = beforeSocket.stdout.trim();
  const socket = new ChatSocket(user.client);
  let fifoGate;
  let gateReady = false;
  let gateReleased = false;
  try {
    await socket.connect();
    expect(await socket.bind(fixture.pa.id, fixture.ownerEngineChat.id)).toMatchObject({ type: "ready" });
    await socket.setModel();
    await fetch(`${fixture.suite.modelOrigin}/__reset`, { method: "POST" });
    const script = {
      id: "scenario-5-idle-restart",
      authorization: `Bearer row37-direct-provider-key-${user.account}`,
      command: `cat '${fifo}'`,
      expectedResult: "row37-skill-released",
      completion: "row37-skill-restart-turn-complete",
      failureCompletion: "row37-skill-restart-turn-failed",
    };
    await queueModelScript(fixture.suite, script);
    fifoGate = startFifoGate(fixture.suite, fifo);
    socket.sendPrompt(
      fixture.ownerEngineChat.id,
      "Hold this engine busy for resource recomposition scenario-5-idle-restart",
    );
    await fifoGate.waitUntilReady();
    gateReady = true;
    const install = await installSkill(user.client, "user", "user-u", "row37-user-u");
    expect(install.engine).toBe("restart_pending");
    await fifoGate.release("row37-skill-released");
    gateReleased = true;
    await assertChatToolResult(fixture.suite, socket, script);
    socket.close();
    await waitForContainerState(fixture.suite, "socket", rpcSocket, previousInode);
  } finally {
    if (fifoGate !== undefined && !gateReleased) {
      if (gateReady) await fifoGate.release("row37-skill-released");
      else await fifoGate.cancel();
    }
    socket.close();
    await fixture.suite.shell(`rm -f '${fifo}'`);
  }
}

async function installSkill(client, scope, name, skillName) {
  const archive = await skillZip(skillName);
  const form = new FormData();
  form.set("name", name);
  form.set("source", "zip");
  form.set("file", new Blob([archive], { type: "application/zip" }), `${name}.zip`);
  const response = await client.request(`/api/resources/${encodeURIComponent(scope)}/skills`, {
    method: "POST",
    body: form,
  });
  expect(response.status).toBe(200);
  return response.json();
}

async function skillZip(name) {
  const directory = await mkdtemp(join(tmpdir(), "row37-skill-"));
  const markdown = `---\nname: ${name}\ndescription: isolated row37 skill probe\n---\nUse ${name} when present.\n`;
  try {
    await writeFile(join(directory, "SKILL.md"), markdown, { mode: 0o600 });
    const archive = join(directory, "skill.zip");
    const child = Bun.spawn(["zip", "-q", archive, "SKILL.md"], {
      cwd: directory,
      env: process.env,
      stdin: "ignore",
      stdout: "pipe",
      stderr: "pipe",
    });
    const [stderr, exitCode] = await Promise.all([
      new Response(child.stderr).text(),
      child.exited,
    ]);
    if (exitCode !== 0) throw new Error(`Creating skill ZIP failed (${exitCode})`);
    return new Uint8Array(await Bun.file(archive).arrayBuffer());
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
}

async function commandsFor(fixture, account) {
  const socketPath = `/home/omo/${account}/.omo/agent/rpc/rpc.sock`;
  const result = await fixture.suite.compose([
    "exec", "-T", "--user", account, "webchat", "node",
    "/row37/rpc-probe.mjs", "commands", socketPath,
  ]);
  if (result.exitCode !== 0) {
    throw new Error(`RPC get_commands failed (${result.exitCode}): ${result.stderr.trim()}`);
  }
  return JSON.parse(result.stdout);
}

async function canReadResource(fixture, account, path) {
  return fixture.suite.compose([
    "exec", "-T", "--user", account, "webchat", "test", "-r", path,
  ]);
}
