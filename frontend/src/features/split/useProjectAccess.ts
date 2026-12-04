import { useCallback, useEffect, useRef, useState } from "react";
import type { Translate } from "../../i18n";
import { useT } from "../../i18n";
import type { ChatClient, ChatConnector, ChatHandlers } from "../../lib/chatWs";
import type { ChatSessionRef, WorkspaceRole } from "../workspace/workspace";
import { PROJECT_PERMISSIONS } from "../workspace/projectPermissions";

export interface ProjectAccess {
  readonly role: WorkspaceRole;
  readonly removed: boolean;
  readonly canCreateChat: boolean;
  readonly canReadFiles: boolean;
  readonly canSendMessages: boolean;
  readonly connect: ChatConnector;
}

function localizedError(code: string | undefined, t: Translate): string | undefined {
  switch (code) {
    case "engine_capacity":
      return t("chat.engineCapacityHelp");
    case "engine_owner_required":
      return t("chat.engineOwnerRequiredHelp");
    case "forbidden":
      return t("chat.forbiddenHelp");
    default:
      return undefined;
  }
}

export function useProjectAccess(session: ChatSessionRef, connector: ChatConnector): ProjectAccess {
  const { t } = useT();
  const [role, setRole] = useState<WorkspaceRole>(session.role ?? "owner");
  const [removed, setRemoved] = useState(false);
  const roleRef = useRef(role);
  const removedRef = useRef(removed);
  const translateRef = useRef(t);
  roleRef.current = role;
  removedRef.current = removed;
  translateRef.current = t;

  useEffect(() => {
    const nextRole = session.role ?? "owner";
    roleRef.current = nextRole;
    setRole(nextRole);
  }, [session.role, session.wsId]);

  const connect = useCallback<ChatConnector>((handlers) => {
    let client: ChatClient | undefined;
    let closed = false;
    const close = (): void => {
      if (closed) return;
      closed = true;
      client?.close();
    };
    const accessHandlers: ChatHandlers = {
      ...handlers,
      onAccessChanged: (frame, connection) => {
        if (frame.wsId !== session.wsId || removedRef.current) return;
        roleRef.current = frame.role;
        setRole(frame.role);
        session.onRoleChange?.(frame.role);
        handlers.onAccessChanged?.(frame, connection);
      },
      onFrame: (frame, connection) => {
        if (frame.type === "error") {
          if (frame.code === "access_revoked") {
            removedRef.current = true;
            roleRef.current = "follower";
            session.onAccessRemoved?.();
            setRole("follower");
            setRemoved(true);
            close();
            return;
          }
          const message = localizedError(frame.code, translateRef.current);
          if (message !== undefined) {
            handlers.onFrame({ ...frame, message }, connection);
            return;
          }
        }
        handlers.onFrame(frame, connection);
      },
    };
    client = connector(accessHandlers);
    if (closed) client.close();
    return {
      send: (frame) => !removedRef.current && client.send(frame),
      close,
    };
  }, [connector, session.wsId]);

  const permission = PROJECT_PERMISSIONS[role];
  return {
    role,
    removed,
    canCreateChat: !removed && permission.createChat,
    canReadFiles: !removed && (permission.readFiles || session.followersCanReadFiles === true),
    canSendMessages: !removed && permission.sendMessages,
    connect,
  };
}
