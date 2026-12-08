import { afterEach, describe, expect, it, vi } from "vitest";
import { touchWorkspaceSession } from "./workspace";

describe("workspace session touch", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("accepts the follower no-op response without parsing a body", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })));

    await expect(touchWorkspaceSession("shared", "chat")).resolves.toBe(0);
  });
});
