import { afterEach, describe, expect, it } from "vitest";
import { hasChatOwnerConsent, rememberChatOwnerConsent } from "./chatOwnerConsent";

describe("chat owner consent storage", () => {
  afterEach(() => window.localStorage.clear());

  it("scopes consent to the current user, chat, and engine owner", () => {
    rememberChatOwnerConsent("u-editor", "chat-1", "u-owner");

    expect(hasChatOwnerConsent("u-editor", "chat-1", "u-owner")).toBe(true);
    expect(hasChatOwnerConsent("u-other", "chat-1", "u-owner")).toBe(false);
    expect(hasChatOwnerConsent("u-editor", "chat-2", "u-owner")).toBe(false);
    expect(hasChatOwnerConsent("u-editor", "chat-1", "u-next-owner")).toBe(false);
  });
});
