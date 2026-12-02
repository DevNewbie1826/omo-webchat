import { afterEach, describe, expect, it, vi } from "vitest";
import { checkAuth } from "../auth/auth";
import { createTerminal, downloadUrl, fsCreateFolder, fsList, fsRead } from "./terminal";

describe("createTerminal", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("sends one explicit provider and never a model or resume identity", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(
      JSON.stringify({ id: "chat-1", name: "chat", provider: "omo" }),
      { status: 201 },
    ));
    vi.stubGlobal("fetch", fetchMock);

    await createTerminal("ws-1", "", "omo");

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [path, init] = fetchMock.mock.calls[0]!;
    expect(path).toBe("/api/workspaces/ws-1/chats");
    expect(JSON.parse(String(init?.body))).toEqual({ name: "", provider: "omo" });
    expect(String(init?.body)).not.toContain("model");
    expect(String(init?.body)).not.toContain("resumeIdentity");
  });
});

describe("fsCreateFolder", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("posts the parent path and leaf name to the mkdir endpoint", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(
      JSON.stringify({ path: "/work/new" }),
      { status: 201 },
    ));
    vi.stubGlobal("fetch", fetchMock);

    const created = await fsCreateFolder("/work", "new");

    expect(created).toEqual({ path: "/work/new" });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [path, init] = fetchMock.mock.calls[0]!;
    expect(path).toBe("/api/fs/mkdir");
    expect(init?.method).toBe("POST");
    expect(JSON.parse(String(init?.body))).toEqual({ path: "/work", name: "new" });
  });
});

describe("project filesystem route selection", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("uses the project route for a non-admin after auth check", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/auth/check") {
        return new Response(JSON.stringify({
          status: "ok", userId: "u-editor", displayName: "Editor", admin: false, mode: "sso-dev",
        }), { status: 200 });
      }
      return new Response(JSON.stringify({ path: "/work", parent: null, entries: [] }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    await checkAuth();
    await fsList("/work", "ws/1");

    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
      "/api/auth/check",
      "/api/workspaces/ws%2F1/fs/list?path=%2Fwork",
    ]);
  });

  it("keeps an admin on the existing global read and download routes", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/auth/check") {
        return new Response(JSON.stringify({
          status: "ok", userId: "local", displayName: "Local admin", admin: true, mode: "password",
        }), { status: 200 });
      }
      return new Response(JSON.stringify({ content: "file", size: 4 }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    await checkAuth();
    await fsRead("/work/note.txt", "ws-1");

    expect(downloadUrl("/work/note.txt", "ws-1")).toBe("/api/fs/download?path=%2Fwork%2Fnote.txt");
    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
      "/api/auth/check",
      "/api/fs/read?path=%2Fwork%2Fnote.txt",
    ]);
  });
});
