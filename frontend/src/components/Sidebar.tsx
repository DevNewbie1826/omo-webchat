import { useLayoutEffect, useRef } from "react";
import { useT } from "../i18n";
import { SessionTree } from "./SessionTree";
import type { ToastKind } from "./SessionTree";
import { IconChevron, IconPlus } from "./icons";
import { SidebarAccessProvider, SidebarInviteButton } from "./SidebarAccess";
import { SidebarFooter } from "./SidebarFooter";
import { SidebarNavigation } from "./SidebarNavigation";
import type { AuthUser } from "../features/auth/auth";
import { LiveSessionList } from "../features/workspace/LiveSessionList";
import { useSessionOpenAttempts } from "../features/workspace/useSessionOpenAttempts";
import "../styles/sidebar-live.css";
import type { Terminal, Workspace, WorkspaceParticipant, WorkspaceSession } from "../features/workspace/workspace";
import type { WorkspaceSessionPaging } from "../features/workspace/useWorkspaces";
import { useMediaQuery } from "../lib/useMediaQuery";
import { useSidebarLiveState } from "../features/workspace/useSidebarLiveState";
import type { LiveRecencyShare } from "../features/workspace/useSidebarLiveState";

export { MEMBERSHIP_MAX_RETRIES, MEMBERSHIP_RETRY_DELAY_MS } from "../features/workspace/useSidebarLiveState";
export type { LiveRecencyShare } from "../features/workspace/useSidebarLiveState";

export interface SidebarProps {
  readonly collapsed: boolean;
  readonly onToggleCollapse: () => void;
  readonly workspaces: readonly Workspace[];
  readonly activeTerminalId: string | null;
  readonly placedSessions: ReadonlySet<string>;
  readonly liveSessions: ReadonlySet<string>;
  readonly expanded: ReadonlySet<string>;
  readonly sessionLists: ReadonlyMap<string, readonly WorkspaceSession[]>;
  readonly sessionPages: ReadonlyMap<string, WorkspaceSessionPaging>;
  readonly onToggleExpanded: (wsId: string) => void;
  readonly onLoadMoreSessions: (wsId: string) => void;
  readonly onSelectTerminal: (ws: Workspace, tm: Terminal) => void;
  readonly onOpenSession: (ws: Workspace, session: WorkspaceSession) => Promise<"opened" | "session-active" | void>;
  readonly onAddWorkspace: () => void;
  readonly onAddTerminal: (ws: Workspace) => void;
  readonly onDeleteWorkspace: (ws: Workspace) => void;
  readonly onDeleteTerminal: (ws: Workspace, tm: Terminal) => void;
  readonly onTakeoverChat?: (ws: Workspace, tm: Terminal, owner: WorkspaceParticipant) => Promise<void>;
  readonly onRenameWorkspace: (ws: Workspace, name: string) => Promise<void>;
  readonly onRenameTerminal: (ws: Workspace, tm: Terminal, name: string) => Promise<void>;
  readonly onProjectAccessChange?: () => void;
  readonly authUser?: AuthUser | null;
  readonly onLogout: () => void;
  readonly notify: (msg: string, kind?: ToastKind) => void;
  /** Publishes the membership crawl's learned recency and live-owner
   * attribution to the shared owner (App), so every live surface orders from
   * the same source and the catalog scheduler refreshes the owning
   * workspaces. Fires whenever either map's content changes. */
  readonly onLiveRecencyChange?: (share: LiveRecencyShare) => void;
}

/** Viewport width below which the sidebar becomes a drawer. Keep in sync with the CSS @media queries. */
export const MOBILE_QUERY = "(max-width: 768px)";

