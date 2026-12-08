import { useCallback, useMemo, useState } from "react";
import type { ReactNode } from "react";
import type { AuthUser } from "../auth/auth";
import type { ChatSessionRef } from "../workspace/workspace";
import type { CommandEntry } from "../../lib/chatWs";
import { assertNever } from "../../lib/assertNever";
import { hasChatOwnerConsent, rememberChatOwnerConsent } from "../../lib/chatOwnerConsent";
import type { ChatDraft } from "./chatSessionTypes";
import { ChatOwnerSendWarning } from "./ChatOwnerSendWarning";

interface ChatSendActions {
  readonly submit: (draft: ChatDraft) => boolean;
  readonly steer: (text: string, command: CommandEntry | null) => boolean;
}

interface ChatOwnerTarget {
  readonly userId: string;
  readonly chatId: string;
  readonly engineOwner: string;
  readonly ownerName: string;
}

type PendingOwnerSend =
  | (ChatOwnerTarget & { readonly kind: "submit"; readonly draft: ChatDraft })
  | (ChatOwnerTarget & { readonly kind: "steer"; readonly text: string; readonly command: CommandEntry | null });

export interface ChatOwnerSendGuardOptions {
  readonly user: AuthUser | null | undefined;
  readonly session: ChatSessionRef;
  readonly actions: ChatSendActions;
}

export interface ChatOwnerSendGuardState {
  readonly submit: (draft: ChatDraft) => boolean;
  readonly steer: (text: string, command: CommandEntry | null) => boolean;
  readonly resetVersion: number;
  readonly dialog: ReactNode;
}

function sendPending(pending: PendingOwnerSend, actions: ChatSendActions): boolean {
  switch (pending.kind) {
    case "submit":
      return actions.submit(pending.draft);
    case "steer":
      return actions.steer(pending.text, pending.command);
    default:
      return assertNever(pending);
  }
}

export function useChatOwnerSendGuard({
  user,
  session,
  actions,
}: ChatOwnerSendGuardOptions): ChatOwnerSendGuardState {
  const [pending, setPending] = useState<PendingOwnerSend | null>(null);
  const [resetVersion, setResetVersion] = useState(0);
  const target = useMemo<ChatOwnerTarget | null>(() => {
    const engineOwner = session.engineOwner;
    if (
      user?.mode !== "multi-user" || engineOwner === undefined || engineOwner === ""
      || engineOwner === user.userId
    ) return null;
    return {
      userId: user.userId,
      chatId: session.id,
      engineOwner,
      ownerName: session.engineOwnerName?.trim() || engineOwner,
    };
  }, [session.engineOwner, session.engineOwnerName, session.id, user]);

  const submit = useCallback((draft: ChatDraft): boolean => {
    if (target === null || hasChatOwnerConsent(target.userId, target.chatId, target.engineOwner)) {
      return actions.submit(draft);
    }
    setPending({ ...target, kind: "submit", draft });
    return false;
  }, [actions.submit, target]);

  const steer = useCallback((text: string, command: CommandEntry | null): boolean => {
    if (target === null || hasChatOwnerConsent(target.userId, target.chatId, target.engineOwner)) {
      return actions.steer(text, command);
    }
    setPending({ ...target, kind: "steer", text, command });
    return false;
  }, [actions.steer, target]);

  const cancel = useCallback((): void => setPending(null), []);

  const confirm = useCallback((): void => {
    if (pending === null) return;
    if (user?.mode !== "multi-user" || user.userId !== pending.userId) {
      setPending(null);
      return;
    }
    const currentOwner = session.engineOwner;
    if (currentOwner === undefined || currentOwner === "") {
      setPending(null);
      return;
    }
    if (currentOwner !== pending.engineOwner && currentOwner !== user.userId) {
      setPending({
        ...pending,
        engineOwner: currentOwner,
        ownerName: session.engineOwnerName?.trim() || currentOwner,
      });
      return;
    }
    if (!sendPending(pending, actions)) return;
    if (currentOwner !== user.userId) {
      rememberChatOwnerConsent(pending.userId, pending.chatId, pending.engineOwner);
    }
    setPending(null);
    setResetVersion((version) => version + 1);
  }, [actions, pending, session.engineOwner, session.engineOwnerName, user]);

  return {
    submit,
    steer,
    resetVersion,
    dialog: pending === null ? null : (
      <ChatOwnerSendWarning
        open
        ownerName={pending.ownerName}
        onSend={confirm}
        onCancel={cancel}
      />
    ),
  };
}
