import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LayoutApi } from "../split/useLayout";
import { useWorkspaces } from "./useWorkspaces";
import { listWorkspaceSessions, listWorkspaces } from "./workspace";
import type { Workspace } from "./workspace";

vi.mock("./workspace", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./workspace")>();
  return {
    ...actual,
    listWorkspaceSessions: vi.fn(),
    listWorkspaces: vi.fn(),
  };
});

function deferred<T>(): {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
} {
  let resolve: (value: T) => void = () => undefined;
  const promise = new Promise<T>((settle) => { resolve = settle; });
  return { promise, resolve };
}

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

const initialWorkspace: Workspace = {
  id: "workspace-1",
  name: "Project",
  path: "/work/project",
  role: "owner",
  participants: [{ id: "u-alice", name: "Alice" }],
  chats: [{
    id: "chat-1",
    name: "Locally renamed chat",
    provider: "omo",
    engineOwner: "u-alice",
    engineOwnerName: "Alice",
  }],
};

const discoveredWorkspace: Workspace = {
  id: "workspace-1",
  name: "Project",
  path: "/work/project",
  role: "owner",
  participants: [{ id: "u-bob", name: "Bob" }],
  chats: [{
    id: "chat-1",
    name: "Server title",
    provider: "omo",
    engineOwner: "u-bob",
    engineOwnerName: "Bob",
  }],
};

describe("useWorkspaces discovery metadata", () => {
  let root: Root;
  let container: HTMLDivElement;
  let latest: ReturnType<typeof useWorkspaces> | undefined;

  function Probe(): ReactElement {
    latest = useWorkspaces({
      notify: () => undefined,
      t: (key) => key,
      layout,
      confirm: async () => true,
      discoveryEnabled: true,
    });
    return <div />;
  }

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.useFakeTimers();
    vi.mocked(listWorkspaces).mockReset();
    vi.mocked(listWorkspaceSessions).mockReset().mockResolvedValue({ items: [], nextCursor: "" });
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    latest = undefined;
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("refreshes author participants and engine owner without overwriting local chat names", async () => {
    const nextCatalog = deferred<readonly Workspace[]>();
    vi.mocked(listWorkspaces)
      .mockResolvedValueOnce([initialWorkspace])
      .mockReturnValueOnce(nextCatalog.promise);
    await act(async () => root.render(<Probe />));
    if (latest === undefined) throw new Error("Workspace hook did not mount");
    await act(async () => latest?.load());

    await act(async () => latest?.requestDiscovery());
    expect(listWorkspaces).toHaveBeenCalledTimes(2);
    await act(async () => {
      nextCatalog.resolve([discoveredWorkspace]);
      await nextCatalog.promise;
    });

    const workspace = latest?.workspaces[0];
    expect(workspace?.participants).toEqual([{ id: "u-bob", name: "Bob" }]);
    expect(workspace?.chats[0]?.engineOwner).toBe("u-bob");
    expect(workspace?.chats[0]?.engineOwnerName).toBe("Bob");
    expect(workspace?.chats[0]?.name).toBe("Locally renamed chat");
  });
});
