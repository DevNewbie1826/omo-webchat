import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { useAppConfig } from "../app-config";
import { I18nContext } from "../i18n";
import type { ChatHandlers } from "../lib/chatWs";
import { SidebarAccessProvider, SidebarUserMenu } from "./SidebarAccess";

vi.mock("../lib/useMediaQuery", () => ({ useMediaQuery: () => false }));
vi.mock("../lib/chatWs", () => ({
  connectChat: (handlers: ChatHandlers) => {
    handlers.onHello?.("resources-test");
    return { send: () => true, close: () => undefined };
  },
}));

const user: AuthUser = {
  userId: "user-1",
  displayName: "Resource user",
  admin: false,
  mode: "multi-user",
};

const teams = [
  {
    id: "team-member",
    name: "Member team",
    ownerId: "owner-1",
    members: { "user-1": "member" },
  },
  {
    id: "team-manager",
    name: "Manager team",
    ownerId: "owner-2",
    members: { "user-1": "manager" },
  },
] as const;

function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

describe("SidebarAccess resource scopes", () => {
  let root: Root;
  let container: HTMLDivElement;
  let fetchMock: ReturnType<typeof vi.fn>;
  let requests: { path: string; method: string; body: unknown }[];

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      requests.push({ path: url.pathname, method, body: init?.body ?? null });
      if (url.pathname === "/api/invites") return jsonResponse([]);
      if (url.pathname === "/api/teams") return jsonResponse(teams);
      if (url.pathname.endsWith("/members")) return jsonResponse([]);
      if (url.pathname.startsWith("/api/resources/")) {
        const segments = url.pathname.split("/");
        const scopePath = decodeURIComponent(segments[3] ?? "");
        const kind = segments[4] ?? "skills";
        const scope = scopePath.startsWith("team:") ? "team" : scopePath;
        const scopeId = scopePath.startsWith("team:") ? scopePath.slice("team:".length) : undefined;
        if (method === "GET") {
          return jsonResponse([{
            name: `${scope}-${kind}-item`,
            scope,
            ...(scopeId === undefined ? {} : { scopeId }),
            kind,
            enabled: true,
          }]);
        }
        return jsonResponse({ engine: "next_start" });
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
    window.localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function Harness(): ReactElement {
    const config = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <SidebarAccessProvider user={user}>
          <SidebarUserMenu user={user} onLogout={() => undefined} />
        </SidebarAccessProvider>
      </I18nContext.Provider>
    );
  }

  async function settle(): Promise<void> {
    await act(async () => {
      for (let pass = 0; pass < 3; pass += 1) {
        const responses = fetchMock.mock.results.flatMap((result) =>
          result.type === "return" ? [result.value] : [],
        );
        await Promise.all(responses);
        await Promise.resolve();
      }
    });
  }

  async function openResources(): Promise<void> {
    await act(async () => root.render(<Harness />));
    await settle();
    const toggle = container.querySelector<HTMLButtonElement>(".th-user-menu-toggle");
    if (toggle === null) throw new Error("Missing user-menu trigger");
    await act(async () => toggle.click());
    const action = container.querySelector<HTMLButtonElement>(
      '[role="menuitem"][aria-controls="th-resources-dialog"]',
    );
    if (action === null) throw new Error("Missing resources dialog action");
    await act(async () => action.click());
    await settle();
  }

  function panel(scopeId: string): HTMLElement {
    const element = document.getElementById(scopeId);
    if (element === null) throw new Error(`Missing resource scope panel ${scopeId}`);
    return element;
  }

  async function selectScope(scopeId: string): Promise<void> {
    const tab = document.querySelector<HTMLButtonElement>(`[aria-controls="${scopeId}"]`);
    if (tab === null) throw new Error(`Missing resource scope tab ${scopeId}`);
    await act(async () => tab.click());
    await settle();
  }

  it("sends a personal npm plugin package through the user resource route", async () => {
    await openResources();
    const packageInput = document.querySelector<HTMLInputElement>(".th-resource-npm-form input[type=text]");
    if (packageInput === null) throw new Error("Missing personal npm package input");
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Input value setter is unavailable");
    act(() => {
      setter.call(packageInput, "npm:example-package");
      packageInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const submit = document.querySelector<HTMLButtonElement>(".th-resource-npm-form button[type=submit]");
    if (submit === null) throw new Error("Missing personal npm package submit");
    await act(async () => submit.click());
    await settle();

    const request = requests.find((item) =>
      item.path === "/api/resources/user/extensions" && item.method === "POST",
    );
    if (request === undefined || !(request.body instanceof FormData)) {
      throw new Error("Missing personal plugin package request body");
    }
    expect(request.body.get("source")).toBe("npm");
    expect(request.body.get("package")).toBe("npm:example-package");
  });

  it("gates resource actions by scope role and keeps npm personal-plugin-only", async () => {
    await openResources();

    expect(document.querySelector('[role="dialog"][id="th-resources-dialog"]')).not.toBeNull();
    expect(document.querySelectorAll('[role="tab"]')).toHaveLength(4);
    const mine = panel("th-resources-panel-user");
    expect(mine.querySelector(".th-resource-install-form")).not.toBeNull();
    expect(mine.querySelector(".th-resource-npm-form")).not.toBeNull();

    const memberId = "th-resources-panel-team-team-member";
    await selectScope(memberId);
    expect(panel(memberId).querySelectorAll(".th-resource-row")).toHaveLength(2);
    expect(panel(memberId).querySelector(".th-resource-install-form")).toBeNull();
    expect(panel(memberId).querySelector(".th-resource-npm-form")).toBeNull();
    expect(panel(memberId).querySelectorAll(".th-resource-row button")).toHaveLength(0);

    const managerId = "th-resources-panel-team-team-manager";
    await selectScope(managerId);
    expect(panel(managerId).querySelector(".th-resource-install-form")).not.toBeNull();
    expect(panel(managerId).querySelector(".th-resource-npm-form")).toBeNull();
    expect(panel(managerId).querySelectorAll(".th-resource-row button")).toHaveLength(4);

    const globalId = "th-resources-panel-global";
    await selectScope(globalId);
    expect(panel(globalId).querySelectorAll(".th-resource-row")).toHaveLength(2);
    expect(panel(globalId).querySelector(".th-resource-install-form")).toBeNull();
    expect(panel(globalId).querySelector(".th-resource-npm-form")).toBeNull();
    expect(panel(globalId).querySelectorAll(".th-resource-row button")).toHaveLength(0);

    expect(requests.some((request) => request.method === "GET" && request.path.includes("/team%3Ateam-member/"))).toBe(true);
    expect(requests.some((request) => request.method === "GET" && request.path === "/api/resources/global/skills")).toBe(true);
  });
});
