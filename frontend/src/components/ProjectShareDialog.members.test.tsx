import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  buttonNamed,
  controlNamed,
  createProjectShareHarness,
  latestRequest,
  makeApi,
  setControlValue,
  settleApi,
} from "./ProjectShareDialog.testHarness";
import type { ProjectShareHarness } from "./ProjectShareDialog.testHarness";

describe("ProjectShareDialog member and invite controls", () => {
  let harness: ProjectShareHarness | undefined;

  afterEach(async () => {
    await harness?.close();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("adds an existing user by email through the project member endpoint", async () => {
    const fetchMock = makeApi();
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    const email = document.querySelector<HTMLInputElement>(".th-project-share-email");
    if (email === null) throw new Error("Missing existing-user email field");
    expect(document.querySelectorAll('input[type="email"]')).toHaveLength(1);
    await act(async () => setControlValue(email, "bob@example.com"));
    await act(async () => buttonNamed("Add member").click());
    await settleApi(fetchMock);

    expect(latestRequest(fetchMock, (request) => request.method === "POST" && request.path.endsWith("/members"))).toEqual({
      path: "/api/workspaces/project-1/members",
      method: "POST",
      body: { email: "bob@example.com", role: "editor" },
    });
  });

  it("changes a direct member role and removes that member", async () => {
    const fetchMock = makeApi({
      members: [{
        principal: "user:bob-id",
        id: "bob-id",
        name: "Bob",
        email: "bob@example.com",
        role: "editor",
      }],
    });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    const role = document.querySelector<HTMLSelectElement>('[aria-label="Role for Bob"]');
    if (role === null) throw new Error("Missing Bob role selector");
    await act(async () => setControlValue(role, "follower"));
    await settleApi(fetchMock);
    expect(latestRequest(fetchMock, (request) => request.method === "PATCH")).toEqual({
      path: "/api/workspaces/project-1/members/user%3Abob-id",
      method: "PATCH",
      body: { role: "follower" },
    });

    await act(async () => buttonNamed("Remove Bob").click());
    await settleApi(fetchMock);
    expect(latestRequest(fetchMock, (request) => request.method === "DELETE")).toEqual({
      path: "/api/workspaces/project-1/members/user%3Abob-id",
      method: "DELETE",
      body: null,
    });
  });

  it("creates an email invite and revokes it from the pending list", async () => {
    const invite = {
      id: "invite-1",
      role: "follower" as const,
      email: "carol@example.com",
      expiresAt: "2026-12-10T00:00:00Z",
    };
    let invites: readonly typeof invite[] = [];
    const fetchMock = makeApi({
      write: (request) => {
        if (request.path.endsWith("/invites") && request.method === "POST") {
          invites = [invite];
          return new Response(JSON.stringify(invite), { status: 201 });
        }
        if (request.path.endsWith("/invites/invite-1") && request.method === "DELETE") {
          invites = [];
          return new Response(null, { status: 204 });
        }
        return undefined;
      },
      get invites() {
        return invites;
      },
    });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    await act(async () => setControlValue(controlNamed("Action"), "invite"));
    expect(document.querySelectorAll('input[type="email"]')).toHaveLength(1);
    const emailLabel = [...document.querySelectorAll<HTMLLabelElement>("label")]
      .find((label) => label.querySelector(".th-field-label")?.textContent === "Email address");
    const email = emailLabel?.querySelector<HTMLInputElement>("input");
    if (email === null || email === undefined) throw new Error("Missing invite email field");
    expect(document.querySelectorAll('input[type="email"]')).toHaveLength(1);
    await act(async () => setControlValue(email, "carol@example.com"));
    await act(async () => buttonNamed("Create invite").click());
    await settleApi(fetchMock);

    expect(latestRequest(fetchMock, (request) => request.method === "POST" && request.path.endsWith("/invites"))).toEqual({
      path: "/api/workspaces/project-1/invites",
      method: "POST",
      body: { email: "carol@example.com", role: "editor", link: false },
    });
    expect(document.body.textContent).toContain("carol@example.com");
    await act(async () => buttonNamed("Revoke invite for carol@example.com").click());
    await settleApi(fetchMock);
    expect(latestRequest(fetchMock, (request) => request.method === "DELETE")).toEqual({
      path: "/api/workspaces/project-1/invites/invite-1",
      method: "DELETE",
      body: null,
    });
  });

  it("shows the returned one-time link only after creation and copies that link", async () => {
    const link = "http://localhost:5173/invite/one-time-token";
    const copied: string[] = [];
    const writeText = vi.fn(async (text: string) => { copied.push(text); });
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText },
    });
    const fetchMock = makeApi({
      write: (request) => request.path.endsWith("/invites") && request.method === "POST"
        ? new Response(JSON.stringify({
          id: "link-invite",
          role: "editor",
          expiresAt: "2026-12-10T00:00:00Z",
          link,
        }), { status: 201 })
        : undefined,
    });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    const inviteTypeLabel = [...document.querySelectorAll<HTMLLabelElement>("label")]
      .find((label) => label.querySelector(".th-field-label")?.textContent === "Action");
    const select = inviteTypeLabel?.querySelector<HTMLSelectElement>("select");
    if (select === null || select === undefined) throw new Error("Missing invite type selector");
    await act(async () => setControlValue(select, "link"));
    expect(document.querySelectorAll('input[type="email"]')).toHaveLength(0);
    await act(async () => buttonNamed("Create link").click());
    await settleApi(fetchMock);

    expect(latestRequest(fetchMock, (request) => request.method === "POST" && request.path.endsWith("/invites"))?.body)
      .toEqual({ role: "editor", link: true });
    expect(document.querySelector<HTMLInputElement>(".th-project-share-link input")?.value).toBe(link);
    expect(document.querySelector(".th-project-share-list")).toBeNull();
    await act(async () => buttonNamed("Copy link").click());
    expect(writeText).toHaveBeenCalledExactlyOnceWith(link);
    expect(copied).toEqual([link]);
    expect(document.body.textContent).toContain("Invite link copied.");
  });
});
