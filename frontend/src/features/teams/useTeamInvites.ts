import { useCallback, useEffect, useState } from "react";
import { ApiError, apiJson, apiVoid } from "../../lib/api";
import type { Translate } from "../../i18n";
import type { Invite } from "../invites/invites";
import type { TeamRole } from "./teams";

export interface TeamInvitesState {
  readonly invites: readonly Invite[];
  readonly loading: boolean;
  readonly busy: boolean;
  readonly loadError: string | null;
  readonly actionError: string | null;
  readonly notice: string | null;
  readonly reload: () => Promise<void>;
  readonly create: (email: string, role: TeamRole) => Promise<boolean>;
  readonly revoke: (invite: Invite) => Promise<void>;
}

function teamInviteError(error: unknown, t: Translate): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return t("teams.error.forbidden");
    if (error.status === 404) return t("teams.error.inviteNotFound");
    if (error.status === 410) return t("teams.error.inviteExpired");
  }
  return t("teams.error.generic");
}

export function useTeamInvites(
  enabled: boolean,
  teamId: string,
  t: Translate,
): TeamInvitesState {
  const [invites, setInvites] = useState<readonly Invite[]>([]);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const path = `/api/teams/${encodeURIComponent(teamId)}/invites`;

  const reload = useCallback(async (): Promise<void> => {
    if (!enabled || teamId === "") return;
    setLoading(true);
    setLoadError(null);
    try {
      setInvites(await apiJson<readonly Invite[]>(path));
    } catch (cause) {
      setLoadError(teamInviteError(cause, t));
    } finally {
      setLoading(false);
    }
  }, [enabled, path, t, teamId]);

  useEffect(() => {
    if (!enabled || teamId === "") {
      setInvites([]);
      setLoading(false);
      setLoadError(null);
      setActionError(null);
      setNotice(null);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setLoadError(null);
    void apiJson<readonly Invite[]>(path, { signal: controller.signal })
      .then((nextInvites) => {
        setInvites(nextInvites);
        setLoadError(null);
      })
      .catch((cause: unknown) => {
        if (!(cause instanceof DOMException && cause.name === "AbortError")) {
          setLoadError(teamInviteError(cause, t));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [enabled, path, t, teamId]);

  const create = useCallback(async (email: string, role: TeamRole): Promise<boolean> => {
    if (!enabled || teamId === "") return false;
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      const invite = await apiJson<Invite>(path, {
        method: "POST",
        body: { email, role, link: false },
      });
      setInvites((current) => [invite, ...current.filter((item) => item.id !== invite.id)]);
      setNotice(t("teams.inviteCreated"));
      return true;
    } catch (cause) {
      setActionError(teamInviteError(cause, t));
      return false;
    } finally {
      setBusy(false);
    }
  }, [enabled, path, t, teamId]);

  const revoke = useCallback(async (invite: Invite): Promise<void> => {
    if (!enabled || teamId === "") return;
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await apiVoid(`${path}/${encodeURIComponent(invite.id)}`, { method: "DELETE" });
      setInvites((current) => current.filter((item) => item.id !== invite.id));
      setNotice(t("teams.inviteRevoked"));
    } catch (cause) {
      setActionError(teamInviteError(cause, t));
    } finally {
      setBusy(false);
    }
  }, [enabled, path, t, teamId]);

  return { invites, loading, busy, loadError, actionError, notice, reload, create, revoke };
}
