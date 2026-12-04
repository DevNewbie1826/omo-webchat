import { useCallback, useEffect, useState } from "react";
import type { Workspace, WorkspaceRole } from "./workspace";
import { ApiError, apiJson, apiVoid } from "../../lib/api";
import type { Translate } from "../../i18n";

export type ShareRole = Extract<WorkspaceRole, "editor" | "follower">;
export type TransferRole = ShareRole | "none";

export type ProjectMember = {
  readonly principal: string;
  readonly id: string;
  readonly name: string;
  readonly email?: string;
  readonly role: WorkspaceRole;
};

export type ProjectTeam = {
  readonly id: string;
  readonly name: string;
};

export type ProjectInvite = {
  readonly id: string;
  readonly role: ShareRole;
  readonly email?: string;
  readonly expiresAt: string;
  readonly link?: string;
};

export interface ProjectSharingState {
  readonly loading: boolean;
  readonly busy: boolean;
  readonly error: string | null;
  readonly notice: string | null;
  readonly members: readonly ProjectMember[];
  readonly teams: readonly ProjectTeam[];
  readonly invites: readonly ProjectInvite[];
  readonly followersCanReadFiles: boolean;
  readonly issuedLink: string | null;
  readonly addMember: (email: string, role: ShareRole) => Promise<void>;
  readonly changeMemberRole: (principal: string, role: ShareRole) => Promise<void>;
  readonly removeMember: (principal: string) => Promise<void>;
  readonly createInvite: (email: string, role: ShareRole, asLink: boolean) => Promise<void>;
  readonly revokeInvite: (id: string) => Promise<void>;
  readonly addTeam: (teamId: string, role: ShareRole) => Promise<void>;
  readonly changeTeamRole: (teamId: string, role: ShareRole) => Promise<void>;
  readonly removeTeam: (teamId: string) => Promise<void>;
  readonly setFollowersCanReadFiles: (allowed: boolean) => Promise<void>;
  readonly transferOwnership: (userId: string, keepAs: TransferRole) => Promise<void>;
}

interface MutationOptions {
  readonly reload?: boolean;
  readonly refreshCatalog?: boolean;
  readonly onSuccess?: () => Promise<void>;
}

function apiErrorCode(error: unknown): string | null {
  if (
    !(error instanceof ApiError)
    || typeof error.body !== "object"
    || error.body === null
    || !("code" in error.body)
    || typeof error.body.code !== "string"
  ) return null;
  return error.body.code;
}

function errorMessage(error: unknown, t: Translate): string {
  const code = apiErrorCode(error);
  if (code === "last_owner") return t("projects.share.error.lastOwner");
  if (code === "access_via_team") return t("projects.share.error.accessViaTeam");
  return t("projects.share.error.generic");
}

