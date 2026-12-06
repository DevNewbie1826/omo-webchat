import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CHAT_WIRE_VERSION, connectChat } from "./chatWs";
import { FakeWebSocket } from "./chatWs.connector.support";

describe("connectChat R1 unknown-frame drop", () => {
  let conn: ReturnType<typeof connectChat> | null = null;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });

  afterEach(() => {
    conn?.close();
    conn = null;
    vi.unstubAllGlobals();
  });

  it("drops unknown and malformed server frames silently without touching handlers", () => {
    const onFrame = vi.fn();
    const onParseError = vi.fn();
    conn = connectChat({ onFrame, onParseError });
    const socket = FakeWebSocket.instances[0];
    socket?.serverOpen();
    socket?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "v2" });

    // Forward-compatible unknown type, a non-object payload, and a known type
    // with malformed fields: all dropped, none surface as parse errors (a
    // parse error is a JSON-level failure only).
    socket?.serverSend({ type: "future.capability", sessionId: "c1", someNewField: { deep: [true, null] } });
    socket?.serverSend([1, 2, 3]);
    socket?.serverSend({ type: "messageDelta", sessionId: "c1", delta: {} });

    expect(onFrame).not.toHaveBeenCalled();
    expect(onParseError).not.toHaveBeenCalled();
  });
});



describe("connectChat user-scoped provider frames", () => {
  let conn: ReturnType<typeof connectChat> | null = null;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });

  afterEach(() => {
    conn?.close();
    conn = null;
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("routes user-scoped provider frames separately from chat session frames", () => {
    const onFrame = vi.fn();
    const onProviderFrame = vi.fn();
    conn = connectChat({ onFrame, onProviderFrame });
    const socket = FakeWebSocket.instances[0];
    socket?.serverOpen();
    socket?.serverSend({ type: "hello", version: CHAT_WIRE_VERSION, serverVersion: "test" });
    socket?.serverSend({ type: "provider.login", provider: "openai", success: true });
    socket?.serverSend({
      type: "provider.prompt",
      provider: "anthropic",
      requestId: "prompt-1",
      kind: "text",
      message: "Organization name",
    });

    expect(onProviderFrame).toHaveBeenNthCalledWith(
      1, { type: "provider.login", provider: "openai", success: true }, 1,
    );
    expect(onProviderFrame).toHaveBeenNthCalledWith(
      2, {
        type: "provider.prompt",
        provider: "anthropic",
        requestId: "prompt-1",
        kind: "text",
        message: "Organization name",
      }, 1,
    );
    expect(onFrame).not.toHaveBeenCalled();

    expect(conn.send({
      type: "provider.answer",
      requestId: "prompt-1",
      value: "Engineering",
    })).toBe(true);
    expect(socket?.sent.map((raw) => JSON.parse(raw))).toContainEqual({
      type: "provider.answer",
      requestId: "prompt-1",
      value: "Engineering",
    });
  });
});
