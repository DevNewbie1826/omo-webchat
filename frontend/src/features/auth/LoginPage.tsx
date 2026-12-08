import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { useT } from "../../i18n";
import { getAuthMethods, login } from "./auth";
import type { AuthMethods, AuthUser } from "./auth";
import { IconAlert, IconGlobe } from "../../components/icons";

export interface LoginPageProps {
  readonly onLogin: (user: AuthUser) => void;
  readonly inviteToken?: string;
}

const ssoErrorKeys: Readonly<Record<string, string>> = {
  expired: "login.ssoError.expired",
  state_mismatch: "login.ssoError.state_mismatch",
  idp_error: "login.ssoError.idp_error",
  exchange_failed: "login.ssoError.exchange_failed",
  invalid_token: "login.ssoError.invalid_token",
  not_invited: "login.ssoError.not_invited",
  disabled: "login.ssoError.disabled",
  provisioning: "login.ssoError.provisioning",
  capacity: "login.ssoError.capacity",
  idp_unavailable: "login.ssoError.idp_unavailable",
};

export function LoginPage({ onLogin, inviteToken }: LoginPageProps) {
  const { t, lang, setLang } = useT();
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [methods, setMethods] = useState<AuthMethods | null>(null);
  const [methodsFailed, setMethodsFailed] = useState(false);
  const [methodsRequest, setMethodsRequest] = useState(0);

  useEffect(() => {
    let active = true;
    setMethodsFailed(false);
    void getAuthMethods().then((available) => {
      if (active) setMethods(available);
    }).catch(() => {
      if (active) setMethodsFailed(true);
    });
    return () => {
      active = false;
    };
  }, [methodsRequest]);

  const retryMethods = (): void => {
    setMethods(null);
    setMethodsFailed(false);
    setMethodsRequest((request) => request + 1);
  };

  const submit = async (ev: FormEvent<HTMLFormElement>): Promise<void> => {
    ev.preventDefault();
    if (busy || password.length === 0) return;
    setBusy(true);
    setFailed(false);
    try {
      const user = await login(password);
      if (user === null) {
        setFailed(true);
        return;
      }
      onLogin(user);
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  };

  const errorCode = new URLSearchParams(window.location.search).get("error") ?? "";
  const errorKey = ssoErrorKeys[errorCode] ?? "login.ssoError.generic";
  const methodsLoading = methods === null && !methodsFailed;
  const returnTo = `${window.location.pathname}${window.location.search}${window.location.hash}`;
  const ssoParams = new URLSearchParams({ return_to: returnTo });
  if (inviteToken !== undefined) ssoParams.set("invite", inviteToken);
  const ssoHref = `/api/auth/oidc/login?${ssoParams}`;

  return (
    <main className="th-login">
      <div className="th-login-card">
        <div className="th-login-brand">
          {t("sidebar.nav.brand")}
        </div>
        <h1 className="th-login-title">
          <img className="th-login-title-icon" src="./icon-192.png" alt="" />
          {t("login.title")}
        </h1>
        <p className="th-login-sub">
          {inviteToken !== undefined
            ? t("login.invitePrompt")
            : methods?.oidc
            ? t("login.subtitle")
            : methods?.password
              ? t("login.passwordOnlySubtitle")
              : t("login.subtitle")}
        </p>

        {errorCode !== "" && (
          <div className="th-alert th-alert--error" role="alert">
            <IconAlert size={15} />
            <span>{t(errorKey)}</span>
          </div>
        )}

        {failed && (
          <div className="th-alert th-alert--error" role="alert">
            <IconAlert size={15} />
            <span>{t("login.error")}</span>
          </div>
        )}

        <div className="th-login-methods" aria-busy={methodsLoading}>
          {methodsLoading && (
            <p className="th-login-methods-status" role="status">
              {t("login.methodsLoading")}
            </p>
          )}

          {methodsFailed && (
            <div className="th-alert th-alert--error" role="alert">
              <IconAlert size={15} />
              <span>{t("login.methodsError")}</span>
              <button
                className="th-btn th-btn--ghost th-login-methods-retry"
                data-login-methods-retry
                type="button"
                onClick={retryMethods}
              >
                {t("login.methodsRetry")}
              </button>
            </div>
          )}

          {methods && !methods.oidc && !methods.password && (
            <div className="th-alert th-alert--error" role="alert">
              <IconAlert size={15} />
              <span>{t("login.methodsUnavailable")}</span>
              <button
                className="th-btn th-btn--ghost th-login-methods-retry"
                data-login-methods-retry
                type="button"
                onClick={retryMethods}
              >
                {t("login.methodsRetry")}
              </button>
            </div>
          )}

          {methods?.oidc && (
            <a
              className="th-btn th-btn--primary th-login-sso"
              href={ssoHref}
              onClick={() => {
                if (inviteToken !== undefined) {
                  window.sessionStorage.setItem(`th-pending-invite:${inviteToken}`, "1");
                }
              }}
            >
              {t("login.sso")}
            </a>
          )}

          {methods?.oidc && methods.password && (
            <p className="th-login-alternative">{t("login.passwordAlternative")}</p>
          )}

          {methods?.password && (
            <form className="th-field" onSubmit={submit}>
              <label className="th-field-label" htmlFor="th-password">
                {t("login.password")}
              </label>
              <input
                id="th-password"
                className="th-input"
                type="password"
                autoFocus={!methods.oidc}
                autoComplete="current-password"
                placeholder={t("login.passwordPlaceholder")}
                value={password}
                onChange={(ev) => setPassword(ev.target.value)}
              />
              <button className="th-btn th-btn--primary" type="submit" disabled={busy || password.length === 0}>
                {busy ? t("login.submitting") : t("login.submit")}
              </button>
            </form>
          )}
        </div>

        <div className="th-login-foot">
          <span>{t("login.footnote")}</span>
          <button
            type="button"
            className="th-login-lang"
            onClick={() => setLang(lang === "ko" ? "en" : "ko")}
          >
            <IconGlobe size={12} />
            {t(lang === "ko" ? "login.language.en" : "login.language.ko")}
          </button>
        </div>
      </div>
    </main>
  );
}
