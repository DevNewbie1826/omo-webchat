import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { useAppConfig } from "../app-config";
import { I18nContext } from "../i18n";
import type { I18nValue } from "../i18n";
import { isRecord } from "../lib/chatWsParseFields";
import { SidebarAccessProvider } from "./SidebarAccess";
import { SidebarFooter } from "./SidebarFooter";

const admin: AuthUser = {
  userId: "admin-1",
  displayName: "Ada Lovelace",
  admin: true,
  mode: "multi-user",
};

const member: AuthUser = {
  userId: "member-1",
  displayName: "Grace Hopper",
  admin: false,
  mode: "multi-user",
};

type AdminUserRecord = {
  readonly id: string;
  readonly name: string;
  readonly email: string;
  readonly verified: boolean;
  readonly admin: boolean;
  readonly disabled: boolean;
  readonly lastLoginAt: string | null;
  readonly osAccount: string;
};

type RequestRecord = {
  readonly path: string;
  readonly method: string;
  readonly body: unknown;
};

const initialUsers: readonly AdminUserRecord[] = [
  {
    id: admin.userId,
    name: admin.displayName,
    email: "ada@example.com",
    verified: true,
    admin: true,
    disabled: false,
    lastLoginAt: "2026-12-01T12:00:00Z",
    osAccount: "omo-u-ada",
  },
  {
    id: member.userId,
    name: member.displayName,
    email: "grace@example.com",
    verified: true,
    admin: false,
    disabled: false,
    lastLoginAt: null,
    osAccount: "omo-u-grace",
  },
];

const workspace = {
  id: "project-1",
  name: "Engineering",
  path: "/projects/engineering",
  chats: [],
  role: "owner",
};

const workspaceTwo = {
  id: "project-2",
  name: "Analytics",
  path: "/projects/analytics",
  chats: [],
  role: "owner",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("SidebarFooter admin user lifecycle", () => {
  let root: Root;
  let container: HTMLDivElement;
  let users: readonly AdminUserRecord[];
  let deleteConflict: boolean;
  let requests: RequestRecord[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    users = initialUsers;
    deleteConflict = true;
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : null;
      requests.push({ path: url.pathname, method, body });

      if (method === "GET" && url.pathname === "/api/admin/users") return jsonResponse(users);
      if (method === "GET" && url.pathname === "/api/workspaces") return jsonResponse([workspace, workspaceTwo]);
      if (method === "GET" && url.pathname === "/api/invites") return jsonResponse([]);
      if (method === "GET" && url.pathname === "/api/teams") return jsonResponse([]);
      if (method === "PATCH" && url.pathname === "/api/admin/users/member-1") {
        if (!isRecord(body)) throw new TypeError("Invalid admin patch");
        const adminValue = body["admin"];
        const disabledValue = body["disabled"];
        users = users.map((user) => user.id === member.userId
          ? {
            ...user,
            ...(typeof adminValue === "boolean" ? { admin: adminValue } : {}),
            ...(typeof disabledValue === "boolean" ? { disabled: disabledValue } : {}),
          }
          : user);
        return jsonResponse(users.find((user) => user.id === member.userId));
      }
      if (method === "DELETE" && url.pathname === "/api/admin/users/member-1" && deleteConflict) {
        deleteConflict = false;
        return jsonResponse({
          error: "the user is the last owner of a project",
          code: "last_owner",
          projectIds: [workspace.id, workspaceTwo.id],
        }, 409);
      }
      if (method === "DELETE" && url.pathname === "/api/admin/users/member-1") {
        users = users.map((user) => user.id === member.userId ? { ...user, disabled: true } : user);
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

  async function render(): Promise<void> {
    await act(async () => root.render(<Harness />));
    await act(async () => { await Promise.resolve(); await Promise.resolve(); });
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

  function select(label: string): HTMLSelectElement {
    const found = [...document.body.querySelectorAll<HTMLSelectElement>("select")]
      .find((item) => item.getAttribute("aria-label") === label);
    if (found === undefined) throw new Error(`Missing select ${label}`);
    return found;
  }

  function setSelectValue(element: HTMLSelectElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native select value setter");
    setter.call(element, value);
    element.dispatchEvent(new Event("change", { bubbles: true }));
  }

  function confirmDestructiveAction(): HTMLButtonElement {
    const actions = [...document.querySelectorAll<HTMLElement>(".th-confirm-actions")].at(-1);
    const confirm = actions?.querySelector<HTMLButtonElement>("button:last-child");
    if (confirm === undefined || confirm === null) throw new Error("Missing destructive confirmation");
    return confirm;
  }

  it("lists account metadata and resolves a last-owner delete per project", async () => {
    await render();
    const settings = container.querySelector<HTMLButtonElement>(".th-settings-menu > button");
    if (settings === null) throw new Error("Missing settings trigger");
    await act(async () => settings.click());
    await act(async () => button("Admin console").click());
    await settle();

    expect(document.body.textContent).toContain("Grace Hopper");
    expect(document.body.textContent).toContain("omo-u-grace");
    const adminToggle = document.body.querySelector<HTMLInputElement>(
      'input[aria-label="Make Grace Hopper an administrator"]',
    );
    if (adminToggle === null) throw new Error("Missing Grace Hopper admin control");
    await act(async () => adminToggle.click());
    await settle();
    expect(requests).toContainEqual({
      path: "/api/admin/users/member-1",
      method: "PATCH",
      body: { admin: true },
    });
    await act(async () => buttonByLabel("Disable Grace Hopper").click());
    await settle();
    expect(requests).toContainEqual({
      path: "/api/admin/users/member-1",
      method: "PATCH",
      body: { disabled: true },
    });
    await act(async () => buttonByLabel("Enable Grace Hopper").click());
    await settle();
    expect(requests).toContainEqual({
      path: "/api/admin/users/member-1",
      method: "PATCH",
      body: { disabled: false },
    });
    await act(async () => buttonByLabel("Delete Grace Hopper").click());
    await act(async () => confirmDestructiveAction().click());
    await settle();

    expect(document.body.textContent).toContain("Engineering");
    expect(document.body.textContent).toContain("Analytics");
    setSelectValue(select("Project owner for Engineering"), admin.userId);
    setSelectValue(select("Project owner for Analytics"), "orphan");
    await act(async () => button("Confirm delete").click());
    await settle();

    expect(requests).toContainEqual({
      path: "/api/admin/users/member-1",
      method: "DELETE",
      body: { transferTo: { "project-1": admin.userId }, orphan: true },
    });
    expect(users.find((user) => user.id === member.userId)?.disabled).toBe(true);
  });
});
