import { act, useEffect } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { I18nContext } from "../i18n";
import type { I18nValue, Translate } from "../i18n";
import { useConfirm } from "./ConfirmDialog";
import { SessionTree } from "./SessionTree";
import { useWorkspaces } from "../features/workspace/useWorkspaces";
import type { UseWorkspacesResult } from "../features/workspace/useWorkspaces";
import { takeOverChat } from "../features/workspace/workspace";
import type { Terminal, Workspace, WorkspaceSession } from "../features/workspace/workspace";
import type { LayoutApi } from "../features/split/useLayout";

vi.mock("../features/workspace/workspace", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../features/workspace/workspace")>();
  return { ...actual, takeOverChat: vi.fn() };
});

const translate: Translate = (key) => key;
const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 13,
  setFontSize: () => undefined,
  t: translate,
};

const owner: AuthUser = {
  userId: "u-owner",
  displayName: "Workspace Owner",
  admin: false,
  mode: "multi-user",
};

const layout: LayoutApi = {
  root: { kind: "leaf", id: "pane-1", sessionId: null },
  focusedPaneId: "pane-1",
  placed: new Set(),
  focusPane: vi.fn(),
  hasPane: vi.fn(() => true),
  assignSession: vi.fn(),
  split: vi.fn(),
  closePane: vi.fn(),
  changeRatio: vi.fn(),
  unplaceSession: vi.fn(),
  focusSession: vi.fn(() => false),
};

function chats(): readonly Terminal[] {
  return [
    { id: "chat-former", name: "Former owner chat", provider: "omo", engineOwner: "u-former", engineOwnerName: "Former" },
    { id: "chat-own", name: "Owner chat", provider: "omo", engineOwner: owner.userId },
    { id: "chat-unknown", name: "Legacy chat", provider: "omo" },
  ];
}

function workspace(role: "owner" | "editor"): Workspace {
  return {
    id: "ws-1",
    name: "Shared workspace",
    path: "/work",
    role,
    chats: chats(),
  };
}

function sessions(): readonly WorkspaceSession[] {
  return [
    { id: "chat-former", name: "Former owner chat", source: "stored", recencyMs: 3 },
    { id: "chat-own", name: "Owner chat", source: "stored", recencyMs: 2 },
    { id: "chat-unknown", name: "Legacy chat", source: "stored", recencyMs: 1 },
    { id: "chat-dangling", name: "Missing original", source: "stored", recencyMs: 0, dangling: true },
  ];
}

const sessionLists = new Map<string, readonly WorkspaceSession[]>([["ws-1", sessions()]]);

describe("SessionTree chat takeover", () => {
  let container: HTMLDivElement;
  let root: Root;
  let hook: UseWorkspacesResult | undefined;
  const notify = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    hook = undefined;
    vi.clearAllMocks();
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  });

  function treeProps(ws: Workspace, authUser: AuthUser) {
    return {
      workspaces: [ws],
      authUser,
      activeTerminalId: null,
      placedSessions: new Set<string>(),
      liveSessions: new Set<string>(),
      expanded: new Set([ws.id]),
      sessionLists,
      sessionPages: new Map(),
      onToggle: () => undefined,
      onLoadMoreSessions: () => undefined,
      onSelect: () => undefined,
      onAddTerminal: () => undefined,
      onDeleteWorkspace: () => undefined,
      onDeleteTerminal: () => undefined,
      onRenameWorkspace: async () => undefined,
      onRenameTerminal: async () => undefined,
      notify,
    };
  }

  function takeoverButtons(): HTMLButtonElement[] {
    return Array.from(container.querySelectorAll<HTMLButtonElement>(
      '.th-tree-children > .th-tree-node button[title="sidebar.tm.takeover"]',
    ));
  }

  function chatRow(name: string): HTMLElement | null {
    const activation = Array.from(container.querySelectorAll<HTMLButtonElement>(".th-tree-activation"))
      .find((button) => button.textContent?.includes(name));
    return activation?.closest(".th-tree-node") ?? null;
  }

  it("offers takeover only to a multi-user project owner for chats not owned by them", () => {
    const takeover = vi.fn(async () => undefined);
    const renderTree = (ws: Workspace, authUser: AuthUser): void => {
      act(() => root.render(
        <I18nContext.Provider value={i18n}>
          <SessionTree {...treeProps(ws, authUser)} onTakeoverChat={takeover} />
        </I18nContext.Provider>,
      ));
    };

    renderTree(workspace("owner"), owner);
    expect(takeoverButtons()).toHaveLength(2);
    expect(chatRow("Former owner chat")?.querySelector('[title="sidebar.tm.takeover"]')).not.toBeNull();
    expect(chatRow("Legacy chat")?.querySelector('[title="sidebar.tm.takeover"]')).not.toBeNull();
    expect(chatRow("Owner chat")?.querySelector('[title="sidebar.tm.takeover"]')).toBeNull();
    expect(chatRow("Missing original")?.querySelector('[title="sidebar.tm.takeover"]')).toBeNull();

    renderTree(workspace("editor"), owner);
    expect(takeoverButtons()).toHaveLength(0);

    renderTree(workspace("owner"), { ...owner, mode: "sso-dev" });
    expect(takeoverButtons()).toHaveLength(0);
  });

  it("confirms takeover, applies the returned owner metadata, and removes the action", async () => {
    vi.mocked(takeOverChat).mockResolvedValue({ id: "chat-former", engineOwner: owner.userId });

    function Harness(): ReactElement {
      const { confirm, dialog } = useConfirm(translate);
      const state = useWorkspaces({
        notify,
        t: translate,
        layout,
        confirm,
        discoveryEnabled: false,
      });
      hook = state;
      useEffect(() => {
        state.setWorkspaces([workspace("owner")]);
      }, [state.setWorkspaces]);
      return (
        <I18nContext.Provider value={i18n}>
          {dialog}
          <SessionTree
            workspaces={state.workspaces}
            authUser={owner}
            expanded={new Set(["ws-1"])}
            sessionLists={sessionLists}
            sessionPages={new Map()}
            activeTerminalId={null}
            placedSessions={new Set()}
            liveSessions={new Set()}
            onToggle={state.toggleExpanded}
            onLoadMoreSessions={state.loadMoreSessions}
            onSelect={() => undefined}
            onAddTerminal={() => undefined}
            onDeleteWorkspace={() => undefined}
            onDeleteTerminal={() => undefined}
            onTakeoverChat={state.handleTakeoverChat}
            onRenameWorkspace={state.handleRenameWorkspace}
            onRenameTerminal={state.handleRenameTerminal}
            notify={notify}
          />
        </I18nContext.Provider>
      );
    }

    await act(async () => root.render(<Harness />));
    const firstAction = takeoverButtons()[0];
    if (firstAction === undefined) throw new Error("Missing former-owner takeover action");
    await act(async () => firstAction.click());
    expect(document.querySelector(".th-confirm")).not.toBeNull();
    expect(takeOverChat).not.toHaveBeenCalled();

    const confirmButton = document.querySelector<HTMLButtonElement>(".th-confirm-actions button:last-child");
    if (confirmButton === null) throw new Error("Missing takeover confirmation action");
    await act(async () => confirmButton.click());

    expect(takeOverChat).toHaveBeenCalledWith("ws-1", "chat-former");
    expect(hook?.workspaces[0]?.chats.find((chat) => chat.id === "chat-former")).toMatchObject({
      engineOwner: owner.userId,
      engineOwnerName: owner.displayName,
    });
    expect(takeoverButtons()).toHaveLength(1);
    expect(notify).toHaveBeenCalledWith("toast.chatTakenOver", "success");
  });
});
