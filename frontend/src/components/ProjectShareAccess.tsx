import { useState } from "react";
import { useT } from "../i18n";
import type { Workspace } from "../features/workspace/workspace";
import type { ProjectSharingState, ShareRole, TransferRole } from "../features/workspace/useProjectSharing";

interface ProjectShareAccessProps {
  readonly workspace: Workspace;
  readonly sharing: ProjectSharingState;
}

export function ProjectShareAccess({ workspace, sharing }: ProjectShareAccessProps) {
  const { t } = useT();
  const [teamId, setTeamId] = useState("");
  const [teamRole, setTeamRole] = useState<ShareRole>("editor");
  const [transferUserId, setTransferUserId] = useState("");
  const [keepAs, setKeepAs] = useState<TransferRole>("editor");
  const canManage = (workspace.role ?? "owner") === "owner";
  if (!canManage) return null;

  const grantedTeamIds = new Set(
    sharing.members
      .filter((member) => member.principal.startsWith("team:"))
      .map((member) => member.id),
  );
  const availableTeams = sharing.teams.filter((team) => !grantedTeamIds.has(team.id));
  const transferCandidates = sharing.members.filter(
    (member) => member.principal.startsWith("user:") && member.role !== "owner",
  );

  return (
    <>
      <section className="th-project-share-section" aria-labelledby="th-project-share-teams">
        <h3 id="th-project-share-teams">{t("projects.share.teams")}</h3>
        {availableTeams.length > 0 ? (
          <form
            className="th-project-share-form"
            onSubmit={(event) => {
              event.preventDefault();
              if (teamId !== "") void sharing.addTeam(teamId, teamRole);
            }}
          >
            <label className="th-field">
              <span className="th-field-label">{t("projects.share.chooseTeam")}</span>
              <select
                className="th-input th-project-share-select"
                required
                value={teamId}
                onChange={(event) => setTeamId(event.currentTarget.value)}
              >
                <option value="">{t("projects.share.chooseTeam")}</option>
                {availableTeams.map((team) => <option value={team.id} key={team.id}>{team.name}</option>)}
              </select>
            </label>
            <label className="th-field">
              <span className="th-field-label">{t("projects.share.role")}</span>
              <select
                className="th-input th-project-share-select"
                value={teamRole}
                onChange={(event) => {
                  const role = event.currentTarget.value;
                  if (role === "editor" || role === "follower") setTeamRole(role);
                }}
              >
                <option value="editor">{t("projects.role.editor")}</option>
                <option value="follower">{t("projects.role.follower")}</option>
              </select>
            </label>
            <button className="th-btn th-btn--ghost" type="submit" disabled={sharing.busy}>
              {t("projects.share.addTeam")}
            </button>
          </form>
        ) : (
          <p className="th-project-share-empty">{t("projects.share.noTeams")}</p>
        )}
      </section>

      <section className="th-project-share-section" aria-labelledby="th-project-share-files">
        <h3 id="th-project-share-files">{t("projects.share.fileAccess")}</h3>
        <label className="th-project-share-toggle">
          <input
            type="checkbox"
            role="switch"
            checked={sharing.followersCanReadFiles}
            disabled={sharing.busy}
            onChange={(event) => void sharing.setFollowersCanReadFiles(event.currentTarget.checked)}
          />
          <span>{t("projects.share.followersReadFiles")}</span>
        </label>
      </section>

      <section className="th-project-share-section" aria-labelledby="th-project-share-owner">
        <h3 id="th-project-share-owner">{t("projects.share.ownership")}</h3>
        <div className="th-project-share-form th-project-share-transfer">
          <label className="th-field">
            <span className="th-field-label">{t("projects.share.newOwner")}</span>
            <select
              className="th-input th-project-share-select"
              value={transferUserId}
              disabled={transferCandidates.length === 0}
              onChange={(event) => setTransferUserId(event.currentTarget.value)}
            >
              <option value="">{t("projects.share.chooseOwner")}</option>
              {transferCandidates.map((member) => (
                <option key={member.id} value={member.id}>{member.name}</option>
              ))}
            </select>
          </label>
          <label className="th-field">
            <span className="th-field-label">{t("projects.share.keepAccess")}</span>
            <select
              className="th-input th-project-share-select"
              value={keepAs}
              onChange={(event) => {
                const role = event.currentTarget.value;
                if (role === "none" || role === "editor" || role === "follower") setKeepAs(role);
              }}
            >
              <option value="editor">{t("projects.role.editor")}</option>
              <option value="follower">{t("projects.role.follower")}</option>
              <option value="none">{t("projects.share.noAccess")}</option>
            </select>
          </label>
          <button
            className="th-btn th-btn--ghost"
            type="button"
            disabled={sharing.busy || transferUserId === ""}
            onClick={() => void sharing.transferOwnership(transferUserId, keepAs)}
          >
            {t("projects.share.transfer")}
          </button>
        </div>
      </section>
    </>
  );
}
