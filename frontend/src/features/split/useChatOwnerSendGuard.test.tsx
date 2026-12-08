import { act, useState } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../auth/auth";
import { I18nContext } from "../../i18n";
import type { ChatDraft } from "./chatSessionTypes";
import type { ChatSessionRef } from "../workspace/workspace";
import { i18n } from "./chatPaneTestHarness";
import { useChatOwnerSendGuard } from "./useChatOwnerSendGuard";

const user: AuthUser = {
  userId: "u-editor",
  displayName: "Editor",
  admin: false,
  mode: "multi-user",
};

const session: ChatSessionRef = {
  id: "chat-1",
  name: "Shared",
  wsId: "workspace-1",
  cwd: "/work",
  provider: "omo",
  engineOwner: "u-owner",
  engineOwnerName: "Owner",
};

const draft: ChatDraft = { text: "shared prompt", image: null };

describe("useChatOwnerSendGuard", () => {
  let root: Root;
  let container: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    window.localStorage.clear();
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    window.localStorage.clear();
    vi.unstubAllGlobals();
  });

  function GuardView(): ReactElement {
    const [sendCount, setSendCount] = useState(0);
    const guard = useChatOwnerSendGuard({
      user,
      session,
      actions: {
        submit: () => {
          setSendCount((current) => current + 1);
          return true;
        },
        steer: () => {
          setSendCount((current) => current + 1);
          return true;
        },
      },
    });
    return (
      <>
        <button type="button" data-request-send onClick={() => guard.submit(draft)} />
        <span data-send-count>{sendCount}</span>
        {guard.dialog}
      </>
    );
  }

  function Harness(): ReactElement {
    return (
      <I18nContext.Provider value={i18n}>
        <GuardView />
      </I18nContext.Provider>
    );
  }

  it("requires confirmation once per user, chat, and engine owner", async () => {
    await act(async () => root.render(<Harness />));
    const request = container.querySelector<HTMLButtonElement>("[data-request-send]");
    if (request === null) throw new Error("Missing send request control");
    await act(async () => request.click());
    expect(document.querySelector("#th-chat-owner-confirm")).not.toBeNull();
    expect(container.querySelector("[data-send-count]")?.textContent).toBe("0");

    const send = document.querySelector<HTMLButtonElement>("#th-chat-owner-confirm .th-confirm-actions button:last-child");
    if (send === null) throw new Error("Missing owner consent action");
    await act(async () => send.click());
    expect(container.querySelector("[data-send-count]")?.textContent).toBe("1");

    await act(async () => request.click());
    expect(document.querySelector("#th-chat-owner-confirm")).toBeNull();
    expect(container.querySelector("[data-send-count]")?.textContent).toBe("2");
  });
});
