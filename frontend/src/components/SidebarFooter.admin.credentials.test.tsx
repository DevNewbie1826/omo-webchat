import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { useAppConfig } from "../app-config";
import { I18nContext } from "../i18n";
import type { I18nValue } from "../i18n";
import { SidebarAccessProvider } from "./SidebarAccess";
import { SidebarFooter } from "./SidebarFooter";

const admin: AuthUser = {
  userId: "admin-1",
  displayName: "Ada Lovelace",
  admin: true,
  mode: "multi-user",
};

const team = {
  id: "team-1",
  name: "Platform",
  ownerId: admin.userId,
  members: { [admin.userId]: "manager" },
};

type ApiRequest = {
  readonly path: string;
  readonly method: string;
  readonly body: unknown;
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("Admin console shared credentials", () => {
  let root: Root;
  let container: HTMLDivElement;
  let configured: boolean;
  let requests: ApiRequest[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    configured = true;
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : null;
      requests.push({ path: url.pathname, method, body });

      if (method === "GET" && url.pathname === "/api/admin/users") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/workspaces") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/invites") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/teams") return jsonResponse([team]);
      const credentialPath = /^\/api\/admin\/shared-credentials\/([^/]+)$/.exec(url.pathname);
      if (credentialPath !== null && method === "GET") {
        const provider = credentialPath[1] ?? "";
        return jsonResponse(provider === "openai" && configured
          ? {
            provider,
            configured: true,
            baseUrl: "https://api.example.test/v1",
            audience: { all: false, teamIds: [team.id] },
            usage: { "member-1": 2 },
          }
          : { provider, configured: false, audience: { all: false, teamIds: [] } });
      }
      if (url.pathname === "/api/admin/shared-credentials/openai" && method === "PUT") {
        if (typeof body !== "object" || body === null || !("apiKey" in body) ||
          typeof body.apiKey !== "string" || body.apiKey === "") {
          throw new TypeError("Missing shared API key");
        }
        configured = true;
        return jsonResponse({
          provider: "openai",
          configured,
          baseUrl: "https://api.example.test/v1",
          audience: { all: false, teamIds: [team.id] },
          usage: {},
        });
      }
      if (url.pathname === "/api/admin/shared-credentials/openai" && method === "DELETE") {
        configured = false;
        return new Response(null, { status: 204 });
      }
      return new Response(null, { status: 204 });
    });
    vi.stubGlobal("fetch", fetchMock);
    window.localStorage.setItem("th-lang", "en");
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  function Harness(): ReactElement {
    const config: I18nValue = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <SidebarAccessProvider user={admin}>
          <SidebarFooter user={admin} onLogout={() => undefined} runningChats={0} />
        </SidebarAccessProvider>
      </I18nContext.Provider>
    );
  }

  async function mount(): Promise<void> {
    await act(async () => root.render(<Harness />));
    await settle();
  }

  async function settle(): Promise<void> {
    await act(async () => {
      const responses = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(responses);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  function button(name: string): HTMLButtonElement {
    const found = [...document.body.querySelectorAll<HTMLButtonElement>("button")]
      .find((item) => item.textContent?.trim() === name);
    if (found === undefined) throw new Error(`Missing button ${name}`);
    return found;
  }

  function keyInput(): HTMLInputElement {
    const found = document.body.querySelector<HTMLInputElement>('input[type="password"][aria-label="API key for OpenAI"]');
    if (found === null) throw new Error("Missing OpenAI API-key input");
    return found;
  }

  function setValue(element: HTMLInputElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native input value setter");
    setter.call(element, value);
    element.dispatchEvent(new Event("input", { bubbles: true }));
  }

  async function openSharedCredentials(): Promise<void> {
    await mount();
    const settings = container.querySelector<HTMLButtonElement>(".th-settings-menu > button");
    if (settings === null) throw new Error("Missing settings trigger");
    await act(async () => settings.click());
    await act(async () => button("Admin console").click());
    await settle();
    await act(async () => button("Shared credentials").click());
    await settle();
    await act(async () => button("OpenAI").click());
    await settle();
  }

  function confirmDestructiveAction(): HTMLButtonElement {
    const actions = [...document.querySelectorAll<HTMLElement>(".th-confirm-actions")].at(-1);
    const confirm = actions?.querySelector<HTMLButtonElement>("button:last-child");
    if (confirm === undefined || confirm === null) throw new Error("Missing destructive confirmation");
    return confirm;
  }

  it("defaults an unconfigured credential to all users", async () => {
    configured = false;
    await openSharedCredentials();

    const allUsers = document.querySelector<HTMLInputElement>('input[type="radio"][name="audience-openai"]');
    expect(allUsers?.checked).toBe(true);
  });

  it("saves and removes a shared key without rendering the secret", async () => {
    const secret = "never-render-this-key";
    await openSharedCredentials();

    expect(document.body.textContent).toContain("Configured");
    expect(document.body.textContent).not.toContain(secret);
    await act(async () => setValue(keyInput(), secret));
    await act(async () => button("Save OpenAI credential").click());
    await settle();

    expect(requests).toContainEqual(expect.objectContaining({
      path: "/api/admin/shared-credentials/openai",
      method: "PUT",
      body: expect.objectContaining({
        apiKey: secret,
        baseUrl: "https://api.example.test/v1",
        audience: { teams: [team.id] },
      }),
    }));
    expect(keyInput().value).toBe("");
    expect(document.body.textContent).not.toContain(secret);

    await act(async () => button("Remove OpenAI credential").click());
    const confirm = confirmDestructiveAction();
    await act(async () => confirm.click());
    await settle();
    expect(requests).toContainEqual(expect.objectContaining({
      path: "/api/admin/shared-credentials/openai",
      method: "DELETE",
    }));
  });
});
