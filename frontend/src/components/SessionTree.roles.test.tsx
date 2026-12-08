import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext } from "../i18n";
import type { I18nValue } from "../i18n";
import type { Terminal, Workspace, WorkspaceSession } from "../features/workspace/workspace";
import { SessionTree } from "./SessionTree";

const roleLabels: Readonly<Record<string, string>> = {
  "projects.role.owner": "Owner",
  "projects.role.editor": "Editor",
  "projects.role.follower": "Follower",
  "projects.role.removed": "Access removed",
  "sidebar.ws.share": "Share",
} as const;

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 13,
  setFontSize: () => undefined,
  t: (key) => roleLabels[key] ?? key,
};

function workspace(role: "owner" | "editor" | "follower"): Workspace {
  const ownChat: Terminal = { id: "chat-own", name: "My chat", provider: "omo", canDelete: true };
  const otherChat: Terminal = { id: "chat-other", name: "Other chat", provider: "omo", canDelete: false };
  return {
    id: "ws-1",
    name: "Shared project",
    path: "/work/shared",
    role,
    followersCanReadFiles: false,
    chats: [ownChat, otherChat],
  };
}

const sessions: readonly WorkspaceSession[] = [
  { id: "chat-own", name: "My chat", source: "stored", recencyMs: 2 },
  { id: "chat-other", name: "Other chat", source: "stored", recencyMs: 1 },
];

describe("SessionTree project roles", () => {
  let container: HTMLDivElement;
  let root: Root;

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

  it.each([
    { role: "owner" as const, projectActions: 4, chatDeletes: 2 },
    { role: "editor" as const, projectActions: 1, chatDeletes: 1 },
    { role: "follower" as const, projectActions: 0, chatDeletes: 0 },
  ])("shows the $role badge and only permitted actions", ({ role, projectActions, chatDeletes }) => {
    const ws = workspace(role);
    act(() => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <SessionTree
            workspaces={[ws]}
            activeTerminalId={null}
            placedSessions={new Set()}
            liveSessions={new Set()}
            expanded={new Set([ws.id])}
            sessionLists={new Map([[ws.id, sessions]])}
            sessionPages={new Map()}
            onToggle={() => undefined}
            onLoadMoreSessions={() => undefined}
            onSelect={() => undefined}
            onAddTerminal={() => undefined}
            onDeleteWorkspace={() => undefined}
            onDeleteTerminal={() => undefined}
            onRenameWorkspace={async () => undefined}
            onRenameTerminal={async () => undefined}
            notify={() => undefined}
          />
        </I18nContext.Provider>,
      );
    });

    const workspaceRow = container.querySelector(".th-tree-workspace");
    expect(workspaceRow?.querySelectorAll(":scope > .th-tree-node > .th-tree-actions > button")).toHaveLength(projectActions);
    expect(workspaceRow?.querySelector('button[aria-label="Share"]') !== null).toBe(role === "owner");
    expect(container.querySelectorAll(".th-tree-children > .th-tree-node button[title='sidebar.tm.delete']")).toHaveLength(chatDeletes);
    expect(container.querySelectorAll(".th-tree-children > .th-tree-node button[title='sidebar.tm.rename']")).toHaveLength(
      role === "follower" ? 0 : 2,
    );
    expect(container.querySelector(".th-project-role")?.textContent).toBe(roleLabels[`projects.role.${role}`]);
  });

  it.each(["editor", "follower"] as const)("shows access removed after revoking a %s project member", (role) => {
    const ws = Object.assign(workspace(role), { accessRemoved: true });
    act(() => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <SessionTree
            workspaces={[ws]}
            activeTerminalId={null}
            placedSessions={new Set()}
            liveSessions={new Set()}
            expanded={new Set([ws.id])}
            sessionLists={new Map([[ws.id, sessions]])}
            sessionPages={new Map()}
            onToggle={() => undefined}
            onLoadMoreSessions={() => undefined}
            onSelect={() => undefined}
            onAddTerminal={() => undefined}
            onDeleteWorkspace={() => undefined}
            onDeleteTerminal={() => undefined}
            onRenameWorkspace={async () => undefined}
            onRenameTerminal={async () => undefined}
            notify={() => undefined}
          />
        </I18nContext.Provider>,
      );
    });

    expect(container.querySelector(".th-project-role")?.textContent).toBe(roleLabels["projects.role.removed"]);
    expect(container.querySelectorAll(".th-tree-workspace > .th-tree-node > .th-tree-actions button")).toHaveLength(0);
  });
});
