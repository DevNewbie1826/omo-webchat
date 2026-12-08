import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SessionTree } from "./SessionTree";
import type { Workspace } from "../features/workspace/workspace";

const workspace: Workspace = {
  id: "ws-1",
  name: "Shared project",
  path: "/shared",
  role: "owner",
  chats: [],
};

describe("SessionTree compact workspace actions", () => {
  let container: HTMLDivElement;
  let root: Root;
  let previousWidth: number;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    previousWidth = window.innerWidth;
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    act(() => root.render(
      <SessionTree
        workspaces={[workspace]}
        touchActions
        activeTerminalId={null}
        placedSessions={new Set()}
        liveSessions={new Set()}
        expanded={new Set()}
        sessionLists={new Map()}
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
      />,
    ));
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    Object.defineProperty(window, "innerWidth", { configurable: true, value: previousWidth });
    vi.unstubAllGlobals();
  });

  it("opens role-gated actions in a trapped sheet and restores trigger focus", () => {
    const trigger = container.querySelector<HTMLButtonElement>("[aria-controls='th-tree-overflow-ws-1']");
    expect(trigger).not.toBeNull();

    act(() => {
      trigger?.focus();
      trigger?.click();
    });

    const dialog = document.querySelector<HTMLElement>('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(container.querySelector(".th-tree-overflow")).toBeNull();
    expect(dialog?.textContent).toContain("sidebar.ws.rename");
    expect(dialog?.textContent).toContain("sidebar.ws.addTerminal");
    expect(dialog?.textContent).toContain("sidebar.ws.delete");
    expect(dialog?.querySelectorAll("button.th-tree-overflow-item")).toHaveLength(4);
    expect(document.activeElement?.closest('[role="dialog"]')).toBe(dialog);

    const close = dialog?.querySelector<HTMLButtonElement>(".th-modal-close");
    const lastAction = [...(dialog?.querySelectorAll<HTMLButtonElement>(".th-tree-overflow-item") ?? [])]
      .find((button) => button.textContent === "sidebar.ws.share");
    lastAction?.focus();
    act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true })));
    expect(document.activeElement).toBe(close);

    act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("dismisses the compact actions sheet from its backdrop", () => {
    const trigger = container.querySelector<HTMLButtonElement>("[aria-controls='th-tree-overflow-ws-1']");
    act(() => {
      trigger?.focus();
      trigger?.click();
    });
    const backdrop = document.querySelector<HTMLButtonElement>(".th-modal-backdrop");

    act(() => backdrop?.click());

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
});
