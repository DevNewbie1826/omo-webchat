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
    expect(menu?.querySelector('[role="menuitem"]')?.textContent).toBe("sidebar.logout");
    act(() => menu?.querySelector<HTMLButtonElement>('[role="menuitem"]')?.click());
    expect(onLogout).toHaveBeenCalledTimes(1);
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
