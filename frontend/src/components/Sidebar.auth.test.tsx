import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { Sidebar } from "./Sidebar";
import { useMediaQuery } from "../lib/useMediaQuery";

vi.mock("../lib/useMediaQuery", () => ({ useMediaQuery: vi.fn() }));
vi.mock("../features/workspace/useLiveSessionSummaries", () => ({ useLiveSessionSummaries: () => [] }));
vi.mock("../features/workspace/liveBadgeStore", () => ({ useMergedLiveSummaries: () => [] }));

describe("Sidebar user menu", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.mocked(useMediaQuery).mockReturnValue(false);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("shows the signed-in name and an accessible logout menu", () => {
    const onLogout = vi.fn();
    const authUser = {
      userId: "u-ada",
      displayName: "Ada Lovelace",
      admin: false,
      mode: "sso-dev" as const,
    };
    act(() => {
      root.render(
        <Sidebar
          {...{
            authUser,
            collapsed: false,
            onToggleCollapse: () => undefined,
            workspaces: [],
            activeTerminalId: null,
            placedSessions: new Set<string>(),
            liveSessions: new Set<string>(),
            expanded: new Set<string>(),
            sessionLists: new Map(),
            sessionPages: new Map(),
            onToggleExpanded: () => undefined,
            onLoadMoreSessions: () => undefined,
            onSelectTerminal: () => undefined,
            onOpenSession: async () => undefined,
            onAddWorkspace: () => undefined,
            onAddTerminal: () => undefined,
            onDeleteWorkspace: () => undefined,
            onDeleteTerminal: () => undefined,
            onRenameWorkspace: async () => undefined,
            onRenameTerminal: async () => undefined,
            onLogout,
            notify: () => undefined,
          }}
        />,
      );
    });

    const toggle = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    expect(toggle).not.toBeNull();
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");
    expect(toggle?.textContent).toContain("Ada Lovelace");
    act(() => toggle?.click());

    const menu = container.querySelector('[role="menu"]');
    expect(menu).not.toBeNull();
    const items = [...(menu?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]') ?? [])];
    expect(items.map((item) => item.textContent?.trim())).toEqual(["teams.menu", "sidebar.logout"]);
    act(() => items.find((item) => item.textContent?.trim() === "sidebar.logout")?.click());
    expect(onLogout).toHaveBeenCalledTimes(1);
  });

  it("opens team management from the signed-in user menu", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), window.location.origin).pathname;
      const body = path === "/api/teams"
        ? []
        : path === "/api/invites"
          ? [{
            id: "invite-1",
            targetKind: "project",
            targetId: "project-1",
            role: "editor",
            invitedBy: "Grace Hopper",
            createdAt: "2026-12-04T10:00:00Z",
            expiresAt: "2026-12-10T10:00:00Z",
          }]
          : {};
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }));
    act(() => {
      root.render(
        <Sidebar
          {...{
            authUser: { userId: "u-ada", displayName: "Ada Lovelace", admin: false, mode: "sso-dev" as const },
            collapsed: false,
            onToggleCollapse: () => undefined,
            workspaces: [],
            activeTerminalId: null,
            placedSessions: new Set<string>(),
            liveSessions: new Set<string>(),
            expanded: new Set<string>(),
            sessionLists: new Map(),
            sessionPages: new Map(),
            onToggleExpanded: () => undefined,
            onLoadMoreSessions: () => undefined,
            onSelectTerminal: () => undefined,
            onOpenSession: async () => undefined,
            onAddWorkspace: () => undefined,
            onAddTerminal: () => undefined,
            onDeleteWorkspace: () => undefined,
            onDeleteTerminal: () => undefined,
            onRenameWorkspace: async () => undefined,
            onRenameTerminal: async () => undefined,
            onLogout: () => undefined,
            notify: () => undefined,
          }}
        />,
      );
    });
    await act(async () => { await Promise.resolve(); await Promise.resolve(); });
    expect(container.querySelector(".th-sidebar-invite-count")?.textContent).toBe("1");
    expect(container.querySelector<HTMLButtonElement>(".th-sidebar-invite-button")?.getAttribute("aria-label"))
      .toBe("invites.sidebarLabel");
    const userMenu = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    act(() => userMenu?.click());
    const teamsItem = [...container.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')]
      .find((item) => item.textContent?.trim() === "teams.menu");
    expect(teamsItem).toBeDefined();
    await act(async () => teamsItem?.click());

    expect(document.querySelector('[aria-labelledby="th-teams-title"]')).not.toBeNull();
  });

  it("closes the menu on Escape and restores focus to its trigger", () => {
    act(() => {
      root.render(
        <Sidebar
          {...{
            authUser: { userId: "u-ada", displayName: "Ada Lovelace", admin: false, mode: "sso-dev" as const },
            collapsed: false,
            onToggleCollapse: () => undefined,
            workspaces: [],
            activeTerminalId: null,
            placedSessions: new Set<string>(),
            liveSessions: new Set<string>(),
            expanded: new Set<string>(),
            sessionLists: new Map(),
            sessionPages: new Map(),
            onToggleExpanded: () => undefined,
            onLoadMoreSessions: () => undefined,
            onSelectTerminal: () => undefined,
            onOpenSession: async () => undefined,
            onAddWorkspace: () => undefined,
            onAddTerminal: () => undefined,
            onDeleteWorkspace: () => undefined,
            onDeleteTerminal: () => undefined,
            onRenameWorkspace: async () => undefined,
            onRenameTerminal: async () => undefined,
            onLogout: () => undefined,
            notify: () => undefined,
          }}
        />,
      );
    });

    const toggle = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    act(() => toggle?.click());
    act(() => container.querySelector('[role="menu"]')?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));

    expect(container.querySelector('[role="menu"]')).toBeNull();
    expect(document.activeElement).toBe(toggle);
  });
});
