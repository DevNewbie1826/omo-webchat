import { useCallback, useEffect, useState } from "react";
import { ApiError, apiJson, apiVoid } from "../../lib/api";
import type { Translate } from "../../i18n";
import type { Invite, InviteClaimResult } from "./invites";

export interface InviteInboxState {
  readonly invites: readonly Invite[];
  readonly loading: boolean;
  readonly busyId: string | null;
  readonly error: string | null;
  readonly notice: string | null;
  readonly reload: () => Promise<void>;
  readonly accept: (invite: Invite) => Promise<void>;
  readonly decline: (invite: Invite) => Promise<void>;
}

function inviteError(error: unknown, t: Translate): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return t("invites.error.forbidden");
    if (error.status === 404) return t("invites.error.notFound");
    if (error.status === 410) return t("invites.error.expired");
  }
  return t("invites.error.generic");
}

export function useInviteInbox(
  enabled: boolean,
  t: Translate,
  onAccepted?: (result: InviteClaimResult) => void,
): InviteInboxState {
  const [invites, setInvites] = useState<readonly Invite[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const reload = useCallback(async (): Promise<void> => {
    if (!enabled) return;
    setLoading(true);
    setError(null);
    try {
      setInvites(await apiJson<readonly Invite[]>("/api/invites"));
    } catch (cause) {
      setError(inviteError(cause, t));
    } finally {
      setLoading(false);
    }
  }, [enabled, t]);

  useEffect(() => {
    if (!enabled) {
      setInvites([]);
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setError(null);
    void apiJson<readonly Invite[]>("/api/invites", { signal: controller.signal })
      .then(setInvites)
      .catch((cause: unknown) => {
        if (!(cause instanceof DOMException && cause.name === "AbortError")) {
          setError(inviteError(cause, t));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [enabled, t]);

  const accept = useCallback(async (invite: Invite): Promise<void> => {
    setBusyId(invite.id);
    setError(null);
    setNotice(null);
    try {
      const result = await apiJson<InviteClaimResult>(
        `/api/invites/${encodeURIComponent(invite.id)}/accept`,
        { method: "POST" },
      );
      setInvites((current) => current.filter((item) => item.id !== invite.id));
      setNotice(t("invites.accepted"));
      onAccepted?.(result);
    } catch (cause) {
      setError(inviteError(cause, t));
    } finally {
      setBusyId(null);
    }
  }, [onAccepted, t]);

  const decline = useCallback(async (invite: Invite): Promise<void> => {
    setBusyId(invite.id);
    setError(null);
    setNotice(null);
    try {
      await apiVoid(`/api/invites/${encodeURIComponent(invite.id)}/decline`, { method: "POST" });
      setInvites((current) => current.filter((item) => item.id !== invite.id));
      setNotice(t("invites.declined"));
    } catch (cause) {
      setError(inviteError(cause, t));
    } finally {
      setBusyId(null);
    }
  }, [t]);

  return { invites, loading, busyId, error, notice, reload, accept, decline };
}
