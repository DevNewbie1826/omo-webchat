import { useEffect, useState } from "react";
import { ApiError, apiJson } from "../../lib/api";
import { useT } from "../../i18n";
import type { AuthUser } from "../auth/auth";
import { LoginPage } from "../auth/LoginPage";
import type { InviteClaimResult } from "./invites";
import "../../styles/invites-teams.css";

type InviteRouteState =
  | { readonly kind: "loading" }
  | { readonly kind: "accepted"; readonly result?: InviteClaimResult }
  | { readonly kind: "error"; readonly message: string };

export interface InviteRouteProps {
  readonly token: string;
  readonly authReady: boolean;
  readonly user: AuthUser | null;
  readonly onLogin: (user: AuthUser) => void;
}

function errorForStatus(status: number, t: (key: string) => string): string {
  switch (status) {
    case 403:
      return t("invites.error.forbidden");
    case 404:
      return t("invites.error.notFound");
    case 410:
      return t("invites.error.expired");
    default:
      return t("invites.error.generic");
  }
}

function resultFromRedirect(code: string, t: (key: string) => string): string | null {
  switch (code) {
    case "not_found":
      return t("invites.error.notFound");
    case "expired":
      return t("invites.error.expired");
    case "email_mismatch":
      return t("invites.error.forbidden");
    case "failed":
      return t("invites.error.generic");
    default:
      return null;
  }
}

export function InviteRoute({ token, authReady, user, onLogin }: InviteRouteProps) {
  const { t } = useT();
  const [state, setState] = useState<InviteRouteState>({ kind: "loading" });

  useEffect(() => {
    if (!authReady || user === null) return;
    const redirectError = new URLSearchParams(window.location.search).get("invite_error");
    if (redirectError !== null) {
      window.sessionStorage.removeItem(`th-pending-invite:${token}`);
      const message = resultFromRedirect(redirectError, t);
      setState(message === null
        ? { kind: "error", message: t("invites.error.generic") }
        : { kind: "error", message });
      return;
    }

    const marker = `th-pending-invite:${token}`;
    if (window.sessionStorage.getItem(marker) === "1") {
      window.sessionStorage.removeItem(marker);
      setState({ kind: "accepted" });
      return;
    }

    const controller = new AbortController();
    setState({ kind: "loading" });
    void apiJson<InviteClaimResult>("/api/invites/redeem", {
      method: "POST",
      body: { token },
      signal: controller.signal,
    }).then((result) => {
      if (!controller.signal.aborted) setState({ kind: "accepted", result });
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      const status = cause instanceof ApiError ? cause.status : 0;
      setState({ kind: "error", message: errorForStatus(status, t) });
    });
    return () => controller.abort();
  }, [authReady, t, token, user]);

  if (!authReady) {
    return (
      <main className="th-invite-route">
        <div className="th-invite-route-content" role="status">{t("invites.loading")}</div>
      </main>
    );
  }
  if (user === null) return <LoginPage onLogin={onLogin} inviteToken={token} />;

  const accepted = state.kind === "accepted";
  const result = state.kind === "accepted" ? state.result : undefined;
  const claimRole = result?.role;
  const role = claimRole === "member" || claimRole === "manager"
    ? t(`invites.role.${claimRole}`)
    : claimRole === "editor" || claimRole === "follower"
      ? t(`projects.role.${claimRole}`)
      : null;
  const detail = result?.teamId !== undefined
    ? t("invites.acceptedTeam")
    : result?.projectId !== undefined
      ? t("invites.acceptedProject")
      : t("invites.accepted");

  return (
    <main className="th-invite-route">
      <section className="th-invite-route-content" aria-labelledby="th-invite-title" aria-busy={state.kind === "loading"}>
        <h1 id="th-invite-title">{t("invites.routeTitle")}</h1>
        {state.kind === "loading" ? <p role="status">{t("invites.processing")}</p> : null}
        {accepted ? (
          <p role="status">{role === null ? detail : t("invites.acceptedRole", { detail, role })}</p>
        ) : null}
        {accepted ? (
          <a className="th-btn th-btn--primary" href="/">{t("invites.continueToWorkspaces")}</a>
        ) : null}
        {state.kind === "error" ? <p className="th-alert th-alert--error" role="alert">{state.message}</p> : null}
      </section>
    </main>
  );
}
