import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatSessionRef } from "../workspace/workspace";
import { chatSession, ControlledResizeObserver, i18n, renderChatPane, requireElement } from "./chatPaneTestHarness";
import type { I18nValue } from "../../i18n";

const messages: Readonly<Record<string, string>> = {
  "chat.followingProject": "You are following this project",
  "chat.accessRemoved": "Access removed",
  "chat.engineCapacityHelp": "No engine is available. Ask an administrator to add capacity.",
  "chat.engineOwnerRequiredHelp": "The chat owner must start this engine. Open a new chat instead.",
  "chat.forbiddenHelp": "This action is not allowed for your project role.",
};

const english: I18nValue = {
  ...i18n,
  t: (key) => messages[key] ?? key,
};

describe("ChatPane project access", () => {
  let container: HTMLDivElement;
  let root: Root;

  async function renderPane(session: ChatSessionRef) {
    let result: ReturnType<typeof renderChatPane> | undefined;
    await act(async () => {
      result = renderChatPane(root, session, english);
      await Promise.resolve();
    });
    if (!result) throw new Error("expected ChatPane to render");
    return result;
  }

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    ControlledResizeObserver.instances = [];
    vi.stubGlobal("ResizeObserver", ControlledResizeObserver);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  });

  it("keeps a follower read-only and hides project files without read access", async () => {
    const session: ChatSessionRef = { ...chatSession, role: "follower", followersCanReadFiles: false };
    await renderPane(session);

    expect(container.textContent).toContain(messages["chat.followingProject"]);
    expect(requireElement(container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea"), "composer").disabled).toBe(true);
    expect(requireElement(container.querySelector<HTMLButtonElement>(".th-chat-send-btn"), "send button").disabled).toBe(true);
    expect(container.querySelector('button[aria-label="Files"]')).toBeNull();
    expect(requireElement(container.querySelector<HTMLInputElement>(".th-chat-input input[type=\"file\"]"), "image attachment").disabled).toBe(true);
  });

  it("allows file browsing when enabled while keeping file controls read-only", async () => {
    const session: ChatSessionRef = { ...chatSession, role: "follower", followersCanReadFiles: true };
    await renderPane(session);
    const files = container.querySelector<HTMLButtonElement>(".th-files-toggle");
    if (!files) throw new Error("expected the follower file-read control");

    act(() => files.click());

    expect(container.querySelector(".th-files")).not.toBeNull();
    expect(container.querySelector(".th-files-choose")).toBeNull();
    expect(container.querySelector('.th-files input[type="file"]')).toBeNull();
  });

  it("changes the composer live when access.changed grants editor access", async () => {
    const onRoleChange = vi.fn();
    const session: ChatSessionRef = {
      ...chatSession,
      role: "follower",
      followersCanReadFiles: false,
      onRoleChange,
    };
    const { deliverAccessChanged } = await renderPane(session);
    expect(container.textContent).toContain(messages["chat.followingProject"]);
    expect(requireElement(container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea"), "composer").disabled).toBe(true);
    act(() => {
      deliverAccessChanged({ type: "access.changed", wsId: session.wsId, role: "editor" });
    });

    expect(container.textContent).not.toContain(messages["chat.followingProject"]);
    expect(requireElement(container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea"), "composer").disabled).toBe(false);
    expect(onRoleChange).toHaveBeenCalledWith("editor");
  });

  it("demotes an editor to read-only live when access.changed arrives", async () => {
    const onRoleChange = vi.fn();
    const session: ChatSessionRef = { ...chatSession, role: "editor", onRoleChange };
    const { deliverAccessChanged } = await renderPane(session);

    expect(requireElement(container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea"), "composer").disabled).toBe(false);
    act(() => {
      deliverAccessChanged({ type: "access.changed", wsId: session.wsId, role: "follower" });
    });

    expect(container.textContent).toContain(messages["chat.followingProject"]);
    expect(requireElement(container.querySelector<HTMLTextAreaElement>(".th-chat-input textarea"), "composer").disabled).toBe(true);
    expect(onRoleChange).toHaveBeenCalledWith("follower");
  });

  it("shows access removed and closes the chat socket when access_revoked arrives", async () => {
    const onAccessRemoved = vi.fn();
    const session = { ...chatSession, role: "editor" as const, onAccessRemoved };
    const { deliver, closeCount } = await renderPane(session);
    act(() => {
      requireElement(container.querySelector<HTMLButtonElement>(".th-disconnect-btn"), "disconnect").click();
    });
    act(() => {
      deliver({ type: "error", sessionId: session.id, code: "access_revoked", message: "access revoked" });
    });

    expect(container.textContent).toContain(messages["chat.accessRemoved"]);
    expect(closeCount()).toBe(1);
    expect(requireElement(container.querySelector<HTMLButtonElement>(".th-chat-resync-btn"), "resync").disabled).toBe(true);
    expect(requireElement(container.querySelector<HTMLButtonElement>(".th-disconnect-btn"), "disconnect").disabled).toBe(true);
    expect(requireElement(document.querySelector<HTMLButtonElement>(".th-confirm-actions .th-btn--danger"), "confirm disconnect").disabled).toBe(true);
    expect(onAccessRemoved).toHaveBeenCalledOnce();
  });

  it("offers a reachable close action after access is removed", async () => {
    const session: ChatSessionRef = { ...chatSession, role: "editor" };
    const { deliver, paneCloseCount } = await renderPane(session);
    act(() => {
      deliver({ type: "error", sessionId: session.id, code: "access_revoked", message: "access revoked" });
    });

    const close = container.querySelector<HTMLButtonElement>(".th-project-access-close");
    expect(close?.getAttribute("aria-label")).toBeTruthy();
    act(() => close?.click());

    expect(paneCloseCount()).toBe(1);
  });

  it.each([
    ["engine_capacity", messages["chat.engineCapacityHelp"]],
    ["engine_owner_required", messages["chat.engineOwnerRequiredHelp"]],
    ["forbidden", messages["chat.forbiddenHelp"]],
  ])("shows next steps for the %s server error", async (code, message) => {
    const { deliver } = await renderPane({ ...chatSession, role: "editor" });
    act(() => {
      deliver({ type: "error", sessionId: chatSession.id, code, message: code });
    });

    expect(container.textContent).toContain(message);
  });
});
