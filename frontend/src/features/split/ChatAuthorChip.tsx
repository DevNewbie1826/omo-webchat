import { useT } from "../../i18n";
import { IconMail } from "../../components/icons";
import type { WorkspaceParticipant } from "../workspace/workspace";
import type { UiMessage } from "./chatEntries";

export interface ChatAuthorChipProps {
  readonly message: UiMessage;
  readonly participants?: readonly WorkspaceParticipant[];
}

export function ChatAuthorChip({ message, participants }: ChatAuthorChipProps) {
  const { t } = useT();
  if (message.role !== "user" || message.authorId === undefined) return null;
  const participant = participants?.find((item) => item.id === message.authorId);
  const name = participant?.name ?? message.authorName;
  if (name === undefined || name.trim() === "") return null;
  const formerMember = participants !== undefined && participant === undefined;
  const label = formerMember
    ? t("chat.formerAuthorLabel", { name })
    : t("chat.authorLabel", { name });

  return (
    <div
      className={`th-chat-author-chip${formerMember ? " th-chat-author-chip--former" : ""}`}
      role="note"
      aria-label={label}
    >
      <span className="th-chat-author-icon" aria-hidden="true"><IconMail size={12} /></span>
      <span className="th-chat-author-name">{name}</span>
      {formerMember ? (
        <span className="th-chat-author-status th-chat-author-status--former">{t("chat.formerMember")}</span>
      ) : null}
    </div>
  );
}