export function useProjectSharing(
  workspace: Workspace | null,
  t: Translate,
  onAccessChange?: () => void,
): ProjectSharingState {
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [members, setMembers] = useState<readonly ProjectMember[]>([]);
  const [teams, setTeams] = useState<readonly ProjectTeam[]>([]);
  const [invites, setInvites] = useState<readonly ProjectInvite[]>([]);
  const [followersCanReadFiles, setFollowersCanReadFiles] = useState(false);
  const [issuedLink, setIssuedLink] = useState<string | null>(null);
  const workspaceId = workspace?.id;

  const load = useCallback(async (signal?: AbortSignal): Promise<void> => {
    if (workspaceId === undefined) return;
    const options = signal === undefined ? {} : { signal };
    const [nextMembers, nextTeams, nextInvites] = await Promise.all([
      apiJson<readonly ProjectMember[]>(
        `/api/workspaces/${encodeURIComponent(workspaceId)}/members`,
        options,
      ),
      apiJson<readonly ProjectTeam[]>("/api/teams", options),
      apiJson<readonly ProjectInvite[]>(
        `/api/workspaces/${encodeURIComponent(workspaceId)}/invites`,
        options,
      ),
    ]);
    setMembers(nextMembers);
    setTeams(nextTeams);
    setInvites(nextInvites);
  }, [workspaceId]);

  const loadMembers = useCallback(async (): Promise<void> => {
    if (workspaceId === undefined) return;
    const nextMembers = await apiJson<readonly ProjectMember[]>(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/members`,
    );
    setMembers(nextMembers);
  }, [workspaceId]);

  useEffect(() => {
    setIssuedLink(null);
    setError(null);
    setNotice(null);
    if (workspace === null) {
      setMembers([]);
      setTeams([]);
      setInvites([]);
      setFollowersCanReadFiles(false);
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFollowersCanReadFiles(workspace.followersCanReadFiles === true);
    void load(controller.signal)
      .catch((cause: unknown) => {
        if (!(cause instanceof DOMException && cause.name === "AbortError")) {
          setError(errorMessage(cause, t));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [load, t, workspaceId, workspace?.followersCanReadFiles]);

  const mutate = useCallback(async (
    action: (workspaceId: string) => Promise<void>,
    successKey: string,
    options: MutationOptions = {},
  ): Promise<void> => {
    if (workspace === null) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await action(workspace.id);
      await options.onSuccess?.();
      if (options.refreshCatalog !== false) onAccessChange?.();
      if (successKey !== "") setNotice(t(successKey));
      if (options.reload !== false) await load();
    } catch (cause) {
      setError(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  }, [load, onAccessChange, t, workspace]);

  const addMember = useCallback((email: string, role: ShareRole) => mutate(async (workspaceId) => {
    await apiVoid(`/api/workspaces/${encodeURIComponent(workspaceId)}/members`, {
      method: "POST",
      body: { email, role },
    });
  }, "projects.share.memberAdded"), [mutate]);

  const changeMemberRole = useCallback((principal: string, role: ShareRole) => mutate(async (workspaceId) => {
    await apiVoid(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/members/${encodeURIComponent(principal)}`,
      { method: "PATCH", body: { role } },
    );
  }, "projects.share.memberUpdated"), [mutate]);

  const removeMember = useCallback((principal: string) => mutate(async (workspaceId) => {
    await apiVoid(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/members/${encodeURIComponent(principal)}`,
      { method: "DELETE" },
    );
  }, "projects.share.memberRemoved"), [mutate]);

  const createInvite = useCallback(async (email: string, role: ShareRole, asLink: boolean): Promise<void> => {
    if (workspace === null) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    setIssuedLink(null);
    try {
      const invite = await apiJson<ProjectInvite>(
        `/api/workspaces/${encodeURIComponent(workspace.id)}/invites`,
        {
          method: "POST",
          body: asLink ? { role, link: true } : { email, role, link: false },
        },
      );
      await load();
      if (asLink && invite.link !== undefined) {
        setIssuedLink(invite.link);
        setNotice(t("projects.share.linkCreated"));
      } else {
        setNotice(t("projects.share.inviteCreated"));
      }
      onAccessChange?.();
    } catch (cause) {
      setError(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  }, [load, onAccessChange, t, workspace]);

  const revokeInvite = useCallback((id: string) => mutate(async (workspaceId) => {
    await apiVoid(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/invites/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    );
  }, "projects.share.inviteRevoked"), [mutate]);

  const addTeam = useCallback((teamId: string, role: ShareRole) => mutate(async (workspaceId) => {
    await apiVoid(`/api/workspaces/${encodeURIComponent(workspaceId)}/teams`, {
      method: "POST",
      body: { teamId, role },
    });
  }, "projects.share.teamAdded"), [mutate]);

  const changeTeamRole = useCallback((teamId: string, role: ShareRole) => mutate(async (workspaceId) => {
    await apiVoid(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/teams/${encodeURIComponent(teamId)}`,
      { method: "PATCH", body: { role } },
    );
  }, "projects.share.teamUpdated"), [mutate]);

  const removeTeam = useCallback((teamId: string) => mutate(async (workspaceId) => {
    await apiVoid(
      `/api/workspaces/${encodeURIComponent(workspaceId)}/teams/${encodeURIComponent(teamId)}`,
      { method: "DELETE" },
    );
  }, "projects.share.teamRemoved"), [mutate]);

  const updateFollowersCanReadFiles = useCallback((allowed: boolean) => mutate(async (workspaceId) => {
    await apiVoid(`/api/workspaces/${encodeURIComponent(workspaceId)}/settings`, {
      method: "PATCH",
      body: { followersCanReadFiles: allowed },
    });
    setFollowersCanReadFiles(allowed);
  }, "projects.share.settingsUpdated"), [mutate]);

  const transferOwnership = useCallback((userId: string, keepAs: TransferRole) => mutate(async (workspaceId) => {
    await apiVoid(`/api/workspaces/${encodeURIComponent(workspaceId)}/owner`, {
      method: "POST",
      body: { userId, keepAs },
    });
  }, "projects.share.ownerTransferred", {
    reload: false,
    ...(keepAs !== "none" ? { onSuccess: loadMembers } : {}),
  }), [loadMembers, mutate]);

  return {
    loading,
    busy,
    error,
    notice,
    members,
    teams,
    invites,
    followersCanReadFiles,
    issuedLink,
    addMember,
    changeMemberRole,
    removeMember,
    createInvite,
    revokeInvite,
    addTeam,
    changeTeamRole,
    removeTeam,
    setFollowersCanReadFiles: updateFollowersCanReadFiles,
    transferOwnership,
  };
}
