import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { deferred } from "../../App.testHarness";
import type { LayoutApi } from "../split/useLayout";
import type { WorkspaceSessionPage, Workspace } from "./workspace";
import { CATALOG_REFRESH_DELAY_MS, RECENCY_REFRESH_INTERVAL_MS, useWorkspaces } from "./useWorkspaces";

const workspace: Workspace = { id: "ws", name: "Workspace", path: "/work", chats: [
  { id: "web", name: "Web", provider: "omo" },
] };
const disk = { id: "disk", name: "Disk", source: "stored", recencyMs: 100 } as const;
const web = { id: "web", name: "Web", source: "stored", recencyMs: 80 } as const;
const layout: LayoutApi = {
  root: { kind: "leaf", id: "pane", sessionId: null }, focusedPaneId: "pane", placed: new Set(),
  focusPane: vi.fn(), hasPane: () => true, assignSession: vi.fn(), split: vi.fn(), closePane: vi.fn(),
  changeRatio: vi.fn(), unplaceSession: vi.fn(), focusSession: () => false,
};
let root: Root;
let container: HTMLDivElement;
let current: ReturnType<typeof useWorkspaces>;
let pages: ReturnType<typeof deferred<WorkspaceSessionPage>>[];
let touches: ReturnType<typeof deferred<{ readonly recencyMs: number }>>[];
let touchStatuses: Map<number, number>;
let paths: string[];
let liveWorkspaces: Workspace[];
let mounted: boolean;
const notify = vi.fn();
let translate: (key: string) => string;
function Probe() {
  current = useWorkspaces({ layout, notify, t: translate, confirm: async () => true });
  return null;
}
beforeEach(async () => {
  vi.useFakeTimers(); vi.setSystemTime(1000);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  localStorage.clear(); paths = []; pages = []; touches = []; touchStatuses = new Map(); notify.mockClear();
  translate = key => key;
  liveWorkspaces = [workspace]; mounted = true;
  vi.stubGlobal("fetch", async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://localhost");
    paths.push(`${init?.method ?? "GET"} ${url.pathname}`);
    if (init?.method === "DELETE") return new Response(null, { status: 204 });
    if (url.pathname === "/api/workspaces") return Response.json(liveWorkspaces);
    if (url.pathname.endsWith("/touch")) {
      const index = touches.length;
      const touch = deferred<{ readonly recencyMs: number }>(); touches.push(touch);
      return Response.json(await touch.promise, { status: touchStatuses.get(index) ?? 200 });
    }
    if (url.pathname.endsWith("/sessions")) {
      const page = deferred<WorkspaceSessionPage>(); pages.push(page);
      return Response.json(await page.promise);
    }
    throw new Error(`Unexpected URL ${url}`);
  });
  container = document.createElement("div"); document.body.append(container); root = createRoot(container);
  await act(async () => root.render(<Probe />));
  await act(async () => current.load());
  act(() => current.ensureSessionsLoaded("ws"));
  await act(async () => pages[0]?.resolve({ items: [disk, web], nextCursor: "more" }));
});
afterEach(async () => {
  if (mounted) await act(async () => root.unmount());
  container.remove(); localStorage.clear();
  vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks();
});
function rows() { return current.sessionLists.get("ws")?.map(row => [row.id, row.recencyMs]); }

it("sorts all loaded rows numerically with ordinal ties when a continuation contains newer activity", async () => {
  // Given: loaded disk and stored rows, with a continuation in flight.
  act(() => { void current.loadMoreSessions("ws"); });
  // When: a newer row plus an updated overlap arrives on the next page.
  await act(async () => pages[1]?.resolve({ items: [
    { ...web, recencyMs: 150 }, { ...disk, id: "A", recencyMs: 120 }, { ...disk, id: "a", recencyMs: 120 },
  ], nextCursor: "" }));
  // Then: neither source priority nor page concatenation affects recency.
  expect(rows()).toEqual([["web", 150], ["A", 120], ["a", 120], ["disk", 100]]);
});

