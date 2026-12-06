import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceParticipant } from "../workspace/workspace";
import { ChatTranscript } from "./ChatTranscript";
import type { UiMessage } from "./chatEntries";
import type { ToolEntry } from "./chatSessionTypes";
import { mergeTranscriptItems } from "./useChatFrameState";

const toolCalls: Readonly<Record<string, ToolEntry>> = {};
const baseProps = {
  thinking: "",
  toolCalls,
  doneReason: null,
  error: "",
  restoreVersion: 0,
  focused: true,
  historyLoaded: true,
};

describe("ChatTranscript author chips", () => {
  let root: Root;
  let container: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  });

  it("shows current names and former-member state without entering user message text", async () => {
    const current: UiMessage = { role: "user", authorId: "u-alice", authorName: "Old Alice", blocks: [{ kind: "text", text: "first message" }], ts: 0 };
    const assistant: UiMessage = { role: "assistant", blocks: [{ kind: "text", text: "reply" }], ts: 1 };
    const former: UiMessage = { role: "user", authorId: "u-removed", authorName: "Bob", blocks: [{ kind: "text", text: "second message" }], ts: 2 };
    const participants: readonly WorkspaceParticipant[] = [{ id: "u-alice", name: "Alice" }];
    await act(async () => root.render(
      <ChatTranscript
        {...baseProps}
        items={mergeTranscriptItems([current, assistant, former], [])}
        streaming=""
        participants={participants}
      />,
    ));

    const chips = [...container.querySelectorAll<HTMLElement>(".th-chat-author-chip")];
    expect(chips).toHaveLength(2);
    expect(chips[0]?.querySelector(".th-chat-author-name")?.textContent).toBe("Alice");
    expect(chips[0]?.classList.contains("th-chat-author-chip--former")).toBe(false);
    expect(chips[1]?.querySelector(".th-chat-author-name")?.textContent).toBe("Bob");
    expect(chips[1]?.querySelector(".th-chat-author-status--former")).not.toBeNull();
    expect([...container.querySelectorAll<HTMLElement>(".th-chat-msg--user")].map((message) => message.textContent))
      .toEqual(["first message", "second message"]);
  });
});
