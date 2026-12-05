import { useId } from "react";
import type { InviteInboxState } from "../features/invites/useInviteInbox";
import { useT } from "../i18n";
import { ModalDialog } from "./ModalDialog";
import "../styles/invites-teams.css";

export interface InvitesDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly inbox: InviteInboxState;
}

export function InvitesDialog({ open, onClose, inbox }: InvitesDialogProps) {
  const { t, lang } = useT();
  const titleId = useId();
  const dateFormatter = new Intl.DateTimeFormat(lang, { dateStyle: "medium" });

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      labelledBy={titleId}
      id="th-invites-dialog"
      closeLabel={t("common.close")}
      variant="default"
    >
      <div className="th-invites">
        <header className="th-invites-header">
          <h2 id={titleId}>{t("invites.title")}</h2>
        </header>
        <div className="th-invites-body" aria-busy={inbox.loading}>
          {inbox.error !== null ? (
            <div className="th-alert th-alert--error" role="alert">
              <span>{inbox.error}</span>
              <button className="th-btn th-btn--ghost" type="button" onClick={() => void inbox.reload()}>
                {t("invites.retry")}
              </button>
            </div>
          ) : null}
          {inbox.notice !== null ? <p className="th-invites-notice" role="status">{inbox.notice}</p> : null}
          {inbox.loading ? <p className="th-invites-status" role="status">{t("invites.loading")}</p> : null}
          {!inbox.loading && inbox.error === null && inbox.invites.length === 0 ? (
            <p className="th-invites-empty">{t("invites.empty")}</p>
          ) : null}
          {inbox.invites.length > 0 ? (
            <ul className="th-invites-list">
              {inbox.invites.map((invite) => {
                const busy = inbox.busyId === invite.id;
                const target = invite.targetKind === "team"
                  ? t("invites.team")
                  : t("invites.project");
                return (
                  <li className="th-invites-row" key={invite.id}>
                    <div className="th-invites-details">
                      <strong>{target}</strong>
                      <span>{t(`invites.role.${invite.role}`)}</span>
                      <span>{t("invites.from", { name: invite.invitedBy })}</span>
                      <span>{t("invites.expires", { date: dateFormatter.format(new Date(invite.expiresAt)) })}</span>
                    </div>
                    <div className="th-invites-actions">
                      <button
                        className="th-btn th-btn--primary"
                        type="button"
                        disabled={inbox.busyId !== null}
                        onClick={() => void inbox.accept(invite)}
                      >
                        {busy ? t("invites.working") : t("invites.accept")}
                      </button>
                      <button
                        className="th-btn th-btn--ghost"
                        type="button"
                        disabled={inbox.busyId !== null}
                        onClick={() => void inbox.decline(invite)}
                      >
                        {t("invites.decline")}
                      </button>
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : null}
        </div>
      </div>
    </ModalDialog>
  );
}
