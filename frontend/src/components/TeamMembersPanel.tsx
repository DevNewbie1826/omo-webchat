import { useT } from "../i18n";
import type { Team, TeamMember, TeamRole } from "../features/teams/teams";

export interface TeamMembersPanelProps {
  readonly team: Team;
  readonly members: readonly TeamMember[];
  readonly currentUserId: string;
  readonly canManage: boolean;
  readonly busy: boolean;
  readonly onRoleChange: (userId: string, role: TeamRole) => Promise<void>;
  readonly onRemove: (userId: string) => Promise<void>;
}

export function TeamMembersPanel({
  team,
  members,
  currentUserId,
  canManage,
  busy,
  onRoleChange,
  onRemove,
}: TeamMembersPanelProps) {
  const { t } = useT();

  return (
    <section className="th-teams-section" aria-labelledby="th-teams-members-title">
      <h3 id="th-teams-members-title">{t("teams.members")}</h3>
      {members.length === 0 ? (
        <p className="th-teams-empty">{t("teams.noMembers")}</p>
      ) : (
        <ul className="th-team-members">
          {members.map((member) => {
            const memberIsOwner = member.id === team.ownerId;
            return (
              <li className="th-team-member" key={member.id}>
                <span className="th-team-identity">
                  <strong>
                    {member.displayName}
                    {member.id === currentUserId ? ` (${t("teams.you")})` : ""}
                  </strong>
                  {member.email ? <span>{member.email}</span> : null}
                </span>
                {canManage && !memberIsOwner ? (
                  <select
                    className="th-input th-team-role"
                    aria-label={t("teams.memberRole", { name: member.displayName })}
                    value={member.role}
                    disabled={busy}
                    onChange={(event) => {
                      const role = event.currentTarget.value;
                      if (role === "member" || role === "manager") {
                        void onRoleChange(member.id, role);
                      }
                    }}
                  >
                    <option value="member">{t("teams.member")}</option>
                    <option value="manager">{t("teams.manager")}</option>
                  </select>
                ) : (
                  <span className="th-project-share-role">
                    {memberIsOwner ? t("teams.owner") : t(`teams.${member.role}`)}
                  </span>
                )}
                {canManage && !memberIsOwner ? (
                  <button
                    className="th-btn th-btn--ghost"
                    type="button"
                    aria-label={t("teams.removeMember", { name: member.displayName })}
                    disabled={busy}
                    onClick={() => void onRemove(member.id)}
                  >
                    {t("projects.share.remove")}
                  </button>
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
