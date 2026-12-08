import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { I18nContext } from "../../i18n";
import type { I18nValue } from "../../i18n";
import { translate } from "../../i18n";
import en from "../../i18n/locales/en.json";
import ko from "../../i18n/locales/ko.json";
import { LoginPage } from "./LoginPage";
import type { AuthMethods } from "./auth";

const authMethods = vi.hoisted(() => ({
  getAuthMethods: vi.fn(),
  login: vi.fn(),
}));

vi.mock("./auth", () => authMethods);

let changeLanguage: I18nValue["setLang"] = () => undefined;

const makeI18n = (lang: I18nValue["lang"] = "en"): I18nValue => ({
  lang,
  setLang: changeLanguage,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate(lang, key, vars),
});

describe("LoginPage SSO authentication", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    authMethods.getAuthMethods.mockReset();
    authMethods.login.mockReset();
    changeLanguage = () => undefined;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    window.history.replaceState({}, "", "/");
  });

  async function renderLogin(
    path: string,
    methods: AuthMethods,
    lang: I18nValue["lang"] = "en",
  ): Promise<void> {
    window.history.replaceState({}, "", path);
    authMethods.getAuthMethods.mockResolvedValue(methods);
    await act(async () => {
      root.render(
        <I18nContext.Provider value={makeI18n(lang)}>
          <LoginPage onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
  }

  it("shows SSO and password options only when each method is enabled", async () => {
    await renderLogin("/projects?view=open#list", { oidc: true, password: false });

    expect(container.querySelector("main")).not.toBeNull();
    expect(container.querySelector("h1")?.textContent).toMatch(/sign in/i);
    expect(container.querySelector(".th-login-sub")?.textContent).not.toMatch(/password/i);
    expect(container.querySelector(".th-login-sub")?.textContent).toMatch(/organization|account/i);
    const ssoLink = container.querySelector<HTMLAnchorElement>('a[href^="/api/auth/oidc/login"]');
    expect(ssoLink).not.toBeNull();
    expect(new URL(ssoLink?.href ?? "", window.location.origin).searchParams.get("return_to"))
      .toBe("/projects?view=open#list");
    expect(container.querySelector("#th-password")).toBeNull();
  });

  it.each([
    ["en", "Sign in"],
    ["ko", "로그인"],
  ] as const)("keeps the %s sign-in heading compact beside the separate brand", async (lang, heading) => {
    await renderLogin("/", { oidc: true, password: false }, lang);

    expect(container.querySelector(".th-login-title")?.textContent?.trim()).toBe(heading);
    expect(container.querySelector(".th-login-brand")?.textContent?.trim())
      .toBe(translate(lang, "sidebar.nav.brand"));
  });

  it.each([
    ["en", "Sign in with your work account."],
    ["ko", "회사 계정으로 로그인"],
  ] as const)("shows concise %s account guidance before the SSO action", async (lang, subtitle) => {
    await renderLogin("/", { oidc: true, password: false }, lang);

    expect(container.querySelector(".th-login-sub")?.textContent).toBe(subtitle);
    expect(container.querySelector(".th-login-sub")?.nextElementSibling?.textContent)
      .toBe(translate(lang, "login.sso"));
  });

  it("keeps password login available without exposing an SSO link", async () => {
    await renderLogin("/", { oidc: false, password: true });

    expect(container.querySelector(".th-login-sub")?.textContent).toMatch(/password/i);
    expect(container.querySelector("#th-password")).not.toBeNull();
    expect(container.querySelector('a[href^="/api/auth/oidc/login"]')).toBeNull();
    expect(document.activeElement).toBe(container.querySelector("#th-password"));
  });

  it("does not move initial focus past the primary SSO action", async () => {
    await renderLogin("/", { oidc: true, password: true });

    const ssoLink = container.querySelector('a[href^="/api/auth/oidc/login"]');
    const password = container.querySelector("#th-password");
    expect(ssoLink).not.toBeNull();
    expect(password).not.toBe(document.activeElement);
  });

  it("hides both methods when the server disables both", async () => {
    await renderLogin("/", { oidc: false, password: false });

    expect(container.querySelector("#th-password")).toBeNull();
    expect(container.querySelector('a[href^="/api/auth/oidc/login"]')).toBeNull();
    expect(container.querySelector('[role="alert"]')?.textContent)
      .toContain(translate("en", "login.methodsUnavailable"));
    expect(container.querySelector('[data-login-methods-retry]')).not.toBeNull();
  });

  it("keeps the methods area reserved and announces loading until methods arrive", async () => {
    let resolveMethods = (_methods: AuthMethods): void => {
      throw new Error("auth methods promise was not initialized");
    };
    const pending = new Promise<AuthMethods>((resolve) => {
      resolveMethods = resolve;
    });
    authMethods.getAuthMethods.mockReturnValue(pending);
    await act(async () => {
      root.render(
        <I18nContext.Provider value={makeI18n()}>
          <LoginPage onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });

    const methodsArea = container.querySelector(".th-login-methods");
    expect(methodsArea).not.toBeNull();
    expect(methodsArea?.getAttribute("aria-busy")).toBe("true");
    expect(methodsArea?.querySelector('[role="status"]')?.textContent)
      .toBe(translate("en", "login.methodsLoading"));

    await act(async () => {
      resolveMethods({ oidc: true, password: true });
      await pending;
    });

    expect(container.querySelector(".th-login-methods")).toBe(methodsArea);
    expect(methodsArea?.getAttribute("aria-busy")).toBe("false");
    expect(methodsArea?.querySelector('a[href^="/api/auth/oidc/login"]')).not.toBeNull();
  });

  it.each([
    "expired",
    "state_mismatch",
    "idp_error",
    "exchange_failed",
    "invalid_token",
    "not_invited",
    "disabled",
    "provisioning",
    "capacity",
    "idp_unavailable",
  ] as const)("shows the translated message for the %s SSO error", async (code) => {
    await renderLogin(`/login?error=${code}`, { oidc: true, password: false });

    expect(container.querySelector('[role="alert"]')?.textContent)
      .toBe(translate("en", `login.ssoError.${code}`));
  });

  it("keeps intended nonbreaking joins in every SSO error translation", () => {
    const expectedJoins: Readonly<Record<string, readonly string[]>> = {
      "login.ssoError.expired": ["다시\u00a0시도해\u00a0주세요."],
      "login.ssoError.state_mismatch": ["다시\u00a0시도해\u00a0주세요."],
      "login.ssoError.idp_error": ["SSO로\u00a0다시\u00a0로그인해\u00a0주세요."],
      "login.ssoError.exchange_failed": ["다시\u00a0시도해\u00a0주세요."],
      "login.ssoError.invalid_token": ["SSO로\u00a0다시\u00a0로그인해\u00a0주세요."],
      "login.ssoError.not_invited": ["초대를\u00a0요청하세요."],
      "login.ssoError.disabled": [],
      "login.ssoError.provisioning": ["다시\u00a0시도해\u00a0주세요."],
      "login.ssoError.capacity": ["다시\u00a0시도해\u00a0주세요."],
      "login.ssoError.idp_unavailable": [
        "사용할\u00a0수\u00a0없습니다.",
        "다시\u00a0시도해\u00a0주세요.",
      ],
      "login.ssoError.generic": ["다시\u00a0시도해\u00a0주세요."],
    };
    const koreanErrors = Object.entries(ko).filter(([key]) => key.startsWith("login.ssoError."));
    const englishErrors = Object.entries(en).filter(([key]) => key.startsWith("login.ssoError."));

    expect(koreanErrors.map(([key]) => key).sort()).toEqual(Object.keys(expectedJoins).sort());
    for (const [key, message] of koreanErrors) {
      const joins = expectedJoins[key] ?? [];
      for (const join of joins) expect(message).toContain(join);
      expect(message.match(/\u00a0/g) ?? []).toHaveLength(
        joins.reduce((count, join) => count + [...join].filter((char) => char === "\u00a0").length, 0),
      );
    }
    expect(englishErrors.every(([, message]) => !message.includes("\u00a0"))).toBe(true);
  });

  it.each([
    ["en", "Enter your password"],
    ["ko", "비밀번호를 입력하세요"],
  ] as const)("uses an instructional %s password placeholder", async (lang, placeholder) => {
    await renderLogin("/login", { oidc: false, password: true }, lang);

    expect(container.querySelector<HTMLInputElement>("#th-password")?.placeholder).toBe(placeholder);
  });

  it("uses a generic translated message for unknown error input", async () => {
    await renderLogin("/login?error=%3Cscript%3Ealert(1)%3C%2Fscript%3E", { oidc: true, password: false });

    expect(container.querySelector('[role="alert"]')?.textContent)
      .toBe(translate("en", "login.ssoError.generic"));
    expect(container.querySelector("script")).toBeNull();
    expect(container.textContent).not.toContain("<script>");
  });

  it("shows a translated unavailable state when methods cannot load", async () => {
    authMethods.getAuthMethods.mockRejectedValue(new Error("network unavailable"));
    await act(async () => {
      root.render(
        <I18nContext.Provider value={makeI18n()}>
          <LoginPage onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });

    expect(container.querySelector('[role="alert"] span')?.textContent)
      .toBe(translate("en", "login.methodsError"));
    expect(container.querySelector("#th-password")).toBeNull();
    expect(container.querySelector('[data-login-methods-retry]')?.textContent)
      .toBe(translate("en", "login.methodsRetry"));
  });

  it("retries loading methods after an unavailable response", async () => {
    authMethods.getAuthMethods
      .mockRejectedValueOnce(new Error("network unavailable"))
      .mockResolvedValueOnce({ oidc: true, password: false });
    await act(async () => {
      root.render(
        <I18nContext.Provider value={makeI18n()}>
          <LoginPage onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });

    await act(async () => {
      container.querySelector<HTMLButtonElement>("[data-login-methods-retry]")?.click();
    });

    expect(container.querySelector('[role="alert"]')).toBeNull();
    expect(container.querySelector('a[href^="/api/auth/oidc/login"]')).not.toBeNull();
  });

  it.each([
    ["en", "login.language.ko", "ko"],
    ["ko", "login.language.en", "en"],
  ] as const)("labels the language switch for %s locale", async (lang, key, target) => {
    const setLang = vi.fn();
    changeLanguage = setLang;
    await renderLogin("/login", { oidc: true, password: false }, lang);

    const languageButton = container.querySelector<HTMLButtonElement>(".th-login-lang");
    expect(languageButton?.textContent).toContain(translate(lang, key));
    act(() => languageButton?.click());
    expect(setLang).toHaveBeenCalledWith(target);
  });

  it("gives an uninvited user the next step", async () => {
    await renderLogin("/login?error=not_invited", { oidc: true, password: false });

    expect(container.querySelector('[role="alert"]')?.textContent).toMatch(/administrator|invitation/i);
  });
});
