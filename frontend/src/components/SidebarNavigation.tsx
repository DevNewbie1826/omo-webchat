import type { MouseEvent, RefObject } from "react";
import { useT } from "../i18n";
import { IconChevron, IconPlus, IconX } from "./icons";
import { SidebarInviteButton } from "./SidebarAccess";

export interface SidebarNavigationProps {
  readonly collapsed: boolean;
  readonly mobile: boolean;
  readonly toggleRef: RefObject<HTMLButtonElement>;
  readonly onToggleCollapse: (event: MouseEvent<HTMLButtonElement>) => void;
  readonly onAddWorkspace: () => void;
}

export function SidebarNavigation({
  collapsed,
  mobile,
  toggleRef,
  onToggleCollapse,
  onAddWorkspace,
}: SidebarNavigationProps) {
  const { t } = useT();

  return (
    <div className="th-sidebar-nav">
      <span className="th-sidebar-logo">
        <img className="th-sidebar-logo-icon" src="./icon-192.png" alt="" />
        <span className="th-sidebar-brand">{t("sidebar.nav.brand")}</span>
      </span>
      <div className="th-sidebar-nav-actions">
        <SidebarInviteButton />
        <button
          type="button"
          className="th-btn-icon"
          title={t("sidebar.addWorkspace")}
          aria-label={t("sidebar.addWorkspace")}
          onClick={onAddWorkspace}
        >
          <IconPlus size={15} />
        </button>
        {mobile ? (
          <button
            type="button"
            className="th-btn-icon"
            title={t("sidebar.collapse")}
            aria-expanded={!collapsed}
            aria-controls="th-sidebar-inner"
            onClick={onToggleCollapse}
          >
            <IconX size={15} />
          </button>
        ) : (
          <button
            type="button"
            className="th-btn-icon th-sidebar-toggle"
            ref={toggleRef}
            title={t("sidebar.collapse")}
            aria-label={t("sidebar.collapse")}
            aria-expanded={!collapsed}
            aria-controls="th-sidebar-inner"
            onClick={onToggleCollapse}
          >
            <IconChevron size={15} />
          </button>
        )}
      </div>
    </div>
  );
}
