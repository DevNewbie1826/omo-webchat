import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext, translate } from "../../i18n";
import type { I18nValue } from "../../i18n";
import type { AuthUser } from "../auth/auth";
import { InviteRoute } from "./InviteRoute";

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

const user: AuthUser = {
  userId: "user-1",
  displayName: "Ada Lovelace",
  admin: false,
  mode: "multi-user",
};

function response(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("InviteRoute", () => {
  let container: HTMLDivElement;
  let root: Root;
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    window.history.replaceState(null, "", "/invite/link-token");
    window.sessionStorage.clear();
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), window.location.origin).pathname;
      if (path === "/api/auth/methods") return response({ oidc: true, password: false });
      if (path === "/api/invites/redeem") return response({ projectId: "project-1", role: "editor" });
      return new Response(null, { status: 204 });
    });
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    window.sessionStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  async function flushRequests(): Promise<void> {
    await act(async () => {
      const requests = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(requests);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  it("offers SSO with the invite return route and token when signed out", async () => {
    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <InviteRoute token="link-token" authReady user={null} onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
    await flushRequests();

    const sso = container.querySelector<HTMLAnchorElement>(".th-login-sso");
    expect(sso).not.toBeNull();
    const url = new URL(sso?.href ?? "", window.location.origin);
    expect(url.pathname).toBe("/api/auth/oidc/login");
    expect(url.searchParams.get("return_to")).toBe("/invite/link-token");
    expect(url.searchParams.get("invite")).toBe("link-token");
  });

  it("redeems the link and reports the granted project role when signed in", async () => {
    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <InviteRoute token="link-token" authReady user={user} onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
    await flushRequests();

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/invites/redeem",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ token: "link-token" }),
      }),
    );
    expect(container.textContent).toContain("Project access added as Editor.");
    expect(container.querySelector<HTMLAnchorElement>('a[href="/"]')?.textContent)
      .toBe("Go to workspaces");
  });

  it("uses the OIDC callback claim marker without redeeming twice", async () => {
    const marker = "th-pending-invite:link-token";
    window.sessionStorage.setItem(marker, "1");
    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <InviteRoute token="link-token" authReady user={user} onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
    await flushRequests();

    expect(container.textContent).toContain("Invitation accepted.");
    expect(container.querySelector<HTMLAnchorElement>('a[href="/"]')?.textContent)
      .toBe("Go to workspaces");
    expect(window.sessionStorage.getItem(marker)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalledWith("/api/invites/redeem", expect.anything());
  });

  it("clears the pending marker when OIDC returns an invite error", async () => {
    const marker = "th-pending-invite:link-token";
    window.sessionStorage.setItem(marker, "1");
    window.history.replaceState(null, "", "/invite/link-token?invite_error=email_mismatch");
    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <InviteRoute token="link-token" authReady user={user} onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
    await flushRequests();

    expect(container.querySelector('[role="alert"]')?.textContent)
      .toBe("This invitation does not match your verified account or you cannot use it.");
    expect(window.sessionStorage.getItem(marker)).toBeNull();
    expect(fetchMock).not.toHaveBeenCalledWith("/api/invites/redeem", expect.anything());
  });

  it.each([
    [404, "This invitation was not found."],
    [410, "This invitation expired or has already been used."],
    [403, "This invitation does not match your verified account or you cannot use it."],
  ] as const)("shows the server's %i invite result", async (status, message) => {
    fetchMock.mockImplementationOnce(async () => response({ error: "invite result" }, status));
    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <InviteRoute token="link-token" authReady user={user} onLogin={() => undefined} />
        </I18nContext.Provider>,
      );
    });
    await flushRequests();

    expect(container.querySelector('[role="alert"]')?.textContent).toBe(message);
  });
});
