import { useState } from "react";
import { useT } from "../i18n";
import type { Workspace } from "../features/workspace/workspace";
import type { ProjectSharingState, ShareRole } from "../features/workspace/useProjectSharing";

interface ProjectSharePeopleProps {
  readonly workspace: Workspace;
  readonly sharing: ProjectSharingState;
}

type EmailAction = "add" | "invite" | "link";

export function ProjectSharePeople({ workspace, sharing }: ProjectSharePeopleProps) {
  const { t } = useT();
  const [email, setEmail] = useState("");
  const [emailAction, setEmailAction] = useState<EmailAction>("add");
  const [role, setRole] = useState<ShareRole>("editor");
  const [copyFeedback, setCopyFeedback] = useState<string | null>(null);
  const canManage = (workspace.role ?? "owner") === "owner";
  const actions = {
    add: () => sharing.addMember(email.trim(), role),
    invite: () => sharing.createInvite(email.trim(), role, false),
    link: () => sharing.createInvite("", role, true),
  } satisfies Readonly<Record<EmailAction, () => Promise<void>>>;
  const actionLabels: Readonly<Record<EmailAction, string>> = {
    add: t("projects.share.addMember"),
    invite: t("projects.share.createInvite"),
    link: t("projects.share.createLink"),
  };

  const copyLink = (): void => {
    const link = sharing.issuedLink;
    if (link === null || navigator.clipboard === undefined) {
      setCopyFeedback(t("projects.share.copyFailed"));
      return;
    }
    void navigator.clipboard.writeText(link)
      .then(() => setCopyFeedback(t("projects.share.copySuccess")))
      .catch((cause: unknown) => {
        if (cause instanceof DOMException || cause instanceof TypeError) {
          setCopyFeedback(t("projects.share.copyFailed"));
          return;
        }
        throw cause;
      });
  };

  return (
    <>
      <section className="th-project-share-section" aria-labelledby="th-project-share-members">
        <h3 id="th-project-share-members">{t("projects.share.members")}</h3>
        {sharing.members.length === 0 ? (
          <p className="th-project-share-empty">{t("projects.share.membersEmpty")}</p>
        ) : (
          <ul className="th-project-share-list">
            {sharing.members.map((member) => (
              <li className="th-project-share-row" key={member.principal}>
                <span className="th-project-share-identity">
                  <span>{member.name}</span>
                  {member.email ? <span className="th-project-share-secondary">{member.email}</span> : null}
                </span>
                {canManage && member.role !== "owner" ? (
                  <select
                    className="th-input th-project-share-select"
                    aria-label={t("projects.share.memberRole", { name: member.name })}
                    value={member.role}
                    disabled={sharing.busy}
                    onChange={(event) => {
                      const role = event.currentTarget.value;
                      if (role !== "editor" && role !== "follower") return;
                      if (member.principal.startsWith("team:")) {
                        void sharing.changeTeamRole(member.id, role);
                      } else {
                        void sharing.changeMemberRole(member.principal, role);
                      }
                    }}
                  >
                    <option value="editor">{t("projects.role.editor")}</option>
                    <option value="follower">{t("projects.role.follower")}</option>
                  </select>
                ) : (
                  <span className="th-project-share-role">{t(`projects.role.${member.role}`)}</span>
                )}
                {canManage ? (
                  <button
                    className="th-btn th-btn--ghost"
                    type="button"
                    disabled={sharing.busy}
                    aria-label={t("projects.share.removeMember", { name: member.name })}
                    onClick={() => {
                      if (member.principal.startsWith("team:")) {
                        void sharing.removeTeam(member.id);
                      } else {
                        void sharing.removeMember(member.principal);
                      }
                    }}
                  >
                    {t("projects.share.remove")}
                  </button>
                ) : null}
              </li>
            ))}
          </ul>
        )}

        {canManage ? (
          <form
            className="th-project-share-form"
            onSubmit={(event) => {
              event.preventDefault();
              void actions[emailAction]();
            }}
          >
            <label className="th-field">
              <span className="th-field-label">{t("projects.share.emailAction")}</span>
              <select
                className="th-input th-project-share-select"
                value={emailAction}
                onChange={(event) => {
                  const action = event.currentTarget.value;
                  if (action === "add" || action === "invite" || action === "link") setEmailAction(action);
                }}
              >
                <option value="add">{t("projects.share.addExistingUser")}</option>
                <option value="invite">{t("projects.share.emailInvite")}</option>
                <option value="link">{t("projects.share.oneTimeLink")}</option>
              </select>
            </label>
            {emailAction !== "link" ? (
              <label className="th-field">
                <span className="th-field-label">{t("projects.share.email")}</span>
              <input
                className="th-input th-project-share-email"
                type="email"
                autoComplete="email"
                required
                value={email}
                onChange={(event) => setEmail(event.currentTarget.value)}
              />
              </label>
            ) : null}
            <label className="th-field">
              <span className="th-field-label">{t("projects.share.role")}</span>
              <select
                className="th-input th-project-share-select"
                value={role}
                onChange={(event) => {
                  const nextRole = event.currentTarget.value;
                  if (nextRole === "editor" || nextRole === "follower") setRole(nextRole);
                }}
              >
                <option value="editor">{t("projects.role.editor")}</option>
                <option value="follower">{t("projects.role.follower")}</option>
              </select>
            </label>
            <button className="th-btn th-btn--primary" type="submit" disabled={sharing.busy}>
              {actionLabels[emailAction]}
            </button>
          </form>
        ) : null}

        {canManage && sharing.issuedLink !== null ? (
          <div className="th-project-share-link">
            <label className="th-field">
              <span className="th-field-label">{t("projects.share.linkShownOnce")}</span>
              <input className="th-input" readOnly value={sharing.issuedLink} />
            </label>
            <button className="th-btn th-btn--ghost" type="button" onClick={copyLink}>
              {t("projects.share.copyLink")}
            </button>
            {copyFeedback !== null ? (
              <span className="th-project-share-copy-feedback" role="status">{copyFeedback}</span>
            ) : null}
          </div>
        ) : null}
      </section>

      {canManage ? (
        <section className="th-project-share-section" aria-labelledby="th-project-share-invites">
          <h3 id="th-project-share-invites">{t("projects.share.invites")}</h3>
          {sharing.invites.length === 0 ? (
            <p className="th-project-share-empty">{t("projects.share.invitesEmpty")}</p>
          ) : (
            <ul className="th-project-share-list">
              {sharing.invites.map((invite) => (
                <li className="th-project-share-row" key={invite.id}>
                  <span className="th-project-share-identity">
                    <span>{invite.email ?? t("projects.share.oneTimeLink")}</span>
                    <span className="th-project-share-secondary">{t(`projects.role.${invite.role}`)}</span>
                  </span>
                  <button
                    className="th-btn th-btn--ghost"
                    type="button"
                    disabled={sharing.busy}
                    aria-label={t("projects.share.revokeInvite", {
                      email: invite.email ?? t("projects.share.oneTimeLink"),
                    })}
                    onClick={() => void sharing.revokeInvite(invite.id)}
                  >
                    {t("projects.share.revoke")}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>
      ) : null}
    </>
  );
}
