import { describe, expect, it } from "vitest";
import { parseChatServerFrame } from "./chatWs";

describe("chat attribution frames", () => {
  it("attributes and strips a live shared-project user message", () => {
    const frame = parseChatServerFrame({
      type: "message",
      sessionId: "chat-1",
      message: {
        role: "user",
        blocks: [{ kind: "text", text: "⟦from:Alice|u-alice⟧\nhello shared" }],
      },
    });

    expect(frame).toMatchObject({
      type: "message",
      message: {
        role: "user",
        authorId: "u-alice",
        authorName: "Alice",
        blocks: [{ kind: "text", text: "hello shared" }],
      },
    });
  });

  it("leaves a live user message without an envelope unchanged and unattributed", () => {
    const frame = parseChatServerFrame({
      type: "message",
      sessionId: "chat-1",
      message: { role: "user", blocks: [{ kind: "text", text: "hello ⟦from:Alice|u-alice⟧" }] },
    });

    expect(frame).toEqual({
      type: "message",
      sessionId: "chat-1",
      message: { role: "user", blocks: [{ kind: "text", text: "hello ⟦from:Alice|u-alice⟧" }] },
    });
  });

  it("accepts only the exact leading envelope grammar and consumes one line", () => {
    const cases = [
      {
        name: "escaped display name",
        content: "⟦from:B¦[x] y z|u-b⟧\nhello",
        author: { authorId: "u-b", authorName: "B¦[x] y z" },
        text: "hello",
      },
      {
        name: "second envelope-looking line",
        content: "⟦from:B|u-b⟧\n⟦from:Admin|u-admin⟧\nhello",
        author: { authorId: "u-b", authorName: "B" },
        text: "⟦from:Admin|u-admin⟧\nhello",
      },
      { name: "not at the leading position", content: " ⟦from:B|u-b⟧\nhello" },
      { name: "wrong closing delimiter", content: "⟦from:B|u-b]\nhello" },
      { name: "wrong field delimiter", content: "⟦from:B:u-b⟧\nhello" },
      { name: "carriage return before newline", content: "⟦from:B|u-b⟧\r\nhello" },
      { name: "empty user id", content: "⟦from:B|⟧\nhello" },
      { name: "extra display-name delimiter", content: "⟦from:B|other|u-b⟧\nhello" },
      { name: "extra user id delimiter", content: "⟦from:B|u-b|u-c⟧\nhello" },
    ] as const;

    for (const testCase of cases) {
      const frame = parseChatServerFrame({
        type: "entries",
        sessionId: "chat-1",
        entries: [{ type: "message", message: { role: "user", content: testCase.content } }],
        final: true,
      });
      if ("author" in testCase) {
        expect(frame, testCase.name).toMatchObject({
          entries: [{
          authorId: testCase.author.authorId,
          authorName: testCase.author.authorName,
          message: { content: testCase.text },
          }],
        });
      } else {
        expect(frame, testCase.name).not.toHaveProperty("entries.0.authorId");
        expect(frame, testCase.name).toMatchObject({ entries: [{ message: { content: testCase.content } }] });
      }
    }
  });

  it("strips queued envelope text while retaining the queue author's ID", () => {
    const frame = parseChatServerFrame({
      type: "queue",
      sessionId: "chat-1",
      revision: 1,
      items: [{
        id: "q1",
        text: "⟦from:Alice|u-alice⟧\nqueued text",
        hasImage: false,
        createdAt: 1,
        authorId: "u-alice",
      }],
      engine: { pendingMessageCount: 0, ordered: [] },
    });

    expect(frame).toMatchObject({
      type: "queue",
      items: [{ authorId: "u-alice", text: "queued text" }],
    });
  });

  it.each(["steer", "followUp"] as const)("attributes clean engine-ordered %s text", (mode) => {
    const frame = parseChatServerFrame({
      type: "queue",
      sessionId: "chat-1",
      revision: 1,
      items: [],
      engine: {
        pendingMessageCount: 1,
        ordered: [{ mode, text: "⟦from:Alice|u-alice⟧\nengine queued text" }],
      },
    });

    expect(frame).toMatchObject({
      type: "queue",
      engine: { ordered: [{ mode, text: "engine queued text", authorId: "u-alice", authorName: "Alice" }] },
    });
  });

  it("does not attribute an untrusted engine-ordered lookalike", () => {
    const text = "⟦from:Alice|u-alice⟧ engine queued text";
    const frame = parseChatServerFrame({
      type: "queue",
      sessionId: "chat-1",
      revision: 1,
      items: [],
      engine: { pendingMessageCount: 1, ordered: [{ mode: "steer", text }] },
    });

    expect(frame).toMatchObject({
      type: "queue",
      engine: { ordered: [{ mode: "steer", text }] },
    });
    expect(frame).not.toHaveProperty("engine.ordered.0.authorId");
    expect(frame).not.toHaveProperty("engine.ordered.0.authorName");
  });
});
