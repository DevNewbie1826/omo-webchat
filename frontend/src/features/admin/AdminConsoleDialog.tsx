import { useCallback, useId, useRef, useState } from "react";
import type { KeyboardEvent, ReactElement } from "react";
import type { AuthUser } from "../auth/auth";
import { useT } from "../../i18n";
import { ModalDialog } from "../../components/ModalDialog";
import { useConfirm } from "../../components/ConfirmDialog";
import { IconGlobe, IconKey, IconUsers } from "../../components/icons";
import { AdminUsersPanel } from "./AdminUsersPanel";
import { SharedCredentialsPanel } from "./SharedCredentialsPanel";
import { GlobalResourcesPanel } from "./GlobalResourcesPanel";
import "../../styles/admin-console.css";

type AdminTab = "users" | "credentials" | "resources";
type DirtyPanel = "credentials" | "resources";

export interface AdminConsoleDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly user: AuthUser;
}

export function AdminConsoleDialog({ open, onClose, user }: AdminConsoleDialogProps) {
  const { t } = useT();
  const { confirm, dialog: discardDialog } = useConfirm(t);
  const titleId = useId();
  const [activeTab, setActiveTab] = useState<AdminTab>("users");
  const [visitedTabs, setVisitedTabs] = useState<ReadonlySet<AdminTab>>(() => new Set(["users"]));
  const dirtyPanels = useRef<Record<DirtyPanel, boolean>>({
    credentials: false,
    resources: false,
  });
  const tabRefs = useRef<Partial<Record<AdminTab, HTMLButtonElement>>>({});
  const usersTab = { id: "users", label: t("admin.tabs.users"), icon: <IconUsers /> } as const;
  const tabs: readonly { readonly id: AdminTab; readonly label: string; readonly icon: ReactElement }[] =
    user.mode === "multi-user"
      ? [
        usersTab,
        { id: "credentials", label: t("admin.tabs.credentials"), icon: <IconKey /> },
        { id: "resources", label: t("admin.tabs.resources"), icon: <IconGlobe /> },
      ]
      : [usersTab];
  const tabId = (tab: string): string => `th-admin-tab-${tab}`;
  const panelId = (tab: string): string => `th-admin-panel-${tab}`;

  const setPanelDirty = useCallback((panel: DirtyPanel, dirty: boolean): void => {
    dirtyPanels.current[panel] = dirty;
  }, []);
  const setCredentialsDirty = useCallback(
    (dirty: boolean): void => setPanelDirty("credentials", dirty),
    [setPanelDirty],
  );
  const setResourcesDirty = useCallback(
    (dirty: boolean): void => setPanelDirty("resources", dirty),
    [setPanelDirty],
  );

  const activateTab = (tab: AdminTab): void => {
    setActiveTab(tab);
    setVisitedTabs((current) => {
      if (current.has(tab)) return current;
      const next = new Set(current);
      next.add(tab);
      return next;
    });
  };

  const onTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    let targetIndex: number;
    switch (event.key) {
      case "ArrowRight":
      case "ArrowDown":
        targetIndex = (index + 1) % tabs.length;
        break;
      case "ArrowLeft":
      case "ArrowUp":
        targetIndex = (index + tabs.length - 1) % tabs.length;
        break;
      case "Home":
        targetIndex = 0;
        break;
      case "End":
        targetIndex = tabs.length - 1;
        break;
      default:
        return;
    }
    event.preventDefault();
    const target = tabs[targetIndex];
    if (target === undefined) return;
    activateTab(target.id);
    tabRefs.current[target.id]?.focus();
  };

  const close = async (): Promise<void> => {
    if (dirtyPanels.current.credentials || dirtyPanels.current.resources) {
      const discard = await confirm({
        title: t("admin.drafts.discardTitle"),
        message: t("admin.drafts.discardMessage"),
        confirmLabel: t("admin.drafts.discardConfirm"),
        cancelLabel: t("common.cancel"),
        danger: true,
      });
      if (!discard) return;
    }
    dirtyPanels.current = { credentials: false, resources: false };
    onClose();
  };

  return (
    <ModalDialog
      open={open}
      onClose={() => { void close(); }}
      labelledBy={titleId}
      id="th-admin-dialog"
      closeLabel={t("common.close")}
    >
      <div className={`th-admin${tabs.length === 1 ? " th-admin--single" : ""}`}>
        <header className="th-admin-header">
          <h2 id={titleId}>{t("admin.title")}</h2>
          <p className="th-admin-subtitle">{t("admin.subtitle")}</p>
        </header>
        <div className="th-admin-layout">
          {/* Orientation flips to horizontal under 720px; keys handle both axes. */}
          <div className="th-admin-tabs" role="tablist" aria-label={t("admin.tabs.label")} aria-orientation="vertical">
            {tabs.map((tab, index) => (
              <button
                className="th-admin-tab"
                type="button"
                role="tab"
                id={tabId(tab.id)}
                aria-controls={panelId(tab.id)}
                aria-selected={activeTab === tab.id}
                tabIndex={activeTab === tab.id ? 0 : -1}
                ref={(element) => {
                  if (element === null) delete tabRefs.current[tab.id];
                  else tabRefs.current[tab.id] = element;
                }}
                key={tab.id}
                onClick={() => activateTab(tab.id)}
                onKeyDown={(event) => onTabKeyDown(event, index)}
              >
                {tab.icon}
                <span>{tab.label}</span>
              </button>
            ))}
          </div>
          {tabs.map((tab) => (
            <div
              className="th-admin-body"
              id={panelId(tab.id)}
              role="tabpanel"
              aria-labelledby={tabId(tab.id)}
              hidden={activeTab !== tab.id}
              key={tab.id}
            >
              {visitedTabs.has(tab.id) ? (
                tab.id === "users" ? <AdminUsersPanel /> :
                  tab.id === "credentials" && user.mode === "multi-user"
                    ? <SharedCredentialsPanel onDirtyChange={setCredentialsDirty} />
                    : tab.id === "resources" && user.mode === "multi-user"
                      ? <GlobalResourcesPanel onDirtyChange={setResourcesDirty} />
                      : null
              ) : null}
            </div>
          ))}
        </div>
      </div>
      {discardDialog}
    </ModalDialog>
  );
}
