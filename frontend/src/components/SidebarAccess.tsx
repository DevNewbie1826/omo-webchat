import { createContext, useContext, useState } from "react";
import type { ReactNode } from "react";
import { useInviteInbox } from "../features/invites/useInviteInbox";
import { useTeamsManagement } from "../features/teams/useTeamsManagement";
import type { AuthUser } from "../features/auth/auth";
import { useT } from "../i18n";
import type { InviteInboxState } from "../features/invites/useInviteInbox";
import type { TeamsManagementState } from "../features/teams/useTeamsManagement";
import { InvitesDialog } from "./InvitesDialog";
import { TeamsDialog } from "./TeamsDialog";
import { ProvidersDialog } from "../features/providers/ProvidersDialog";
import { SkillsPluginsDialog } from "../features/resources/SkillsPluginsDialog";
import { SshKeysDialog } from "../features/sshKeys/SshKeysDialog";
import { UserMenu } from "./UserMenu";
import { IconMail } from "./icons";

interface SidebarAccessValue {
  readonly user: AuthUser | null;
  readonly invites: InviteInboxState;
  readonly teams: TeamsManagementState;
  readonly invitesOpen: boolean;
  readonly openInvites: () => void;
  readonly openTeams: () => void;
  readonly openProviders: () => void;
  readonly openResources: () => void;
  readonly openSshKeys: () => void;
}

const SidebarAccessContext = createContext<SidebarAccessValue | null>(null);

export interface SidebarAccessProviderProps {
  readonly user: AuthUser | null;
  readonly onProjectAccessChange?: () => void;
  readonly children: ReactNode;
}

export function SidebarAccessProvider({
  user,
  onProjectAccessChange,
  children,
}: SidebarAccessProviderProps) {
  const { t } = useT();
  const [invitesOpen, setInvitesOpen] = useState(false);
  const [teamsOpen, setTeamsOpen] = useState(false);
  const [providersOpen, setProvidersOpen] = useState(false);
  const [resourcesOpen, setResourcesOpen] = useState(false);
  const [sshKeysOpen, setSshKeysOpen] = useState(false);
  const invites = useInviteInbox(user !== null, t, onProjectAccessChange);
  const teams = useTeamsManagement(user !== null, t);
  const value: SidebarAccessValue = {
    user,
    invites,
    teams,
    invitesOpen,
    openInvites: () => setInvitesOpen(true),
    openTeams: () => setTeamsOpen(true),
    openProviders: () => setProvidersOpen(true),
    openResources: () => setResourcesOpen(true),
    openSshKeys: () => setSshKeysOpen(true),
  };

  return (
    <SidebarAccessContext.Provider value={value}>
      {children}
      {user !== null ? (
        <>
          <InvitesDialog open={invitesOpen} onClose={() => setInvitesOpen(false)} inbox={invites} />
          <TeamsDialog open={teamsOpen} onClose={() => setTeamsOpen(false)} user={user} teams={teams} />
          {user.mode === "multi-user" ? (
            <>
              <ProvidersDialog open={providersOpen} onClose={() => setProvidersOpen(false)} />
              <SshKeysDialog open={sshKeysOpen} onClose={() => setSshKeysOpen(false)} />
              <SkillsPluginsDialog
                open={resourcesOpen}
                onClose={() => setResourcesOpen(false)}
                user={user}
                teams={teams}
              />
            </>
          ) : null}
        </>
      ) : null}
    </SidebarAccessContext.Provider>
  );
}

function useSidebarAccess(): SidebarAccessValue {
  const access = useContext(SidebarAccessContext);
  if (access === null) throw new Error("Sidebar access controls require their provider");
  return access;
}

export function SidebarInviteButton() {
  const { user, invites, invitesOpen, openInvites } = useSidebarAccess();
  const { t } = useT();
  if (user === null) return null;
  const label = t("invites.sidebarLabel", { count: invites.invites.length });

  return (
    <button
      type="button"
      className="th-btn-icon th-sidebar-invite-button"
      title={label}
      aria-label={label}
      aria-haspopup="dialog"
      aria-expanded={invitesOpen}
      aria-controls="th-invites-dialog"
      onClick={openInvites}
    >
      <IconMail size={15} />
      {invites.invites.length > 0 ? (
        <span className="th-sidebar-invite-count" aria-hidden="true">{invites.invites.length}</span>
      ) : null}
    </button>
  );
}

export interface SidebarUserMenuProps {
  readonly user: AuthUser;
  readonly onLogout: () => void;
}

export function SidebarUserMenu({ user, onLogout }: SidebarUserMenuProps) {
  const { openTeams, openProviders, openResources, openSshKeys } = useSidebarAccess();
  return user.mode === "multi-user"
    ? (
      <UserMenu
        user={user}
        onLogout={onLogout}
        onOpenTeams={openTeams}
        onOpenProviders={openProviders}
        onOpenResources={openResources}
        onOpenSshKeys={openSshKeys}
      />
    )
    : <UserMenu user={user} onLogout={onLogout} onOpenTeams={openTeams} />;
}