export function Sidebar({
  collapsed,
  onToggleCollapse,
  workspaces,
  activeTerminalId,
  placedSessions,
  liveSessions,
  expanded,
  sessionLists,
  sessionPages,
  onToggleExpanded,
  onLoadMoreSessions,
  onSelectTerminal,
  onOpenSession,
  onAddWorkspace,
  onAddTerminal,
  onDeleteWorkspace,
  onDeleteTerminal,
  onTakeoverChat,
  onRenameWorkspace,
  onRenameTerminal,
  onProjectAccessChange,
  authUser,
  onLogout,
  notify,
  onLiveRecencyChange,
}: SidebarProps) {
  const { t } = useT();
  const isMobile = useMediaQuery(MOBILE_QUERY);
  const showTreeActions = useMediaQuery("(hover: none)");
  const toolbarToggle = useRef<HTMLButtonElement>(null);
  const railToggle = useRef<HTMLButtonElement>(null);
  const transferToggleFocus = useRef(false);
  const toggleCollapse = (event: React.MouseEvent<HTMLButtonElement>) => {
    transferToggleFocus.current = !isMobile && document.activeElement === event.currentTarget;
    onToggleCollapse();
  };
  useLayoutEffect(() => {
    if (!transferToggleFocus.current) return;
    (collapsed ? railToggle : toolbarToggle).current?.focus();
    transferToggleFocus.current = false;
  }, [collapsed]);
  const sessionOpen = useSessionOpenAttempts(onOpenSession);
  const {
    activeSessions,
    runningCounts,
    liveSummaries,
    totalRunningCount,
    aggregateSessionIds,
  } = useSidebarLiveState({
    workspaces,
    sessionLists,
    ...(onLiveRecencyChange ? { onLiveRecencyChange } : {}),
  });

  const hiddenMobileDrawer = isMobile && collapsed;
  return (
    <SidebarAccessProvider
      user={authUser ?? null}
      {...(onProjectAccessChange ? { onProjectAccessChange } : {})}
    >
    <>
      {isMobile && !collapsed && (
        <button
          type="button"
          className="th-backdrop"
          aria-label={t("sidebar.collapse")}
          onClick={onToggleCollapse}
        />
      )}
      <aside
        id="th-sidebar-content"
        className={`th-sidebar${collapsed ? " th-sidebar--collapsed" : ""}`}
        aria-hidden={hiddenMobileDrawer || undefined}
        {...(hiddenMobileDrawer ? { inert: "" } : {})}
      >
        <div
          id="th-sidebar-inner"
          className="th-sidebar-inner"
          aria-hidden={collapsed || undefined}
          {...(collapsed ? { inert: "" } : {})}
        >
          <SidebarNavigation
            collapsed={collapsed}
            mobile={isMobile}
            toggleRef={toolbarToggle}
            onToggleCollapse={toggleCollapse}
            onAddWorkspace={onAddWorkspace}
          />

          <div className="th-sidebar-body">
            {liveSummaries.length > 0 && (
              <div className="th-sidebar-live">
                <div className="th-sidebar-live-label">
                  {t("sidebar.sessions")}
                  {totalRunningCount > 0 && (
                    <span className="th-sidebar-live-count th-overview-card-running" aria-label={t("overview.runningAria", { n: totalRunningCount })}>
                      <span className="th-overview-card-running-dot" aria-hidden="true" />
                      {totalRunningCount}
                    </span>
                  )}
                </div>
                <LiveSessionList
                  summaries={liveSummaries}
                  workspaces={workspaces}
                  sessionLists={sessionLists}
                  onSelect={onSelectTerminal}
                  onOpen={sessionOpen.open}
                  openAttempts={sessionOpen.attempts}
                  showLastLine={false}
                  listClassName="th-sidebar-live-list"
                />
              </div>
            )}
            <div className="th-sidebar-section-label">{t("sidebar.title")}</div>
            <button type="button" className="th-btn-add" onClick={onAddWorkspace}>
              <IconPlus size={14} />
              {t("sidebar.addWorkspace")}
            </button>
            {workspaces.length === 0 ? (
              <div className="th-sidebar-empty">
                <span className="th-sidebar-empty-title">{t("sidebar.empty")}</span>
                <span className="th-sidebar-empty-hint">{t("sidebar.emptyHint")}</span>
              </div>
            ) : (
              <SessionTree
                workspaces={workspaces}
                touchActions={showTreeActions}
                activeTerminalId={activeTerminalId}
                placedSessions={placedSessions}
                liveSessions={liveSessions}
                runningCounts={runningCounts}
                activeSessions={activeSessions}
                aggregateSessionIds={aggregateSessionIds}
                expanded={expanded}
                sessionLists={sessionLists}
                sessionPages={sessionPages}
                onToggle={onToggleExpanded}
                onLoadMoreSessions={onLoadMoreSessions}
                onSelect={onSelectTerminal}
                onAddTerminal={onAddTerminal}
                onDeleteWorkspace={onDeleteWorkspace}
                onDeleteTerminal={onDeleteTerminal}
                {...(onTakeoverChat ? { onTakeoverChat } : {})}
                onRenameWorkspace={onRenameWorkspace}
                onRenameTerminal={onRenameTerminal}
                {...(onProjectAccessChange ? { onProjectAccessChange } : {})}
                {...(authUser !== undefined ? { authUser } : {})}
                notify={notify}
              />
            )}
          </div>

          <SidebarFooter user={authUser ?? null} onLogout={onLogout} runningChats={runningCounts.size} />
        </div>

        {collapsed && (
          <div className="th-sidebar-rail">
            <SidebarInviteButton />
            <button
              type="button"
              className="th-sidebar-toggle"
              ref={railToggle}
              title={t("sidebar.expand")}
              aria-label={t("sidebar.expand")}
              aria-expanded={!collapsed}
              aria-controls="th-sidebar-inner"
              onClick={toggleCollapse}
            >
              <IconChevron size={13} />
            </button>
          </div>
        )}
      </aside>
    </>
    </SidebarAccessProvider>
  );
}
