import { expect } from "bun:test";
import {
  ChatSocket,
  assertChatToolResult,
  createChat,
} from "../client.mjs";
import { person } from "../fixture.mjs";
import { queueModelScript } from "../runtime.mjs";

export async function followerCanStreamButCannotSend(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  await addMember(a.client, fixture.pa.id, b.userId, "follower");
  const chat = await createChat(a.client, fixture.pa.id, "follower stream");
  fixture.followerChat = chat;
  await resetModel(fixture);
  await queueModelScript(fixture.suite, {
    id: "scenario-3-stream",
    authorization: `Bearer row37-direct-provider-key-${a.account}`,
    command: "printf row37-follower-stream",
    expectedResult: "row37-follower-stream",
    completion: "row37-follower-stream-complete",
    failureCompletion: "row37-follower-stream-failed",
  });
  const ownerSocket = new ChatSocket(a.client);
  const followerSocket = new ChatSocket(b.client);
  try {
    await ownerSocket.connect();
    await followerSocket.connect();
    expect(await ownerSocket.bind(fixture.pa.id, chat.id)).toMatchObject({ type: "ready" });
    expect(await followerSocket.bind(fixture.pa.id, chat.id)).toMatchObject({ type: "ready" });
    await ownerSocket.setModel();
    ownerSocket.sendPrompt(chat.id, "Run the follower stream probe scenario-3-stream");
    const streamed = await followerSocket.next((frame) =>
      frame.type === "entry.appended" && frame.sessionId === chat.id && frame.role === "assistant"
      && frame.textPrefix.includes("row37-follower-stream-complete"));
    expect(streamed.textPrefix).toContain("row37-follower-stream-complete");
    const { result } = await assertChatToolResult(fixture.suite, ownerSocket, {
      id: "scenario-3-stream",
      expectedResult: "row37-follower-stream",
    });
    expect(result).toContain("row37-follower-stream");
    followerSocket.sendPrompt(chat.id, "Follower send must be rejected");
    expect(await followerSocket.next((frame) =>
      frame.type === "error" && frame.code === "forbidden")).toMatchObject({ code: "forbidden" });
  } finally {
    ownerSocket.close();
    followerSocket.close();
  }
}

export async function promotedEditorUsesChatOwnerEngine(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const promoted = await a.client.request(
    `/api/workspaces/${fixture.pa.id}/members/${encodeURIComponent(`user:${b.userId}`)}`,
    {
      method: "PATCH",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ role: "editor" }),
    },
  );
  expect(promoted.status).toBe(200);
  const chat = await createChat(a.client, fixture.pa.id, "engine owner identity");
  fixture.ownerEngineChat = chat;
  await resetModel(fixture);
  await queueModelScript(fixture.suite, {
    id: "scenario-4-owner-engine",
    authorization: `Bearer row37-direct-provider-key-${a.account}`,
    command: "id -un",
    expectedResult: a.account,
    completion: "row37-owner-engine-confirmed",
    failureCompletion: "row37-wrong-engine-owner",
  });
  const socket = new ChatSocket(b.client);
  try {
    await socket.connect();
    expect(await socket.bind(fixture.pa.id, chat.id)).toMatchObject({ type: "ready" });
    await socket.setModel();
    socket.sendPrompt(chat.id, "Report the OS account running this owner chat scenario-4-owner-engine");
    const { result } = await assertChatToolResult(fixture.suite, socket, {
      id: "scenario-4-owner-engine",
      expectedResult: a.account,
    });
    expect(result).toContain(a.account);
  } finally {
    socket.close();
  }
}

export async function revokedMemberLosesLiveBinding(fixture) {
  const a = person(fixture, "A");
  const b = person(fixture, "B");
  const socket = new ChatSocket(b.client);
  try {
    await socket.connect();
    expect(await socket.bind(fixture.pa.id, fixture.ownerEngineChat.id)).toMatchObject({ type: "ready" });
    const removed = await a.client.request(
      `/api/workspaces/${fixture.pa.id}/members/${encodeURIComponent(`user:${b.userId}`)}`,
      { method: "DELETE" },
    );
    expect(removed.status).toBe(204);
    expect(await socket.next((frame) => frame.type === "error" && frame.code === "access_revoked"))
      .toMatchObject({ code: "access_revoked" });
  } finally {
    socket.close();
  }
}

export async function takeoverMovesEngineOwner(fixture) {
  const a = person(fixture, "A");
  const c = person(fixture, "C");
  const transfer = await a.client.json(`/api/workspaces/${fixture.pa.id}/owner`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ userId: c.userId, keepAs: "editor" }),
  });
  expect(transfer.response.status).toBe(200);
  const takeover = await c.client.json(
    `/api/workspaces/${fixture.pa.id}/chats/${fixture.ownerEngineChat.id}/takeover`,
    { method: "POST" },
  );
  expect(takeover.response.status).toBe(200);
  expect(takeover.payload.engineOwner).toBe(c.userId);
}

async function addMember(client, projectId, userId, role) {
  const response = await client.request(`/api/workspaces/${projectId}/members`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ userId, role }),
  });
  expect(response.status).toBe(201);
}

async function resetModel(fixture) {
  const response = await fetch(`${fixture.suite.modelOrigin}/__reset`, { method: "POST" });
  expect(response.status).toBe(204);
}