it("persists explicit use without blocking local activation and rejects older use responses", async () => {
  // Given: two explicit activations with distinct server confirmations.
  act(() => current.markSessionUsed("ws", "web"));
  expect(rows()?.[0]).toEqual(["web", 1000]);
  vi.setSystemTime(2000);
  act(() => current.markSessionUsed("ws", "web"));
  // When: the newer request completes before the older request.
  await act(async () => touches[1]?.resolve({ recencyMs: 1800 }));
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  // Then: server confirmation wins over optimistic/client time and old responses.
  expect(paths.filter(path => path.endsWith("/touch"))).toEqual([
    "POST /api/workspaces/ws/chats/web/touch", "POST /api/workspaces/ws/chats/web/touch",
  ]);
  expect(rows()?.[0]).toEqual(["web", 1800]);
});

it.each([403, 404, null] as const)("does not report an error when touch is denied or a follower no-ops (%s)", async status => {
  if (status === null) act(() => current.setWorkspaces([{ ...workspace, role: "follower" }]));
  else touchStatuses.set(0, status);
  act(() => current.markSessionUsed("ws", "web"));

  if (status !== null) await act(async () => touches[0]?.resolve({ recencyMs: 0 }));

  expect(rows()).toEqual([["disk", 100], ["web", 80]]);
  expect(paths.filter(path => path.endsWith("/touch"))).toEqual(
    status === null ? [] : ["POST /api/workspaces/ws/chats/web/touch"],
  );
  expect(notify).not.toHaveBeenCalled();
});

it("uses the active locale when session-use persistence fails", async () => {
  // Given: the request starts while the interface is Korean.
  touchStatuses.set(0, 500);
  translate = key => key === "toast.sessionUseError" ? "최근 활동을 업데이트하지 못했습니다" : key;
  await act(async () => root.render(<Probe />));
  act(() => current.markSessionUsed("ws", "web"));

  // When: the user changes the interface to English before the request fails.
  translate = key => key === "toast.sessionUseError" ? "Could not update this session's recent activity" : key;
  await act(async () => root.render(<Probe />));
  await act(async () => touches[0]?.resolve({ recencyMs: 0 }));

  // Then: the operation-specific error uses the currently selected language.
  expect(notify).toHaveBeenCalledExactlyOnceWith("Could not update this session's recent activity", "error");
});

it.each([true, false])("retains an older successful use when the newer use fails (successFirst=%s)", async successFirst => {
  // Given: A and B overlap, but only A will persist successfully.
  touchStatuses.set(1, 500);
  act(() => current.markSessionUsed("ws", "web"));
  vi.setSystemTime(2000);
  act(() => current.markSessionUsed("ws", "web"));
  expect(touches).toHaveLength(2);
  expect(rows()).toEqual([["web", 2000], ["disk", 100]]);
  const first = successFirst ? 0 : 1;
  const last = successFirst ? 1 : 0;
  // When: the two real HTTP responses settle in either order.
  await act(async () => touches[first]?.resolve({ recencyMs: first === 0 ? 900 : 0 }));
  expect(rows()).toEqual(successFirst
    ? [["web", 2000], ["disk", 100]]
    : [["disk", 100], ["web", 80]]);
  await act(async () => touches[last]?.resolve({ recencyMs: last === 0 ? 900 : 0 }));
  // Then: A's confirmed use survives B's rollback.
  expect(rows()).toEqual([["web", 900], ["disk", 100]]);
  expect(notify).toHaveBeenCalledExactlyOnceWith("toast.sessionUseError", "error");
});

