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

type Resource = {
  readonly name: string;
  readonly scope: "global";
  readonly kind: "skills" | "extensions";
  readonly enabled: boolean;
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

describe("Admin console global resources", () => {
  let root: Root;
  let container: HTMLDivElement;
  let resources: Record<"skills" | "extensions", readonly Resource[]>;
  let requests: ApiRequest[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    resources = {
      skills: [{ name: "reporting", scope: "global", kind: "skills", enabled: true }],
      extensions: [{ name: "quality-hook", scope: "global", kind: "extensions", enabled: true }],
    };
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : init?.body ?? null;
      requests.push({ path: url.pathname, method, body });

      if (method === "GET" && url.pathname === "/api/admin/users") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/workspaces") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/invites") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/teams") return jsonResponse([]);
      const resourceList = /^\/api\/resources\/global\/(skills|extensions)$/.exec(url.pathname);
      if (method === "GET" && resourceList !== null) {
        const kind = resourceList[1] as "skills" | "extensions";
        return jsonResponse(resources[kind]);
      }
      if (method === "POST" && resourceList !== null) {
        if (!(body instanceof FormData)) throw new TypeError("Expected multipart resource request");
        const kind = resourceList[1] as "skills" | "extensions";
        const name = String(body.get("name") ?? "");
        resources = { ...resources, [kind]: [...resources[kind], { name, scope: "global", kind, enabled: true }] };
        return jsonResponse({ engine: "recomposed" });
      }
      const resourceItem = /^\/api\/resources\/global\/(skills|extensions)\/([^/]+)$/.exec(url.pathname);
      if (resourceItem !== null && method === "PATCH") {
        const kind = resourceItem[1] as "skills" | "extensions";
        const name = decodeURIComponent(resourceItem[2] ?? "");
        if (typeof body !== "object" || body === null || !("enabled" in body) ||
          typeof body.enabled !== "boolean") {
          throw new TypeError("Missing enabled state");
        }
        resources = {
          ...resources,
          [kind]: resources[kind].map((item) => item.name === name
            ? { ...item, enabled: body.enabled as boolean }
            : item),
        };
        return jsonResponse({ engine: "recomposed" });
      }
      if (resourceItem !== null && method === "DELETE") {
        const kind = resourceItem[1] as "skills" | "extensions";
        const name = decodeURIComponent(resourceItem[2] ?? "");
        resources = { ...resources, [kind]: resources[kind].filter((item) => item.name !== name) };
        return jsonResponse({ engine: "recomposed" });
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

  function buttonByLabel(label: string): HTMLButtonElement {
    const found = [...document.body.querySelectorAll<HTMLButtonElement>("button")]
      .find((item) => item.getAttribute("aria-label") === label);
    if (found === undefined) throw new Error(`Missing button with label ${label}`);
    return found;
  }

  function input(label: string): HTMLInputElement {
    const found = [...document.body.querySelectorAll<HTMLInputElement>("input")]
      .find((item) => item.getAttribute("aria-label") === label);
    if (found === undefined) throw new Error(`Missing input ${label}`);
    return found;
  }

  function select(label: string): HTMLSelectElement {
    const found = [...document.body.querySelectorAll<HTMLSelectElement>("select")]
      .find((item) => item.getAttribute("aria-label") === label);
    if (found === undefined) throw new Error(`Missing select ${label}`);
    return found;
  }

  function setInput(element: HTMLInputElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native input value setter");
    setter.call(element, value);
    element.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function setSelect(element: HTMLSelectElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native select value setter");
    setter.call(element, value);
    element.dispatchEvent(new Event("change", { bubbles: true }));
  }

  async function openGlobalResources(): Promise<void> {
    await mount();
    const settings = container.querySelector<HTMLButtonElement>(".th-settings-menu > button");
    if (settings === null) throw new Error("Missing settings trigger");
    await act(async () => settings.click());
    await act(async () => button("Admin console").click());
    await settle();
    await act(async () => button("Global resources").click());
    await settle();
  }

  function confirmDestructiveAction(): HTMLButtonElement {
    const actions = [...document.querySelectorAll<HTMLElement>(".th-confirm-actions")].at(-1);
    const confirm = actions?.querySelector<HTMLButtonElement>("button:last-child");
    if (confirm === undefined || confirm === null) throw new Error("Missing destructive confirmation");
    return confirm;
  }

  it("lists, toggles, installs, and removes global skills and plugins", async () => {
    await openGlobalResources();

    expect(document.body.textContent).toContain("reporting");
    expect(document.body.textContent).toContain("quality-hook");
    await act(async () => buttonByLabel("Disable reporting").click());
    await settle();
    expect(requests).toContainEqual(expect.objectContaining({
      path: "/api/resources/global/skills/reporting",
      method: "PATCH",
      body: { enabled: false },
    }));

    await act(async () => {
      setSelect(select("Resource type"), "skills");
      setSelect(select("Install source"), "git");
      setInput(input("Resource name"), "portable-skill");
      setInput(input("Git URL"), "https://example.test/portable-skill.git");
    });
    await act(async () => button("Install resource").click());
    await settle();
    expect(requests.some((request) =>
      request.path === "/api/resources/global/skills" && request.method === "POST",
    )).toBe(true);
    expect(document.body.textContent).toContain("portable-skill");

    await act(async () => buttonByLabel("Remove quality-hook").click());
    await act(async () => confirmDestructiveAction().click());
    await settle();
    expect(requests).toContainEqual(expect.objectContaining({
      path: "/api/resources/global/extensions/quality-hook",
      method: "DELETE",
    }));
  });
});
