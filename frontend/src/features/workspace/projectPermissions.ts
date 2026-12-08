import type { WorkspaceRole } from "./workspace";

export interface ProjectPermissions {
  readonly manageProject: boolean;
  readonly createChat: boolean;
  readonly renameChat: boolean;
  readonly sendMessages: boolean;
  readonly readFiles: boolean;
  readonly writeFiles: boolean;
}

export const PROJECT_PERMISSIONS = {
  owner: {
    manageProject: true,
    createChat: true,
    renameChat: true,
    sendMessages: true,
    readFiles: true,
    writeFiles: true,
  },
  editor: {
    manageProject: false,
    createChat: true,
    renameChat: true,
    sendMessages: true,
    readFiles: true,
    writeFiles: true,
  },
  follower: {
    manageProject: false,
    createChat: false,
    renameChat: false,
    sendMessages: false,
    readFiles: false,
    writeFiles: false,
  },
} as const satisfies Record<WorkspaceRole, ProjectPermissions>;

export function canDeleteChat(role: WorkspaceRole, viewerMayDelete: boolean): boolean {
  switch (role) {
    case "owner":
      return true;
    case "editor":
      return viewerMayDelete;
    case "follower":
      return false;
    default:
      return assertNever(role);
  }
}

function assertNever(value: never): never {
  throw new Error(`Unexpected project role: ${value}`);
}
