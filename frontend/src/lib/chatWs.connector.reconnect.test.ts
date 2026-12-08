import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CHAT_WIRE_VERSION, connectChat } from "./chatWs";
import { FakeWebSocket } from "./chatWs.connector.support";

describe("connectChat reconnect re-bind", () => {
  let conn: ReturnType<typeof connectChat> | null = null;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.useFakeTimers();
  });

  afterEach(() => {
    conn?.close();
    conn = null;
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  const clientFrames = (socket: FakeWebSocket | undefined): unknown[] =>
    (socket?.sent ?? []).map((raw) => JSON.parse(raw));

  it("replays the last chat.create after the reconnect handshake", async () => {
    const create = { type: "chat.create", wsId: "ws-1", chatId: "chat-1" } as const;
    const onOpen = vi.fn(() => {
      // Consumer rebinds itself on every open (features behavior) except on
      // the reconnect below, proving the connector covers the gap.
      if (FakeWebSocket.instances.length === 1) conn?.send(create);
    });
    conn = connectChat({ onOpen, onFrame: () => undefined });

    const first = FakeWebSocket.instances[0];
    first?.serverOpen();
    expect(clientFrames(first)).toEqual([
      { type: "hello", version: CHAT_WIRE_VERSION },
      create,
    ]);

    // Clean server drop -> capped backoff (1s) -> replacement socket.
    first?.serverClose(1006);
    await vi.advanceTimersByTimeAsync(1000);
    const second = FakeWebSocket.instances[1];
    second?.serverOpen();
    // Consumer sends nothing this time; the connector replays after hello.
    second?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });

    expect(clientFrames(second)).toEqual([
      { type: "hello", version: CHAT_WIRE_VERSION },
      create,
    ]);
  });

  it("does not double-send chat.create when the consumer already rebinds on open", async () => {
    const create = { type: "chat.create", wsId: "ws-1", chatId: "chat-1" } as const;
    conn = connectChat({
      onOpen: () => conn?.send(create),
      onFrame: () => undefined,
    });

    const first = FakeWebSocket.instances[0];
    first?.serverOpen();
    first?.serverClose(1006);
    await vi.advanceTimersByTimeAsync(1000);
    const second = FakeWebSocket.instances[1];
    second?.serverOpen();
    second?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });

    // Exactly one create per connection: the consumer's own onOpen send
    // satisfies the re-bind, so the connector stays out of the way.
    const creates = clientFrames(second).filter((frame) =>
      typeof frame === "object" && frame !== null && "type" in frame && frame["type"] === "chat.create");
    expect(creates).toEqual([create]);
  });

  it("relies on snapshot-then-live ordering: no synthetic frames after rebind", async () => {
    const onFrame = vi.fn();
    conn = connectChat({ onOpen: () => conn?.send({ type: "chat.create", wsId: "ws-1", chatId: "chat-1" }), onFrame });
    const first = FakeWebSocket.instances[0];
    first?.serverOpen();
    first?.serverClose(1006);
    await vi.advanceTimersByTimeAsync(1000);
    FakeWebSocket.instances[1]?.serverOpen();

    // The connector adds nothing to the inbound path: the server's snapshot
    // (entries/extensionEvent replay) then live frames arrive as-is.
    FakeWebSocket.instances[1]?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });
    FakeWebSocket.instances[1]?.serverSend({ type: "entries", sessionId: "chat-1", entries: [], final: true });
    FakeWebSocket.instances[1]?.serverSend({ type: "run.started", sessionId: "chat-1" });

    const frameTypes = onFrame.mock.calls.flatMap(([frame]) =>
      typeof frame === "object" && frame !== null && "type" in frame && typeof frame["type"] === "string"
        ? [frame["type"]]
        : [],
    );
    expect(frameTypes).toEqual(["entries", "run.started"]);
  });
});
