import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext } from "../../i18n";
import type { I18nValue } from "../../i18n";
import type { ToastKind } from "../../components/SessionTree";
import type { LayoutApi } from "../split/useLayout";
import { LiveSessionList } from "./LiveSessionList";
import type { LiveSessionSummary } from "./useLiveSessionSummaries";
import type { Workspace, WorkspaceSession } from "./workspace";
import { useWorkspaces } from "./useWorkspaces";

const follower: Workspace = {
  id: "shared",
  name: "Shared project",
  path: "/shared",
  role: "follower",
  chats: [{ id: "chat", name: "Read-only chat", provider: "omo" }],
};

const summary: LiveSessionSummary = {
  id: "chat",
  title: "Read-only chat",
  taskSideOversized: false,
  dagSideOversized: false,
  runningCount: 1,
  doneCount: 0,
  dagDone: 0,
  dagTotal: 0,
  lastLine: null,
  dagRunning: 1,
};

const catalogSession: WorkspaceSession = {
  id: "chat",
  name: "Read-only chat",
  source: "stored",
  recencyMs: 0,
};

const layout: LayoutApi = {
  root: { kind: "leaf", id: "pane", sessionId: null },
  focusedPaneId: "pane",
  placed: new Set(),
  focusPane: () => undefined,
  hasPane: () => true,
  assignSession: () => undefined,
  split: () => undefined,
  closePane: () => undefined,
  changeRatio: () => undefined,
  unplaceSession: () => undefined,
  focusSession: () => false,
};

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 13,
  setFontSize: () => undefined,
  t: (key) => key === "toast.sessionUseError"
    ? "Could not update this session's recent activity"
    : key,
};

describe("follower live-card activation", () => {
  let container: HTMLDivElement;
  let root: Root;
  let current: ReturnType<typeof useWorkspaces>;
  let notify: ReturnType<typeof vi.fn<(message: string, kind?: ToastKind) => void>>;
  let fetchRequest: ReturnType<typeof vi.fn>;
  let resolveTouch: ((response: Response) => void) | undefined;
  let workspace: Workspace;

  function Probe() {
    current = useWorkspaces({
      layout,
      notify,
      t: i18n.t,
      confirm: async () => true,
    });
    return (
      <I18nContext.Provider value={i18n}>
        <LiveSessionList
          summaries={[summary]}
          workspaces={current.workspaces}
          sessionLists={new Map([["shared", [catalogSession]]])}
          onSelect={(_workspace, terminal) => current.markSessionUsed("shared", terminal.id)}
          onOpen={async (openedWorkspace, session) => {
            current.markSessionUsed(openedWorkspace.id, session.id);
            return "opened";
          }}
        />
      </I18nContext.Provider>
    );
  }

  beforeEach(async () => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    notify = vi.fn();
    resolveTouch = undefined;
    fetchRequest = vi.fn(() => new Promise<Response>((resolve) => {
      resolveTouch = resolve;
    }));
    vi.stubGlobal("fetch", fetchRequest);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    workspace = follower;
    await act(async () => root.render(<Probe />));
    act(() => current.setWorkspaces([workspace]));
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("opens a follower chat without recency requests or generic errors", async () => {
    const liveCard = container.querySelector<HTMLButtonElement>(".th-overview-card-open");
    expect(liveCard?.textContent).toContain("Read-only chat");

    await act(async () => {
      liveCard?.click();
      await Promise.resolve();
      resolveTouch?.(new Response(null, { status: 204 }));
    });

    expect(fetchRequest).not.toHaveBeenCalled();
    expect(notify).not.toHaveBeenCalled();
  });

  it("opens a catalog-only follower chat through the async session path without touching recency", async () => {
    workspace = { ...follower, chats: [] };
    act(() => current.setWorkspaces([workspace]));
    const liveCard = container.querySelector<HTMLButtonElement>(".th-overview-card-open");

    await act(async () => {
      liveCard?.click();
      await Promise.resolve();
    });

    expect(fetchRequest).not.toHaveBeenCalled();
    expect(notify).not.toHaveBeenCalled();
  });

  it("keeps unrelated touch failures visible in the selected locale", async () => {
    workspace = { ...follower, role: "owner" };
    act(() => current.setWorkspaces([workspace]));
    fetchRequest.mockResolvedValueOnce(
      Response.json({ error: "internal failure" }, { status: 500 }),
    );
    const liveCard = container.querySelector<HTMLButtonElement>(".th-overview-card-open");

    await act(async () => {
      liveCard?.click();
      await Promise.resolve();
    });

    expect(notify).toHaveBeenCalledExactlyOnceWith(
      "Could not update this session's recent activity",
      "error",
    );
  });
});