it.each([true, false])("ignores old use responses after the same ID is recreated (successFirst=%s)", async successFirst => {
  // Given: two requests belong to a deleted incarnation, not its replacement.
  touchStatuses.set(1, 500);
  act(() => current.markSessionUsed("ws", "web"));
  vi.setSystemTime(2000);
  act(() => current.markSessionUsed("ws", "web"));
  const chat = workspace.chats[0]; if (!chat) throw new Error("fixture missing chat");
  await act(async () => current.handleDeleteTerminal(workspace, chat));
  act(() => current.addCreatedSession("ws", { ...chat, name: "Replacement" }));
  act(() => current.markSessionUsed("ws", "web"));
  await act(async () => touches[2]?.resolve({ recencyMs: 700 }));
  notify.mockClear();
  // When: stale success and failure settle after the replacement is confirmed.
  const first = successFirst ? 0 : 1;
  const last = successFirst ? 1 : 0;
  await act(async () => touches[first]?.resolve({ recencyMs: first === 0 ? 9000 : 0 }));
  await act(async () => touches[last]?.resolve({ recencyMs: last === 0 ? 9000 : 0 }));
  // Then: neither stale request changes the replacement's recency or metadata.
  expect(rows()).toEqual([["web", 700], ["disk", 100]]);
  expect(current.sessionLists.get("ws")?.find(item => item.id === "web")?.name).toBe("Replacement");
  expect(notify).not.toHaveBeenCalled();
});

it("settles an unassigned creation to canonical recency without recording use", async () => {
  // Given: creation used the browser clock, but no pane activated it.
  act(() => current.addCreatedSession("ws", { id: "created", name: "Created", provider: "omo" }));
  expect(rows()?.[0]).toEqual(["created", 1000]);
  act(() => { void current.loadMoreSessions("ws"); });
  // When: the continuation carries the authoritative created row.
  await act(async () => pages[1]?.resolve({ items: [
    { id: "created", name: "Created", source: "stored", recencyMs: 900 },
  ], nextCursor: "" }));
  // Then: the temporary creation clock is retired, without a touch.
  expect(rows()).toEqual([["created", 900], ["disk", 100], ["web", 80]]);
  expect(paths.filter(path => path.endsWith("/touch"))).toEqual([]);
});

it("retains confirmed use and continuation rows when an older head refresh arrives", async () => {
  // Given: a loaded continuation and confirmed activation.
  act(() => { void current.loadMoreSessions("ws"); });
  await act(async () => pages[1]?.resolve({ items: [{ ...disk, id: "tail", recencyMs: 10 }], nextCursor: "" }));
  act(() => current.markSessionUsed("ws", "web"));
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  // When: the bounded refresh returns an older snapshot.
  await act(async () => vi.advanceTimersByTime(CATALOG_REFRESH_DELAY_MS));
  await act(async () => pages[2]?.resolve({ items: [disk, web], nextCursor: "more" }));
  // Then
  expect(rows()).toEqual([["web", 900], ["disk", 100], ["tail", 10]]);
});

it("does not resurrect a deleted row when a page or usage response arrives late", async () => {
  // Given: in-flight use and continuation requests for a row being deleted.
  act(() => current.markSessionUsed("ws", "web"));
  act(() => { void current.loadMoreSessions("ws"); });
  const chat = workspace.chats[0]; if (!chat) throw new Error("fixture missing chat");
  await act(async () => current.handleDeleteTerminal(workspace, chat));
  // When
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  await act(async () => pages[1]?.resolve({ items: [web], nextCursor: "" }));
  // Then
  expect(rows()).toEqual([["disk", 100]]);
});

it("does not restore a removed workspace when an old page resolves", async () => {
  // Given
  act(() => current.markSessionUsed("ws", "web"));
  act(() => { void current.loadMoreSessions("ws"); });
  await act(async () => current.handleDeleteWorkspace(workspace));
  // When
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  await act(async () => pages[1]?.resolve({ items: [web], nextCursor: "" }));
  // Then
  expect(current.sessionLists.has("ws")).toBe(false);
  expect(current.sessionPages.has("ws")).toBe(false);
});

it("keeps server activity observed under an optimistic use when confirmation is older", async () => {
  // Given: optimistic use is ahead of the server clock.
  act(() => current.markSessionUsed("ws", "web"));
  act(() => { void current.loadMoreSessions("ws"); });
  await act(async () => pages[1]?.resolve({ items: [{ ...web, recencyMs: 900 }], nextCursor: "" }));
  // When: explicit-use confirmation is older than the observed file activity.
  await act(async () => touches[0]?.resolve({ recencyMs: 200 }));
  // Then: lowering the optimistic clock must not discard known server activity.
  expect(rows()).toEqual([["web", 900], ["disk", 100]]);
});

