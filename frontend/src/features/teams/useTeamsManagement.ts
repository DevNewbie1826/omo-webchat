import { useCallback, useEffect, useState } from "react";
import { ApiError, apiJson, apiVoid } from "../../lib/api";
import type { Translate } from "../../i18n";
import type { Team, TeamMember, TeamRole } from "./teams";

export interface TeamsManagementState {
  readonly teams: readonly Team[];
  readonly selectedTeamId: string;
  readonly selectedTeam: Team | null;
  readonly members: readonly TeamMember[];
  readonly loading: boolean;
  readonly busy: boolean;
  readonly error: string | null;
  readonly notice: string | null;
  readonly reload: () => Promise<void>;
  readonly selectTeam: (id: string) => void;
  readonly createTeam: (name: string) => Promise<void>;
  readonly renameTeam: (teamId: string, name: string) => Promise<void>;
  readonly deleteTeam: (teamId: string) => Promise<void>;
  readonly setMemberRole: (teamId: string, userId: string, role: TeamRole) => Promise<void>;
  readonly removeMember: (teamId: string, userId: string) => Promise<void>;
  readonly leaveTeam: (teamId: string, transferTo?: string) => Promise<void>;
}

function teamError(error: unknown, t: Translate): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return t("teams.error.forbidden");
    if (error.status === 409) return t("teams.error.lastOwner");
  }
  return t("teams.error.generic");
}

export function useTeamsManagement(
  enabled: boolean,
  t: Translate,
): TeamsManagementState {
  const [teams, setTeams] = useState<readonly Team[]>([]);
  const [selectedTeamId, setSelectedTeamId] = useState("");
  const [members, setMembers] = useState<readonly TeamMember[]>([]);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [detailGeneration, setDetailGeneration] = useState(0);
  const selectedTeam = teams.find((team) => team.id === selectedTeamId) ?? null;

  const reload = useCallback(async (): Promise<void> => {
    if (!enabled) return;
    setLoading(true);
    setError(null);
    try {
      const nextTeams = await apiJson<readonly Team[]>("/api/teams");
      setTeams(nextTeams);
      setSelectedTeamId((current) => (
        nextTeams.some((team) => team.id === current)
          ? current
          : nextTeams[0]?.id ?? ""
      ));
    } catch (cause) {
      setError(teamError(cause, t));
    } finally {
      setLoading(false);
    }
  }, [enabled, t]);

  useEffect(() => {
    if (!enabled) {
      setTeams([]);
      setMembers([]);
      setSelectedTeamId("");
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    void apiJson<readonly Team[]>("/api/teams", { signal: controller.signal })
      .then((nextTeams) => {
        setTeams(nextTeams);
        setSelectedTeamId((current) => (
          nextTeams.some((team) => team.id === current)
            ? current
            : nextTeams[0]?.id ?? ""
        ));
      })
      .catch((cause: unknown) => {
        if (!(cause instanceof DOMException && cause.name === "AbortError")) {
          setError(teamError(cause, t));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [enabled, t]);

  useEffect(() => {
    if (!enabled || selectedTeamId === "") {
      setMembers([]);
      return;
    }
    const controller = new AbortController();
    setError(null);
    void apiJson<readonly TeamMember[]>(
      `/api/teams/${encodeURIComponent(selectedTeamId)}/members`,
      { signal: controller.signal },
    ).then(setMembers).catch((cause: unknown) => {
      if (!(cause instanceof DOMException && cause.name === "AbortError")) {
        setError(teamError(cause, t));
      }
    });
    return () => controller.abort();
  }, [detailGeneration, enabled, selectedTeamId, t]);

  const mutate = useCallback(async (
    action: () => Promise<void>,
    successKey: string,
    refreshDetails = true,
  ): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await action();
      await reload();
      if (refreshDetails) setDetailGeneration((generation) => generation + 1);
      setNotice(t(successKey));
    } catch (cause) {
      setError(teamError(cause, t));
    } finally {
      setBusy(false);
    }
  }, [reload, t]);

  const createTeam = useCallback(async (name: string): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const team = await apiJson<Team>("/api/teams", { method: "POST", body: { name } });
      setSelectedTeamId(team.id);
      await reload();
      setNotice(t("teams.created"));
    } catch (cause) {
      setError(teamError(cause, t));
    } finally {
      setBusy(false);
    }
  }, [reload, t]);

  const renameTeam = useCallback((teamId: string, name: string) => mutate(async () => {
    await apiJson(`/api/teams/${encodeURIComponent(teamId)}`, { method: "PATCH", body: { name } });
  }, "teams.updated", false), [mutate]);

  const deleteTeam = useCallback(async (teamId: string): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await apiVoid(`/api/teams/${encodeURIComponent(teamId)}`, { method: "DELETE" });
      const nextTeams = teams.filter((team) => team.id !== teamId);
      setTeams(nextTeams);
      if (selectedTeamId === teamId) setSelectedTeamId(nextTeams[0]?.id ?? "");
      setNotice(t("teams.deleted"));
    } catch (cause) {
      setError(teamError(cause, t));
    } finally {
      setBusy(false);
    }
  }, [selectedTeamId, teams, t]);

  const setMemberRole = useCallback((teamId: string, userId: string, role: TeamRole) => mutate(async () => {
    await apiJson(
      `/api/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(userId)}`,
      { method: "PATCH", body: { role } },
    );
  }, "teams.memberUpdated"), [mutate]);

  const removeMember = useCallback((teamId: string, userId: string) => mutate(async () => {
    await apiVoid(
      `/api/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(userId)}`,
      { method: "DELETE" },
    );
  }, "teams.updated"), [mutate]);

  const leaveTeam = useCallback(async (teamId: string, transferTo?: string): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await apiVoid(
        `/api/teams/${encodeURIComponent(teamId)}/members/me`,
        transferTo === undefined
          ? { method: "DELETE" }
          : { method: "DELETE", body: { transferTo } },
      );
      const nextTeams = teams.filter((team) => team.id !== teamId);
      setTeams(nextTeams);
      if (selectedTeamId === teamId) setSelectedTeamId(nextTeams[0]?.id ?? "");
      setNotice(t("teams.left"));
    } catch (cause) {
      setError(teamError(cause, t));
    } finally {
      setBusy(false);
    }
  }, [selectedTeamId, teams, t]);

  return {
    teams,
    selectedTeamId,
    selectedTeam,
    members,
    loading,
    busy,
    error,
    notice,
    reload,
    selectTeam: setSelectedTeamId,
    createTeam,
    renameTeam,
    deleteTeam,
    setMemberRole,
    removeMember,
    leaveTeam,
  };
}
