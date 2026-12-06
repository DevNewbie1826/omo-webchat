import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../auth/auth";
import { I18nContext } from "../../i18n";
import { SessionDraftProvider } from "./sessionDraft";
import type { ChatClientFrame, ChatConnector } from "../../lib/chatWs";
import { hasChatOwnerConsent } from "../../lib/chatOwnerConsent";
import type { ChatSessionRef } from "../workspace/workspace";
import { ChatPane } from "./ChatPane";
import {
  ControlledResizeObserver,
  i18n,
  setTextareaValue,
} from "./chatPaneTestHarness";

vi.mock("../../lib/useMediaQuery", () => ({ useMediaQuery: () => false }));

const editor: AuthUser = {
  userId: "u-editor",
  displayName: "Editor",
  admin: false,
  mode: "multi-user",
};

const ownerSession: ChatSessionRef = {
  id: "chat-shared",
  name: "Shared chat",
  wsId: "workspace-1",
  cwd: "/work",
  provider: "omo",
  role: "editor",
  engineOwner: "u-owner",
  engineOwnerName: "Owner",
};

describe("ChatPane cross-owner first-send confirmation", () => {
  let root: Root;
  let container: HTMLDivElement;
  let sent: ChatClientFrame[];

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("ResizeObserver", ControlledResizeObserver);
    ControlledResizeObserver.instances = [];
    window.localStorage.clear();
    sent = [];
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    window.localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  async function renderPane(
    session: ChatSessionRef,
    user: AuthUser,
  ): Promise<void> {
    const sessions = new Map<string, ChatSessionRef>([[session.id, session]]);
    const connect: ChatConnector = (handlers) => {
      handlers.onOpen?.();
      return {
        send: (frame) => {
          sent.push(frame);
          return true;
        },
        close: () => undefined,
      };
    };
    await act(async () => root.render(
      <I18nContext.Provider value={i18n}>
        <SessionDraftProvider sessions={sessions}>
          <ChatPane
            chatSession={session}
            authUser={user}
            focused
            splitEnabled={false}
            onFocus={() => undefined}
            onSplit={() => undefined}
            onClose={() => undefined}
            onOpenSidebar={() => undefined}
            connect={connect}
            notify={() => undefined}
          />
        </SessionDraftProvider>
      </I18nContext.Provider>,
    ));
    sent = sent.filter((frame) => frame.type !== "chat.create");
  }

  function composer(): HTMLTextAreaElement {
    const element = container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea");
    if (element === null) throw new Error("Missing chat composer");
    return element;
  }

  function sendButton(): HTMLButtonElement {
    const element = container.querySelector<HTMLButtonElement>(".th-chat-input-inner > button.th-chat-send-btn");
    if (element === null) throw new Error("Missing composer send action");
    return element;
  }

  function chatSends(): readonly ChatClientFrame[] {
    return sent.filter((frame) => frame.type === "chat.send");
  }

  it("keeps the draft on cancel and remembers a successful cross-owner confirmation once", async () => {
    await renderPane(ownerSession, editor);
    act(() => setTextareaValue(composer(), "shared prompt"));
    await act(async () => sendButton().click());

    const warning = document.querySelector<HTMLDivElement>("#th-chat-owner-confirm");
    if (warning === null) throw new Error("Missing cross-owner send confirmation");
    expect(chatSends()).toHaveLength(0);
    const cancel = warning.querySelector<HTMLButtonElement>(".th-confirm-actions button:first-child");
    if (cancel === null) throw new Error("Missing confirmation cancel action");
    await act(async () => cancel.click());
    expect(composer().value).toBe("shared prompt");
    expect(chatSends()).toHaveLength(0);

    await act(async () => sendButton().click());
    const secondWarning = document.querySelector<HTMLDivElement>("#th-chat-owner-confirm");
    if (secondWarning === null) throw new Error("Missing confirmation after an unconsented retry");
    const confirm = secondWarning.querySelector<HTMLButtonElement>(".th-confirm-actions button:last-child");
    if (confirm === null) throw new Error("Missing confirmation send action");
    await act(async () => confirm.click());
    expect(chatSends()).toHaveLength(1);
    expect(composer().value).toBe("");
    expect(hasChatOwnerConsent(editor.userId, ownerSession.id, "u-owner")).toBe(true);
  });

  it("sends immediately when the current user owns the engine", async () => {
    await renderPane({
      ...ownerSession,
      engineOwner: editor.userId,
      engineOwnerName: editor.displayName,
    }, editor);
    act(() => setTextareaValue(composer(), "own prompt"));
    await act(async () => sendButton().click());

    expect(document.querySelector("#th-chat-owner-confirm")).toBeNull();
    expect(chatSends()).toHaveLength(1);
  });

  it("does not require an owner confirmation outside multi-user mode", async () => {
    await renderPane(ownerSession, { ...editor, mode: "sso-dev" });
    act(() => setTextareaValue(composer(), "single-user prompt"));
    await act(async () => sendButton().click());

    expect(document.querySelector("#th-chat-owner-confirm")).toBeNull();
    expect(chatSends()).toHaveLength(1);
  });
});
