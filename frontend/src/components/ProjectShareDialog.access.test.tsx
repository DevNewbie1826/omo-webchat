import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  buttonNamed,
  controlByAriaLabel,
  controlNamed,
  createProjectShareHarness,
  jsonResponse,
  latestRequest,
  makeApi,
  setControlValue,
  settleApi,
} from "./ProjectShareDialog.testHarness";
import type { MemberFixture, ProjectShareHarness } from "./ProjectShareDialog.testHarness";

describe("ProjectShareDialog project access controls", () => {
  let harness: ProjectShareHarness | undefined;

  afterEach(async () => {
    await harness?.close();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("shares with an owner's team and updates and removes its grant", async () => {
    const fetchMock = makeApi({ teams: [{ id: "team-a", name: "Design" }] });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    await act(async () => setControlValue(controlNamed("Choose a team"), "team-a"));
    await act(async () => buttonNamed("Share with team").click());
    await settleApi(fetchMock);
    expect(latestRequest(fetchMock, (request) => request.method === "POST" && request.path.endsWith("/teams"))).toEqual({
      path: "/api/workspaces/project-1/teams",
      method: "POST",
      body: { teamId: "team-a", role: "editor" },
    });

    const teamFetch = makeApi({
      members: [{
        principal: "team:team-a",
        id: "team-a",
        name: "Design",
        role: "editor",
      }],
    });
    await harness?.close();
    harness = undefined;
    harness = createProjectShareHarness(teamFetch);
    await harness.mount();
    await act(async () => setControlValue(controlByAriaLabel("Role for Design"), "follower"));
    await settleApi(teamFetch);
    expect(latestRequest(teamFetch, (request) => request.method === "PATCH")).toEqual({
      path: "/api/workspaces/project-1/teams/team-a",
      method: "PATCH",
      body: { role: "follower" },
    });

    await act(async () => buttonNamed("Remove Design").click());
    await settleApi(teamFetch);
    expect(latestRequest(teamFetch, (request) => request.method === "DELETE")).toEqual({
      path: "/api/workspaces/project-1/teams/team-a",
      method: "DELETE",
      body: null,
    });
  });

  it("updates whether project followers can read files", async () => {
    const fetchMock = makeApi();
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    const toggle = document.querySelector<HTMLInputElement>('input[role="switch"]');
    if (toggle === null) throw new Error("Missing follower file access switch");
    await act(async () => toggle.click());
    await settleApi(fetchMock);

    expect(latestRequest(fetchMock, (request) => request.method === "PATCH")).toEqual({
      path: "/api/workspaces/project-1/settings",
      method: "PATCH",
      body: { followersCanReadFiles: true },
    });
    expect(toggle.checked).toBe(true);
  });

  it("transfers ownership with the selected keepAs role", async () => {
    let members: readonly MemberFixture[] = [
      {
        principal: "user:alice-id",
        id: "alice-id",
        name: "Alice",
        email: "alice@example.com",
        role: "owner",
      },
      {
        principal: "user:bob-id",
        id: "bob-id",
        name: "Bob",
        email: "bob@example.com",
        role: "editor",
      },
    ];
    const fetchMock = makeApi({
      get members() {
        return members;
      },
      write: (request) => {
        if (request.path.endsWith("/owner") && request.method === "POST") {
          members = members.map((member) => member.id === "bob-id"
            ? { ...member, role: "owner" }
            : member.id === "alice-id"
              ? { ...member, role: "follower" }
              : member);
          return jsonResponse({ owner: "user:bob-id" });
        }
        return undefined;
      },
    });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    await act(async () => {
      setControlValue(controlNamed("New owner"), "bob-id");
      setControlValue(controlNamed("Your access after transfer"), "follower");
    });
    await act(async () => buttonNamed("Transfer ownership").click());
    await settleApi(fetchMock);

    expect(latestRequest(fetchMock, (request) => request.method === "POST" && request.path.endsWith("/owner"))).toEqual({
      path: "/api/workspaces/project-1/owner",
      method: "POST",
      body: { userId: "bob-id", keepAs: "follower" },
    });
    const bobRow = [...document.querySelectorAll<HTMLLIElement>(".th-project-share-row")]
      .find((row) => row.textContent?.includes("Bob"));
    const aliceRow = [...document.querySelectorAll<HTMLLIElement>(".th-project-share-row")]
      .find((row) => row.textContent?.includes("Alice"));
    expect(bobRow?.textContent).toContain("Owner");
    expect(aliceRow?.textContent).toContain("Follower");
  });

  it.each([
    {
      code: "last_owner",
      message: "The last project owner cannot be removed or demoted.",
      member: { principal: "user:alice-id", id: "alice-id", name: "Alice", role: "owner" as const },
    },
    {
      code: "access_via_team",
      message: "This person still has access through a team. Remove the team grant first.",
      member: { principal: "user:bob-id", id: "bob-id", name: "Bob", role: "editor" as const },
    },
  ])("shows the $code response when removing $member.name", async ({ code, message, member }) => {
    const fetchMock = makeApi({
      members: [member],
      write: (request) => request.method === "DELETE"
        ? new Response(JSON.stringify({ error: code, code }), {
          status: 409,
          headers: { "Content-Type": "application/json" },
        })
        : undefined,
    });
    harness = createProjectShareHarness(fetchMock);
    await harness.mount();
    await act(async () => buttonNamed(`Remove ${member.name}`).click());
    await settleApi(fetchMock);

    expect(document.querySelector('[role="alert"]')?.textContent).toBe(message);
  });
});
