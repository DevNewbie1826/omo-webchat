import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, setUnauthorizedHandler } from "../../lib/api";
import { checkAuth } from "../auth/auth";
import { detectFileTrigger, listDir, searchFiles } from "./fileSearch";

function unauthorizedResponse(): Response {
  return {
    ok: false,
    status: 401,
    statusText: "Unauthorized",
    json: async () => {
      throw new SyntaxError("empty body");
    },
  } as unknown as Response;
}

afterEach(() => {
  setUnauthorizedHandler(undefined);
  vi.unstubAllGlobals();
});

describe("file search unauthorized handling", () => {
  it("routes a search 401 through the shared unauthorized handler", async () => {
    const handler = vi.fn();
    setUnauthorizedHandler(handler);
    vi.stubGlobal("fetch", vi.fn(async () => unauthorizedResponse()));

    await expect(searchFiles("/work", "notes")).rejects.toBeInstanceOf(ApiError);
    expect(handler).toHaveBeenCalledExactlyOnceWith();
  });

  it("routes a directory-list 401 through the shared unauthorized handler", async () => {
    const handler = vi.fn();
    setUnauthorizedHandler(handler);
    vi.stubGlobal("fetch", vi.fn(async () => unauthorizedResponse()));

    await expect(listDir("/work", "./docs/")).rejects.toMatchObject({ status: 401 });
    expect(handler).toHaveBeenCalledExactlyOnceWith();
  });
});

describe("project filesystem route selection", () => {
  it("scopes mention search and directory browsing to the active project", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/auth/check") {
        return new Response(JSON.stringify({
          status: "ok", userId: "u-editor", displayName: "Editor", admin: false, mode: "sso-dev",
        }), { status: 200 });
      }
      return new Response(JSON.stringify({ results: [], entries: [], capped: false }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    await checkAuth();
    await searchFiles("/work", "notes", undefined, "ws/1");
    await listDir("/work", "./docs/", undefined, "ws/1");

    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
      "/api/auth/check",
      "/api/workspaces/ws%2F1/fs/search?path=%2Fwork&q=notes",
      "/api/workspaces/ws%2F1/fs/list?cwd=%2Fwork&path=.%2Fdocs%2F",
    ]);
  });

  it("keeps an admin's mention search on the global route", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      if (String(input) === "/api/auth/check") {
        return new Response(JSON.stringify({
          status: "ok", userId: "local", displayName: "Local admin", admin: true, mode: "password",
        }), { status: 200 });
      }
      return new Response(JSON.stringify({ results: [] }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    await checkAuth();
    await searchFiles("/work", "notes", undefined, "ws-1");

    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
      "/api/auth/check",
      "/api/fs/search?path=%2Fwork&q=notes",
    ]);
  });
});

describe("detectFileTrigger", () => {
  it("detects @ at the start with a query at the caret", () => {
    expect(detectFileTrigger("@ses", 4)).toEqual({ start: 0, query: "ses" });
  });

  it("detects @ after a space mid-line", () => {
    expect(detectFileTrigger("see @ses", 8)).toEqual({ start: 4, query: "ses" });
  });

  it("returns null when @ is not at a word boundary", () => {
    expect(detectFileTrigger("foo@bar", 7)).toBeNull();
  });

  it("returns null when the char before the caret is a space", () => {
    expect(detectFileTrigger("see @ses ", 9)).toBeNull();
  });

  it("returns null with no @ before the caret", () => {
    expect(detectFileTrigger("hello", 5)).toBeNull();
  });

  it("handles an empty query right after @", () => {
    expect(detectFileTrigger("see @", 5)).toEqual({ start: 4, query: "" });
  });

  it("returns null at caret 0", () => {
    expect(detectFileTrigger("@x", 0)).toBeNull();
  });
});