it("rolls back optimistic use and reports failure when the endpoint returns malformed recency", async () => {
  // Given
  notify.mockClear();
  act(() => current.markSessionUsed("ws", "web"));
  // When: the wire returns null (JSON representation of NaN).
  await act(async () => touches[0]?.resolve({ recencyMs: Number.NaN }));
  // Then
  expect(rows()).toEqual([["disk", 100], ["web", 80]]);
  expect(notify).toHaveBeenCalledWith("toast.sessionUseError", "error");
});

it("retains newer title metadata when an earlier use response completes", async () => {
  // Given
  act(() => current.markSessionUsed("ws", "web"));
  act(() => current.handleChatName("ws", "web", "Confirmed title"));
  // When
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  // Then
  expect(current.sessionLists.get("ws")?.find(item => item.id === "web")?.name).toBe("Confirmed title");
});

it("reconciles a newly created row to authoritative use time when the client clock is ahead", async () => {
  // Given
  act(() => current.addCreatedSession("ws", { id: "created", name: "Created", provider: "omo" }));
  act(() => current.markSessionUsed("ws", "created"));
  // When
  await act(async () => touches[0]?.resolve({ recencyMs: 900 }));
  // Then
  expect(rows()?.[0]).toEqual(["created", 900]);
});

it("keeps the recency cadence firing while the live inputs keep changing", async () => {
  // Given: the live owner is registered with the catalog scheduler.
  act(() => current.setRecencyTargets(["ws"]));
  expect(paths.filter(path => path === "GET /api/workspaces/ws/sessions")).toHaveLength(1);
  // When: fifteen 4s live ticks each re-publish equal targets (fresh array
  // identity) alongside other live-driven state replacements.
  let resolved = 1;
  for (let tick = 1; tick <= 15; tick++) {
    await act(async () => vi.advanceTimersByTime(4000));
    act(() => {
      current.setRecencyTargets(["ws"]);
      current.handleChatName("ws", "web", `Live ${tick}`);
    });
    while (resolved < pages.length) {
      const page = pages[resolved]; resolved++;
      await act(async () => page?.resolve({ items: [disk, web], nextCursor: "" }));
    }
  }
  // Then: 60s elapsed, the 15s cadence fired exactly 4 times - never starved
  // by changing live inputs, never duplicated by them.
  expect(paths.filter(path => path === "GET /api/workspaces/ws/sessions")).toHaveLength(5);
});

it("refreshes only the workspaces that own live sessions", async () => {
  // Given: two ready workspaces; only ws-a owns a live session (learned via
  // the membership crawl, not the legacy chat list).
  const wsA: Workspace = { id: "ws-a", name: "A", path: "/a", chats: [] };
  const wsB: Workspace = { id: "ws-b", name: "B", path: "/b", chats: [] };
  liveWorkspaces = [wsA, wsB];
  await act(async () => current.load());
  act(() => { current.ensureSessionsLoaded("ws-a"); current.ensureSessionsLoaded("ws-b"); });
  await act(async () => pages[1]?.resolve({ items: [], nextCursor: "" }));
  await act(async () => pages[2]?.resolve({ items: [], nextCursor: "" }));
  expect(paths.filter(path => path === "GET /api/workspaces/ws-a/sessions")).toHaveLength(1);
  expect(paths.filter(path => path === "GET /api/workspaces/ws-b/sessions")).toHaveLength(1);
  // When: the consumer registers only the resolved owner.
  act(() => current.setRecencyTargets(["ws-a"]));
  await act(async () => vi.advanceTimersByTime(RECENCY_REFRESH_INTERVAL_MS));
  // Then: exactly one scheduled refresh, and only for the owner.
  expect(paths.filter(path => path === "GET /api/workspaces/ws-a/sessions")).toHaveLength(2);
  expect(paths.filter(path => path === "GET /api/workspaces/ws-b/sessions")).toHaveLength(1);
  await act(async () => pages[3]?.resolve({ items: [], nextCursor: "" }));
  // When: the feed carries only excluded legacy rows, no targets remain.
  act(() => current.setRecencyTargets([]));
  await act(async () => vi.advanceTimersByTime(RECENCY_REFRESH_INTERVAL_MS * 4));
  // Then: the cadence is disarmed - zero further requests for any workspace.
  expect(paths.filter(path => path === "GET /api/workspaces/ws-a/sessions")).toHaveLength(2);
  expect(paths.filter(path => path === "GET /api/workspaces/ws-b/sessions")).toHaveLength(1);
});

