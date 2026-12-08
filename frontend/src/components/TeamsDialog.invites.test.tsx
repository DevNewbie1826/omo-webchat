import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext, translate } from "../i18n";
import type { I18nValue } from "../i18n";
import type { AuthUser } from "../features/auth/auth";
import type { Invite } from "../features/invites/invites";
import type { Team, TeamMember } from "../features/teams/teams";
import { useTeamsManagement } from "../features/teams/useTeamsManagement";
import { TeamsDialog } from "./TeamsDialog";

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  fontSize: 14,
  setFont: () => undefined,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

const owner: AuthUser = {
  userId: "owner-1",
  displayName: "Ada Lovelace",
  admin: false,
  mode: "multi-user",
};

const member: AuthUser = {
  userId: "user-bob",
  displayName: "Bob",
  admin: false,
  mode: "multi-user",
};

const team: Team = {
  id: "team-a",
  name: "Design",
  ownerId: owner.userId,
  members: { "user-bob": "member" },
};

const members: readonly TeamMember[] = [
  { id: owner.userId, displayName: owner.displayName, email: "ada@example.com", role: "manager" },
  { id: "user-bob", displayName: "Bob", email: "bob@example.com", role: "member" },
];

const pendingInvite: Invite = {
  id: "invite-1",
  targetKind: "team",
  targetId: team.id,
  role: "editor",
  email: "sam@example.com",
  invitedBy: owner.userId,
  createdAt: "2026-12-01T00:00:00Z",
  expiresAt: "2026-12-08T00:00:00Z",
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

describe("TeamsDialog team invitations", () => {
  let root: Root | undefined;
  let container: HTMLDivElement | undefined;
  let currentUser: AuthUser;
  let invitations: readonly Invite[];
  let requests: ApiRequest[];
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    currentUser = owner;
    invitations = [];
    requests = [];
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      const method = init?.method ?? "GET";
      const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : null;
      requests.push({ path: url.pathname, method, body });

      if (method === "GET" && url.pathname === "/api/teams") return jsonResponse([team]);
      if (method === "GET" && url.pathname.endsWith("/members")) return jsonResponse(members);
      if (method === "GET" && url.pathname.endsWith("/invites")) return jsonResponse(invitations);
      if (method === "POST" && url.pathname === `/api/teams/${team.id}/invites`) {
        if (typeof body !== "object" || body === null || !("email" in body) ||
          typeof body.email !== "string" || !("role" in body) ||
          (body.role !== "member" && body.role !== "manager")) {
          throw new TypeError("Invalid team invite request");
        }
        const created: Invite = {
          ...pendingInvite,
          id: "invite-created",
          email: body.email,
          role: body.role === "manager" ? "editor" : "follower",
        };
        invitations = [...invitations, created];
        return jsonResponse(created, 201);
      }
      if (method === "DELETE" && url.pathname.startsWith(`/api/teams/${team.id}/invites/`)) {
        const inviteId = url.pathname.split("/").at(-1);
        invitations = invitations.filter((invite) => invite.id !== inviteId);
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
    return <TeamsDialog open onClose={() => undefined} user={currentUser} teams={state} />;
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

  function control(name: string): HTMLInputElement | HTMLSelectElement {
    const label = [...document.querySelectorAll<HTMLLabelElement>("label")]
      .find((element) => element.querySelector(".th-field-label")?.textContent === name);
    const found = label?.querySelector<HTMLInputElement | HTMLSelectElement>("input, select");
    if (found === undefined || found === null) throw new Error(`Missing ${name} control`);
    return found;
  }

  function setValue(element: HTMLInputElement | HTMLSelectElement, value: string): void {
    const prototype = element instanceof HTMLSelectElement
      ? HTMLSelectElement.prototype
      : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native value setter");
    setter.call(element, value);
    element.dispatchEvent(new Event(element instanceof HTMLSelectElement ? "change" : "input", {
      bubbles: true,
    }));
  }

  it("lists and revokes a pending team invitation", async () => {
    invitations = [pendingInvite];
    await mount();

    expect(document.body.textContent).toContain("sam@example.com");
    expect(document.body.textContent).toContain("Manager");
    await act(async () => button("Revoke invitation").click());
    await settle();

    expect(requests).toContainEqual({
      path: `/api/teams/${team.id}/invites/${pendingInvite.id}`,
      method: "DELETE",
      body: null,
    });
    expect(document.body.textContent).toContain("No pending team invitations.");
    expect(document.body.textContent).toContain("Team invitation revoked.");
  });

  it("creates an invitation and adds it to the pending list", async () => {
    await mount();
    await act(async () => {
      setValue(control("Email address"), "sam@example.com");
      setValue(control("Role"), "manager");
    });
    await act(async () => button("Create invite").click());
    await settle();

    expect(requests).toContainEqual({
      path: `/api/teams/${team.id}/invites`,
      method: "POST",
      body: { email: "sam@example.com", role: "manager", link: false },
    });
    expect(document.body.textContent).toContain("sam@example.com");
    expect(document.body.textContent).toContain("Team invitation created.");
  });

  it("does not request manager-only invitations for a team member", async () => {
    currentUser = member;
    invitations = [pendingInvite];
    await mount();

    expect(requests.some((request) =>
      request.method === "GET" && request.path.endsWith("/invites"),
    )).toBe(false);
    expect(document.body.textContent).not.toContain("sam@example.com");
  });
});
