import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { useConfirm } from "./ConfirmDialog";
import { ModalDialog } from "./ModalDialog";
import { useT } from "../i18n";
import type { AuthUser } from "../features/auth/auth";
import type { TeamRole } from "../features/teams/teams";
import type { TeamsManagementState } from "../features/teams/useTeamsManagement";
import { IconTrash } from "./icons";
import { TeamMembersPanel } from "./TeamMembersPanel";
import { TeamInvitesPanel } from "./TeamInvitesPanel";
import "../styles/invites-teams.css";

export interface TeamsDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly user: AuthUser;
  readonly teams: TeamsManagementState;
}

export function TeamsDialog({ open, onClose, user, teams }: TeamsDialogProps) {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const [createName, setCreateName] = useState("");
  const [renameName, setRenameName] = useState("");
  const [transferTo, setTransferTo] = useState("");
  const titleId = "th-teams-title";
  const team = teams.selectedTeam;
  const isOwner = team !== null && team.ownerId === user.userId;
  const currentRole: TeamRole | null = team === null
    ? null
    : isOwner ? "manager" : team.members[user.userId] ?? null;
  const canManageMembers = isOwner || currentRole === "manager";
  const successorOptions = teams.members.filter((member) => member.id !== team?.ownerId);

  useEffect(() => {
    setRenameName(team?.name ?? "");
    setTransferTo(successorOptions[0]?.id ?? "");
  }, [team?.id, team?.name, teams.members]);

  const createTeam = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const name = createName.trim();
    if (name === "") return;
    void teams.createTeam(name).then(() => setCreateName(""));
  };

  const renameTeam = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (team === null || renameName.trim() === "") return;
    void teams.renameTeam(team.id, renameName.trim());
  };

  const deleteTeam = async (): Promise<void> => {
    if (team === null) return;
    const accepted = await confirm({
      title: t("teams.deleteConfirmTitle"),
      message: t("teams.deleteConfirm", { name: team.name }),
      confirmLabel: t("teams.delete"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (accepted) await teams.deleteTeam(team.id);
  };

  const leaveTeam = async (): Promise<void> => {
    if (team === null) return;
    const accepted = await confirm({
      title: t("teams.leaveConfirmTitle"),
      message: t("teams.leaveConfirmMessage", { name: team.name }),
      confirmLabel: t("teams.leaveConfirm"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (accepted) await teams.leaveTeam(team.id, isOwner ? transferTo : undefined);
  };

  return (
    <>
      <ModalDialog
        open={open}
        onClose={onClose}
        labelledBy={titleId}
        id="th-teams-dialog"
        closeLabel={t("common.close")}
      >
        <div className="th-teams">
          <header className="th-teams-header">
            <h2 id={titleId}>{t("teams.title")}</h2>
          </header>
          <div className="th-teams-body" aria-busy={teams.loading || teams.busy}>
            {teams.error !== null ? (
              <div className="th-alert th-alert--error" role="alert">
                <span>{teams.error}</span>
                <button className="th-btn th-btn--ghost" type="button" onClick={() => void teams.reload()}>
                  {t("teams.retry")}
                </button>
              </div>
            ) : null}
            {teams.notice !== null ? <p className="th-teams-notice" role="status">{teams.notice}</p> : null}
            {teams.loading && teams.teams.length === 0 ? (
              <p className="th-teams-status" role="status">{t("teams.loading")}</p>
            ) : null}
            <section className="th-teams-section" aria-labelledby="th-teams-create-title">
              <h3 id="th-teams-create-title">{t("teams.createTitle")}</h3>
              <form className="th-teams-form" onSubmit={createTeam}>
                <label className="th-field">
                  <span className="th-field-label">{t("teams.name")}</span>
                  <input
                    className="th-input"
                    required
                    maxLength={100}
                    value={createName}
                    disabled={teams.busy}
                    onChange={(event) => setCreateName(event.currentTarget.value)}
                  />
                </label>
                <button className="th-btn th-btn--primary" type="submit" disabled={teams.busy || createName.trim() === ""}>
                  {teams.busy ? t("teams.loadingAction") : t("teams.create")}
                </button>
              </form>
            </section>
            {teams.teams.length === 0 && !teams.loading ? (
              <p className="th-teams-empty">{t("teams.empty")}</p>
            ) : null}
            {teams.teams.length > 0 ? (
              <section className="th-teams-section" aria-labelledby="th-teams-list-title">
                <h3 id="th-teams-list-title">{t("teams.title")}</h3>
                <ul className="th-team-list">
                  {teams.teams.map((item) => {
                    const role = item.ownerId === user.userId
                      ? "manager"
                      : item.members[user.userId] ?? "member";
                    return (
                      <li className="th-team-row" key={item.id}>
                        <button
                          className="th-btn th-btn--ghost"
                          type="button"
                          aria-pressed={item.id === teams.selectedTeamId}
                          disabled={teams.busy}
                          onClick={() => teams.selectTeam(item.id)}
                        >
                          {item.name}
                        </button>
                        <span className="th-project-share-role">
                          {item.ownerId === user.userId ? t("teams.owner") : t(`teams.${role}`)}
                        </span>
                      </li>
                    );
                  })}
                </ul>
              </section>
            ) : null}
            {team !== null ? (
              <>
                {isOwner ? (
                  <section className="th-teams-section" aria-labelledby="th-teams-rename-title">
                    <h3 id="th-teams-rename-title">{t("teams.renameTitle")}</h3>
                    <form className="th-teams-form" onSubmit={renameTeam}>
                      <label className="th-field">
                        <span className="th-field-label">{t("teams.name")}</span>
                        <input
                          className="th-input"
                          required
                          maxLength={100}
                          value={renameName}
                          disabled={teams.busy}
                          onChange={(event) => setRenameName(event.currentTarget.value)}
                        />
                      </label>
                      <button className="th-btn th-btn--ghost" type="submit" disabled={teams.busy || renameName.trim() === team.name}>
                        {t("teams.rename")}
                      </button>
                    </form>
                    <button className="th-btn th-btn--danger" type="button" disabled={teams.busy} onClick={() => void deleteTeam()}>
                      <IconTrash size={15} />
                      {t("teams.delete")}
                    </button>
                  </section>
                ) : null}
                <TeamMembersPanel
                  team={team}
                  members={teams.members}
                  currentUserId={user.userId}
                  canManage={canManageMembers}
                  busy={teams.busy}
                  onRoleChange={(userId, role) => teams.setMemberRole(team.id, userId, role)}
                  onRemove={(userId) => teams.removeMember(team.id, userId)}
                />
                {canManageMembers ? (
                  <TeamInvitesPanel key={team.id} teamId={team.id} enabled={open} disabled={teams.busy} />
                ) : null}
                <section className="th-teams-section" aria-labelledby="th-teams-leave-title">
                  <h3 id="th-teams-leave-title">{t("teams.leave")}</h3>
                  {isOwner ? (
                    successorOptions.length > 0 ? (
                      <div className="th-team-leave">
                        <label className="th-field">
                          <span className="th-field-label">{t("teams.leaveTransfer")}</span>
                          <select
                            className="th-input"
                            value={transferTo}
                            disabled={teams.busy}
                            onChange={(event) => setTransferTo(event.currentTarget.value)}
                          >
                            {successorOptions.map((member) => (
                              <option value={member.id} key={member.id}>{member.displayName}</option>
                            ))}
                          </select>
                        </label>
                        <button className="th-btn th-btn--danger" type="button" disabled={teams.busy || transferTo === ""} onClick={() => void leaveTeam()}>
                          {t("teams.leave")}
                        </button>
                      </div>
                    ) : (
                      <p className="th-teams-empty">{t("teams.error.lastOwner")}</p>
                    )
                  ) : (
                    <button className="th-btn th-btn--ghost" type="button" disabled={teams.busy} onClick={() => void leaveTeam()}>
                      {t("teams.leave")}
                    </button>
                  )}
                </section>
              </>
            ) : null}
          </div>
        </div>
      </ModalDialog>
      {confirmDialog}
    </>
  );
}
