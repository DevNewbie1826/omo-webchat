import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CHAT_WIRE_VERSION, connectChat } from "./chatWs";
import { FakeWebSocket } from "./chatWs.connector.support";

describe("connectChat server-side backpressure", () => {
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
  });

  it("handles a slow-consumer detach as a plain close: report, drop sends, reconnect", async () => {
    const onClose = vi.fn();
    conn = connectChat({ onOpen: () => undefined, onFrame: () => undefined, onClose });
    const first = FakeWebSocket.instances[0];
    first?.serverOpen();

    // The server detaches this subscriber because ITS outbound queue overflowed
    // (invariant 12). From the client this is indistinguishable from any close:
    // no client-side queue draining, just report and re-enter backoff.
    first?.serverClose(1011);
    expect(onClose).toHaveBeenCalledExactlyOnceWith(1011, 1);
    expect(conn.send({ type: "ping" })).toBe(false);
    const firstSentCount = first?.sent.length ?? 0;

    // The reconnect produces a fresh socket; nothing was queued onto the dead
    // one between close and reopen.
    await vi.advanceTimersByTimeAsync(1000);
    const second = FakeWebSocket.instances[1];
    second?.serverOpen();
    expect(FakeWebSocket.instances).toHaveLength(2);
    expect(first?.sent).toHaveLength(firstSentCount); // dead socket untouched
    expect(JSON.parse(second?.sent[0] ?? "{}")).toEqual({ type: "hello", version: CHAT_WIRE_VERSION });
  });

  it("keeps the create rebind across a slow-consumer close too", async () => {
    const create = { type: "chat.create", wsId: "ws-1", chatId: "chat-1" } as const;
    conn = connectChat({ onOpen: () => conn?.send(create), onFrame: () => undefined });
    const first = FakeWebSocket.instances[0];
    first?.serverOpen();
    first?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });

    first?.serverClose(1008);
    await vi.advanceTimersByTimeAsync(2000);
    const second = FakeWebSocket.instances[1];
    second?.serverOpen();
    second?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });

    const creates = (second?.sent ?? [])
      .map((raw) => JSON.parse(raw) as { type: string })
      .filter((frame) => frame.type === "chat.create");
    expect(creates).toEqual([create]);
  });
});
