import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext, translate } from "../i18n";
import type { I18nValue } from "../i18n";
import type { AuthUser } from "../features/auth/auth";
import type { Team, TeamMember } from "../features/teams/teams";
import { useTeamsManagement } from "../features/teams/useTeamsManagement";
import { TeamsDialog } from "./TeamsDialog";

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

const owner: AuthUser = {
  userId: "owner-1",
  displayName: "Ada Lovelace",
  admin: false,
  mode: "multi-user",
};

const initialTeam: Team = {
  id: "team-a",
  name: "Design",
  ownerId: "owner-1",
  members: { "user-bob": "member" },
};

const initialMembers: readonly TeamMember[] = [
  { id: "owner-1", displayName: "Ada Lovelace", email: "ada@example.com", role: "manager" },
  { id: "user-bob", displayName: "Bob", email: "bob@example.com", role: "member" },
];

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

describe("TeamsDialog team management", () => {
  let root: Root | undefined;
  let container: HTMLDivElement | undefined;
  let teams: readonly Team[];
  let members: readonly TeamMember[];
  let requests: ApiRequest[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    teams = [initialTeam];
    members = initialMembers;
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : null;
      requests.push({ path: url.pathname, method, body });

      if (method === "GET" && url.pathname === "/api/teams") return jsonResponse(teams);
      if (method === "GET" && url.pathname.endsWith("/members")) return jsonResponse(members);
      if (method === "POST" && url.pathname === "/api/teams") {
        if (typeof body !== "object" || body === null || !("name" in body) || typeof body.name !== "string") {
          throw new TypeError("Invalid create team request");
        }
        const created: Team = { id: "team-new", name: body.name, ownerId: owner.userId, members: {} };
        teams = [...teams, created];
        members = [{ id: owner.userId, displayName: owner.displayName, role: "manager" }];
        return jsonResponse(created, 201);
      }
      if (method === "PATCH" && url.pathname === "/api/teams/team-a") {
        if (typeof body !== "object" || body === null || !("name" in body) || typeof body.name !== "string") {
          throw new TypeError("Invalid rename team request");
        }
        const name = body.name;
        teams = teams.map((team) => team.id === "team-a" ? { ...team, name } : team);
        return jsonResponse({ id: "team-a", name });
      }
      if (method === "DELETE" && url.pathname === "/api/teams/team-a") {
        teams = [];
        return new Response(null, { status: 204 });
      }
      if (method === "PATCH" && url.pathname === "/api/teams/team-a/members/user-bob") {
        if (typeof body !== "object" || body === null || !("role" in body) ||
          (body.role !== "member" && body.role !== "manager")) {
          throw new TypeError("Invalid member role request");
        }
        const role = body.role;
        members = members.map((member) => member.id === "user-bob" ? { ...member, role } : member);
        teams = teams.map((team) => team.id === "team-a"
          ? { ...team, members: { ...team.members, "user-bob": role } }
          : team);
        return jsonResponse({ userId: "user-bob", role });
      }
      if (method === "POST" && url.pathname === "/api/teams/team-a/invites") {
        return jsonResponse({ id: "team-invite", targetKind: "team", targetId: "team-a" }, 201);
      }
      if (method === "DELETE" && url.pathname === "/api/teams/team-a/members/me") {
        teams = [];
        return new Response(null, { status: 204 });
      }
      return new Response(null, { status: 204 });
    });
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    if (root !== undefined) act(() => root?.unmount());
    container?.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function Harness(): ReactElement {
    const state = useTeamsManagement(true, i18n.t);
    return <TeamsDialog open onClose={() => undefined} user={owner} teams={state} />;
  }

  async function mount(): Promise<void> {
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    await act(async () => {
      root?.render(
        <I18nContext.Provider value={i18n}>
          <Harness />
        </I18nContext.Provider>,
      );
    });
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
    const found = [...document.querySelectorAll<HTMLButtonElement>("button")]
      .find((element) => element.textContent?.trim() === name);
    if (found === undefined) throw new Error(`Missing button ${name}`);
    return found;
  }

  function control(name: string, occurrence = 0): HTMLInputElement | HTMLSelectElement {
    const labels = [...document.querySelectorAll<HTMLLabelElement>("label")]
      .filter((element) => element.querySelector(".th-field-label")?.textContent === name);
    const label = labels[occurrence];
    const found = label?.querySelector<HTMLInputElement | HTMLSelectElement>("input, select");
    if (found === undefined || found === null) throw new Error(`Missing ${name} control`);
    return found;
  }

  function setValue(controlElement: HTMLInputElement | HTMLSelectElement, value: string): void {
    const prototype = controlElement instanceof HTMLSelectElement
      ? HTMLSelectElement.prototype
      : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native value setter");
    setter.call(controlElement, value);
    controlElement.dispatchEvent(new Event(controlElement instanceof HTMLSelectElement ? "change" : "input", {
      bubbles: true,
    }));
  }

  it("creates a team and selects the returned team", async () => {
    teams = [];
    members = [];
    await mount();
    await act(async () => setValue(control("Team name"), "Research"));
    await act(async () => button("Create team").click());
    await settle();

    expect(requests.find((request) => request.method === "POST" && request.path === "/api/teams"))
      .toEqual({ path: "/api/teams", method: "POST", body: { name: "Research" } });
    expect(document.body.textContent).toContain("Research");
    expect(document.body.textContent).toContain("Team created.");
  });

  it("renames and deletes an owner team", async () => {
    await mount();
    await act(async () => setValue(control("Team name", 1), "Research"));
    await act(async () => button("Rename").click());
    await settle();

    expect(requests.find((request) => request.method === "PATCH" && request.path === "/api/teams/team-a"))
      .toEqual({ path: "/api/teams/team-a", method: "PATCH", body: { name: "Research" } });

    await act(async () => button("Delete team").click());
    const confirm = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')]
      .find((dialog) => dialog.getAttribute("aria-modal") === "true");
    const confirmButton = confirm?.querySelector<HTMLButtonElement>(".th-confirm-actions button:last-child");
    if (confirmButton === null || confirmButton === undefined) throw new Error("Missing delete confirmation");
    await act(async () => confirmButton.click());
    await settle();

    expect(requests).toContainEqual({ path: "/api/teams/team-a", method: "DELETE", body: null });
    expect(document.body.textContent).toContain("Team deleted.");
  });

  it("changes a member between the member and manager roles", async () => {
    await mount();
    const role = document.querySelector<HTMLSelectElement>('[aria-label="Role for Bob"]');
    if (role === null) throw new Error("Missing Bob role control");
    await act(async () => setValue(role, "manager"));
    await settle();

    expect(requests).toContainEqual({
      path: "/api/teams/team-a/members/user-bob",
      method: "PATCH",
      body: { role: "manager" },
    });
    expect(role.value).toBe("manager");
  });

  it("leaves an owner team after transferring ownership to a member", async () => {
    await mount();
    await act(async () => setValue(control("Transfer ownership to"), "user-bob"));
    await act(async () => button("Leave team").click());
    const confirm = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')]
      .find((dialog) => dialog.getAttribute("aria-modal") === "true");
    const confirmButton = confirm?.querySelector<HTMLButtonElement>(".th-confirm-actions button:last-child");
    if (confirmButton === null || confirmButton === undefined) throw new Error("Missing leave confirmation");
    await act(async () => confirmButton.click());
    await settle();

    expect(requests).toContainEqual({
      path: "/api/teams/team-a/members/me",
      method: "DELETE",
      body: { transferTo: "user-bob" },
    });
    expect(document.body.textContent).toContain("You left the team.");
  });
});
