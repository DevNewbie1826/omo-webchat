import { useState } from "react";
import { useT } from "../i18n";
import type { AuthUser } from "../features/auth/auth";
import { EngineRestartDialog } from "../features/system/EngineRestartDialog";
import { SystemStatsModal } from "../features/system/SystemStatsModal";
import { AdminConsoleDialog } from "../features/admin/AdminConsoleDialog";
import { IconLogOut } from "./icons";
import { SettingsMenu } from "./SettingsMenu";
import { SidebarUserMenu } from "./SidebarAccess";

export interface SidebarFooterProps {
  readonly user: AuthUser | null;
  readonly onLogout: () => void;
  readonly runningChats: number;
}

export function SidebarFooter({ user, onLogout, runningChats }: SidebarFooterProps) {
  const { t } = useT();
  const [statsOpen, setStatsOpen] = useState(false);
  const [engineRestartOpen, setEngineRestartOpen] = useState(false);
  const [adminOpen, setAdminOpen] = useState(false);

  return (
    <>
      <div className="th-sidebar-footer">
        <SettingsMenu
          user={user}
          onOpenStats={() => setStatsOpen(true)}
          onOpenEngineRestart={() => setEngineRestartOpen(true)}
          onOpenAdminConsole={() => setAdminOpen(true)}
        />
        {user ? (
          <SidebarUserMenu user={user} onLogout={onLogout} />
        ) : (
          <>
            <div className="th-sidebar-footer-spacer" />
            <button
              type="button"
              className="th-btn-icon"
              title={t("sidebar.logout")}
              aria-label={t("sidebar.logout")}
              onClick={onLogout}
            >
              <IconLogOut size={15} />
            </button>
          </>
        )}
      </div>
      <SystemStatsModal open={statsOpen} onClose={() => setStatsOpen(false)} />
      <EngineRestartDialog
        open={engineRestartOpen}
        onClose={() => setEngineRestartOpen(false)}
        runningChats={runningChats}
        mode={user?.mode ?? "password"}
      />
      {adminOpen && user !== null && user.admin && user.mode !== "password" ? (
        <AdminConsoleDialog
          open
          onClose={() => setAdminOpen(false)}
          user={user}
        />
      ) : null}
    </>
  );
}
