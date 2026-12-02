import { act } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { parseChatServerFrame } from "../../lib/chatWs";
import { messageText } from "./chatEntries";
import { steerMarks } from "./chatSteerMarks";
import {
  mountReconnectHarness,
  type ReconnectHarness,
  session,
  unmountReconnectHarness,
} from "./useChatSession.reconnect.support";

const canonicalEntries = [
  {
    type: "message",
    id: "ordinary",
    message: { role: "user", content: "마무리", timestamp: 10 },
  },
  {
    type: "message",
    id: "reply",
    message: { role: "assistant", content: "진행 중", timestamp: 20 },
  },
  {
    type: "message",
    id: "steer",
    message: { role: "user", content: "마무리", timestamp: 30 },
  },
] as const;

function identicalUserRows(harness: ReconnectHarness) {
  return (harness.current?.messages ?? []).filter(
    (message) => message.role === "user" && messageText(message) === "마무리",
  );
}

function expectOnlyLaterOccurrenceMarked(harness: ReconnectHarness): void {
  const rows = identicalUserRows(harness);
  expect(rows).toHaveLength(2);
  expect(rows.map((message) => message.ts)).toEqual([10, 30]);
  expect(rows.map((message) => message.customType)).toEqual([undefined, "steer"]);
}

describe("useChatSession steer occurrence identity", () => {
  const mounted: ReconnectHarness[] = [];

  beforeEach(() => {
    window.sessionStorage.clear();
  });

  afterEach(async () => {
    for (const harness of mounted.splice(0).reverse()) {
      await unmountReconnectHarness(harness);
    }
    window.sessionStorage.clear();
  });

  it.each(["before", "after"])("retains the steer occurrence when its entry id arrives %s the terminal page", async order => {
    const harness = mountReconnectHarness();
    mounted.push(harness);
    act(() => {
      harness.deliver({
        type: "entries", sessionId: session.id, entries: canonicalEntries.slice(0, 2),
        final: true, historyComplete: false,
      });
      harness.deliver({ type: "run.started", sessionId: session.id });
      harness.current?.steer("마무리");
      if (order === "after") harness.deliver({
        type: "entries", sessionId: session.id, entries: canonicalEntries,
        final: true, historyComplete: false,
      });
      harness.deliver({
        type: "message", sessionId: session.id,
        message: { role: "user", blocks: [{ kind: "text", text: "마무리" }], ts: 30 },
      });
      harness.deliver({
        type: "entry.appended", sessionId: session.id, id: "steer",
        parentId: "reply", role: "user", textPrefix: "마무리",
      });
      if (order === "before") harness.deliver({
        type: "entries", sessionId: session.id, entries: canonicalEntries,
        final: true, historyComplete: false,
      });
    });
    expectOnlyLaterOccurrenceMarked(harness);
    expect(steerMarks(session.id)).toEqual([
      { requestId: expect.any(String), text: "마무리", entryId: "steer" },
    ]);
    act(() => {
      harness.deliver({ type: "entries", sessionId: session.id, entries: [], final: true, historyComplete: true });
    });
    expect(harness.current?.messages).toEqual([]);
    await unmountReconnectHarness(harness);
    mounted.splice(mounted.indexOf(harness), 1);
    const remounted = mountReconnectHarness();
    mounted.push(remounted);
    act(() => {
      remounted.deliver({
        type: "entries", sessionId: session.id, entries: canonicalEntries,
        final: true, historyComplete: false,
      });
    });
    expectOnlyLaterOccurrenceMarked(remounted);
  });

  it("keeps only a later identical steer marked through settle, resync, and remount", async () => {
    const harness = mountReconnectHarness();
    mounted.push(harness);

    act(() => {
      harness.deliver({
        type: "entries",
        sessionId: session.id,
        entries: canonicalEntries.slice(0, 2),
        final: true,
        historyComplete: false,
      });
      harness.deliver({ type: "run.started", sessionId: session.id });
      harness.current?.steer("마무리");
      harness.deliver({
        type: "message",
        sessionId: session.id,
        message: { role: "user", blocks: [{ kind: "text", text: "마무리" }], ts: 30 },
      });
      harness.deliver({
        type: "entry.appended", sessionId: session.id, id: "steer",
        parentId: "reply", role: "user", textPrefix: "마무리",
      });
      harness.deliver({ type: "run.done", sessionId: session.id, reason: "stop" });
    });

    expectOnlyLaterOccurrenceMarked(harness);

    act(() => {
      harness.disconnect();
      harness.reconnect();
      harness.deliver({ type: "state", sessionId: session.id, isStreaming: false, isCompacting: false });
      harness.deliver({ type: "entries", sessionId: session.id, entries: canonicalEntries, final: true, historyComplete: false });
    });

    expectOnlyLaterOccurrenceMarked(harness);

    await unmountReconnectHarness(harness);
    mounted.splice(mounted.indexOf(harness), 1);

    const remounted = mountReconnectHarness();
    mounted.push(remounted);
    act(() => {
      remounted.deliver({ type: "entries", sessionId: session.id, entries: canonicalEntries, final: true, historyComplete: false });
    });

    expectOnlyLaterOccurrenceMarked(remounted);
    expect(remounted.current?.historyRootKnown).toBe(false);
  });

  it("matches a shared-project steer echo after parsing its attribution envelope", async () => {
    const harness = mountReconnectHarness();
    mounted.push(harness);
    act(() => {
      harness.deliver({ type: "run.started", sessionId: session.id });
      harness.current?.steer("shared steer");
      const frame = parseChatServerFrame({
        type: "message",
        sessionId: session.id,
        message: { role: "user", blocks: [{ kind: "text", text: "⟦from:Alice|u-alice⟧\nshared steer" }] },
      });
      if (frame === null) throw new Error("shared user echo did not parse");
      harness.deliver(frame);
    });

    expect(harness.current?.messages).toMatchObject([
      { role: "user", customType: "steer", authorId: "u-alice", blocks: [{ text: "shared steer" }] },
    ]);
    expect(harness.current?.steerPending).toEqual([]);
  });

  it("matches an appended entry prefix that includes the attribution envelope", async () => {
    const harness = mountReconnectHarness();
    mounted.push(harness);
    act(() => {
      harness.deliver({
        type: "message",
        sessionId: session.id,
        message: { role: "user", blocks: [{ kind: "text", text: "shared prompt" }] },
      });
      const appended = parseChatServerFrame({
        type: "entry.appended",
        sessionId: session.id,
        id: "entry-shared",
        parentId: null,
        role: "user",
        textPrefix: "⟦from:Alice|u-alice⟧\nshared prompt",
      });
      if (appended === null) throw new Error("shared entry append did not parse");
      harness.deliver(appended);
    });

    expect(harness.current?.messages).toMatchObject([
      { role: "user", id: "entry-shared", blocks: [{ text: "shared prompt" }] },
    ]);
  });
});