it("keeps the armed cadence for a stable owner while other owners join and leave", async () => {
  // Given: two ready workspaces; ws-1 owns a live session throughout while
  // ws-2's session alternates in and out of the live responses every 4s.
  const wsA: Workspace = { id: "ws-1", name: "A", path: "/a", chats: [] };
  const wsB: Workspace = { id: "ws-2", name: "B", path: "/b", chats: [] };
  liveWorkspaces = [wsA, wsB];
  await act(async () => current.load());
  act(() => { current.ensureSessionsLoaded("ws-1"); current.ensureSessionsLoaded("ws-2"); });
  await act(async () => pages[1]?.resolve({ items: [], nextCursor: "" }));
  await act(async () => pages[2]?.resolve({ items: [], nextCursor: "" }));
  expect(paths.filter(path => path === "GET /api/workspaces/ws-1/sessions")).toHaveLength(1);
  act(() => current.setRecencyTargets(["ws-1"]));
  // When: 60s elapse with ws-2 joining and leaving the target set between
  // deadlines - the stable owner's armed cadence must survive the churn.
  let resolved = 3;
  for (let tick = 1; tick <= 15; tick++) {
    await act(async () => vi.advanceTimersByTime(4000));
    act(() => current.setRecencyTargets(tick % 2 === 1 ? ["ws-1", "ws-2"] : ["ws-1"]));
    while (resolved < pages.length) {
      const page = pages[resolved]; resolved++;
      await act(async () => page?.resolve({ items: [], nextCursor: "" }));
    }
  }
  // Then: ws-1 was refreshed on EVERY 15s deadline - exactly 4 scheduled
  // requests on top of the first page, none starved by owner churn.
  expect(paths.filter(path => path === "GET /api/workspaces/ws-1/sessions")).toHaveLength(5);
});

it("disarms the recency cadence on unmount", async () => {
  // Given
  act(() => current.setRecencyTargets(["ws"]));
  // When
  await act(async () => root.unmount()); mounted = false;
  await act(async () => vi.advanceTimersByTime(RECENCY_REFRESH_INTERVAL_MS * 3));
  // Then: only the harness's first page was ever requested.
  expect(paths.filter(path => path === "GET /api/workspaces/ws/sessions")).toHaveLength(1);
});

it("marks a workspace access removed when its chat reports revoked access", () => {
  // Given: the loaded chat session exposes its project access transition.
  const session = current.sessions.get("web");
  if (!session) throw new Error("expected the loaded workspace chat session");
  const onAccessRemoved = session.onAccessRemoved;
  if (!onAccessRemoved) throw new Error("expected the session access-removal callback");

  // When: the chat session reports access_revoked through that public callback.
  act(() => onAccessRemoved());

  // Then: the sidebar's workspace record carries the revoked state.
  expect(current.workspaces).toEqual([{ ...workspace, accessRemoved: true }]);
});

it("clears stale access-removed state when a live role update restores membership", () => {
  // Given: the workspace is revoked and a new live chat reports role changes.
  act(() => current.setWorkspaces([{ ...workspace, role: "follower", accessRemoved: true }]));
  const session = current.sessions.get("web");
  if (!session?.onRoleChange) throw new Error("expected the live role-change callback");

  // When: the live chat reports the user's restored editor role.
  act(() => session.onRoleChange?.("editor"));

  // Then: the sidebar no longer labels an accessible project as removed.
  expect(current.workspaces).toEqual([{ ...workspace, role: "editor", accessRemoved: false }]);
});
