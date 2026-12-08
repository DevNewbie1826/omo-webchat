import { describe, expect, it } from "vitest";
import { parseAccessChangedFrame } from "./chatWsParseAccess";

describe("chat access-change frames", () => {
  it.each([
    { role: "owner", expected: { type: "access.changed", wsId: "ws-1", role: "owner" } },
    { role: "editor", expected: { type: "access.changed", wsId: "ws-1", role: "editor" } },
    { role: "follower", expected: { type: "access.changed", wsId: "ws-1", role: "follower" } },
  ])("parses an access.changed frame with the $role role", ({ role, expected }) => {
    expect(parseAccessChangedFrame({ type: "access.changed", wsId: "ws-1", role })).toEqual(expected);
  });

  it("drops an access.changed frame with an unknown role", () => {
    expect(parseAccessChangedFrame({ type: "access.changed", wsId: "ws-1", role: "admin" })).toBeNull();
  });
});
