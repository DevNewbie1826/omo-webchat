import type { ReactNode } from "react";
import { IconMenu, IconPlus } from "./icons";
import { PresenceHero } from "./PresenceHero";
import { useT } from "../i18n";
import type { Workspace } from "../features/workspace/workspace";
import { PROJECT_PERMISSIONS } from "../features/workspace/projectPermissions";

export interface ChatEmptyStateProps {
  readonly mobile: boolean;
  readonly sidebarExpanded?: boolean;
  readonly sessionPicker?: ReactNode;
  readonly runningSessions?: ReactNode;
  readonly workspaces: readonly Workspace[];
  readonly onOpenSidebar: () => void;
  readonly onNewWorkspace: () => void;
  readonly onNewChat: () => void;
}

export interface ChatEmptyHeroProps {
  readonly hasWorkspaces: boolean;
  readonly canCreateChat: boolean;
  readonly onNewWorkspace: () => void;
  readonly onNewChat: () => void;
}

/** The action slot carries the mobile hero's CTA; the desktop picker omits
 * it and keeps its own create action at the foot of the list. */
export function ChatEmptyHero({ hasWorkspaces, canCreateChat, onNewWorkspace, onNewChat }: ChatEmptyHeroProps) {
  const { t } = useT();
  const showWorkspaceAction = !hasWorkspaces || !canCreateChat;
  return (
    <PresenceHero
      greeting={t("empty.greeting")}
      hint={t(hasWorkspaces ? "empty.hintResume" : "empty.hintStart")}
      action={(
        <button
          type="button"
          className="th-btn th-btn--primary th-empty-cta"
          onClick={showWorkspaceAction ? onNewWorkspace : onNewChat}
        >
          <IconPlus size={16} />
          {t(showWorkspaceAction ? "empty.newWorkspace" : "empty.newChat")}
        </button>
      )}
    />
  );
}

export function ChatEmptyState({
  mobile,
  sidebarExpanded = false,
  sessionPicker,
  runningSessions,
  workspaces,
  onOpenSidebar,
  onNewWorkspace,
  onNewChat,
}: ChatEmptyStateProps) {
  const { t } = useT();
  const canCreateChat = workspaces.some((workspace) =>
    PROJECT_PERMISSIONS[workspace.role ?? "owner"].createChat,
  );

  return (
    <div className="th-empty">
      {mobile && (
        <button
          type="button"
          className="th-btn-icon th-empty-menu"
          title={t("empty.menu")}
          aria-label={t("empty.menu")}
          aria-expanded={sidebarExpanded}
          aria-controls="th-sidebar-content"
          onClick={onOpenSidebar}
        >
          <IconMenu size={18} />
        </button>
      )}
      <ChatEmptyHero
        hasWorkspaces={workspaces.length > 0}
        canCreateChat={canCreateChat}
        onNewWorkspace={onNewWorkspace}
        onNewChat={onNewChat}
      />
      {runningSessions}
      {sessionPicker}
    </div>
  );
}
