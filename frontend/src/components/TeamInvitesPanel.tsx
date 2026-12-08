import { useState } from "react";
import type { FormEvent } from "react";
import { useT } from "../i18n";
import type { Invite } from "../features/invites/invites";
import type { TeamRole } from "../features/teams/teams";
import { useTeamInvites } from "../features/teams/useTeamInvites";

export interface TeamInvitesPanelProps {
  readonly teamId: string;
  readonly enabled: boolean;
  readonly disabled: boolean;
}

function teamRoleLabel(invite: Invite, t: (key: string) => string): string {
  if (invite.role === "editor") return t("teams.manager");
  if (invite.role === "follower") return t("teams.member");
  return t(`teams.${invite.role}`);
}

export function TeamInvitesPanel({ teamId, enabled, disabled }: TeamInvitesPanelProps) {
  const { lang, t } = useT();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<TeamRole>("member");
  const invites = useTeamInvites(enabled, teamId, t);
  const dateFormatter = new Intl.DateTimeFormat(lang, { dateStyle: "medium" });

  const createInvite = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const address = email.trim();
    if (address !== "") {
      void invites.create(address, role).then((created) => {
        if (created) setEmail("");
      });
    }
  };

  return (
    <section
      className="th-teams-section"
      aria-labelledby="th-teams-invites-title"
      aria-busy={invites.loading || invites.busy}
    >
      <h3 id="th-teams-invites-title">{t("teams.inviteTitle")}</h3>
      <form className="th-teams-form" onSubmit={createInvite}>
        <label className="th-field">
          <span className="th-field-label">{t("teams.email")}</span>
          <input
            className="th-input"
            type="email"
            autoComplete="email"
            required
            value={email}
            disabled={disabled || invites.busy}
            onChange={(event) => setEmail(event.currentTarget.value)}
          />
        </label>
        <label className="th-field">
          <span className="th-field-label">{t("teams.role")}</span>
          <select
            className="th-input"
            value={role}
            disabled={disabled || invites.busy}
            onChange={(event) => {
              const nextRole = event.currentTarget.value;
              if (nextRole === "member" || nextRole === "manager") setRole(nextRole);
            }}
          >
            <option value="member">{t("teams.member")}</option>
            <option value="manager">{t("teams.manager")}</option>
          </select>
        </label>
        <button
          className="th-btn th-btn--primary"
          type="submit"
          disabled={disabled || invites.busy || email.trim() === ""}
        >
          {invites.busy ? t("teams.loadingAction") : t("teams.sendInvite")}
        </button>
      </form>
      {invites.actionError !== null ? (
        <p className="th-alert th-alert--error" role="alert">{invites.actionError}</p>
      ) : null}
      <h4 className="th-teams-subheading">{t("teams.pendingInvites")}</h4>
      {invites.loadError !== null ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{invites.loadError}</span>
          <button
            className="th-btn th-btn--ghost"
            type="button"
            disabled={disabled || invites.busy}
            onClick={() => void invites.reload()}
          >
            {t("teams.retry")}
          </button>
        </div>
      ) : null}
      {invites.notice !== null ? <p className="th-teams-notice" role="status">{invites.notice}</p> : null}
      {invites.loading ? (
        <p className="th-teams-status" role="status">{t("teams.invitesLoading")}</p>
      ) : invites.loadError !== null ? null : invites.invites.length === 0 ? (
        <p className="th-teams-empty">{t("teams.noPendingInvites")}</p>
      ) : (
        <ul className="th-invites-list">
          {invites.invites.map((invite) => {
            const target = invite.email ?? t("teams.inviteLink");
            return (
              <li className="th-invites-row" key={invite.id}>
                <span className="th-invites-details">
                  <strong>{target}</strong>
                  <span>{teamRoleLabel(invite, t)}</span>
                  <span>{t("invites.expires", { date: dateFormatter.format(new Date(invite.expiresAt)) })}</span>
                </span>
                <span className="th-invites-actions">
                  <button
                    className="th-btn th-btn--ghost"
                    type="button"
                    aria-label={t("teams.revokeInviteFor", { email: target })}
                    disabled={disabled || invites.busy}
                    onClick={() => void invites.revoke(invite)}
                  >
                    {t("teams.revokeInvite")}
                  </button>
                </span>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
