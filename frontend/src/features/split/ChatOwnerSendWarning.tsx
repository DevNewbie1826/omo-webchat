import { useId } from "react";
import { ModalDialog } from "../../components/ModalDialog";
import { useT } from "../../i18n";

export interface ChatOwnerSendWarningProps {
  readonly open: boolean;
  readonly ownerName: string;
  readonly onSend: () => void;
  readonly onCancel: () => void;
}

export function ChatOwnerSendWarning({
  open,
  ownerName,
  onSend,
  onCancel,
}: ChatOwnerSendWarningProps) {
  const { t } = useT();
  const titleId = useId();

  return (
    <ModalDialog
      open={open}
      onClose={onCancel}
      labelledBy={titleId}
      id="th-chat-owner-confirm"
      closeLabel={t("common.close")}
    >
      <div className="th-confirm">
        <h2 id={titleId} className="th-confirm-title">{t("chat.ownerConfirm.title")}</h2>
        <p className="th-confirm-message">{t("chat.ownerConfirm.message", { owner: ownerName })}</p>
        <div className="th-confirm-actions">
          <button type="button" className="th-btn th-btn--ghost" onClick={onCancel}>
            {t("common.cancel")}
          </button>
          <button type="button" className="th-btn th-btn--primary" onClick={onSend}>
            {t("chat.ownerConfirm.send")}
          </button>
        </div>
      </div>
    </ModalDialog>
  );
}
