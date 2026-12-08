import { describe, expect, it } from "vitest";
import { parseChatProviderFrame } from "./chatWsParse";

describe("provider server frames", () => {
  it("parses login completion without a chat session id", () => {
    expect(parseChatProviderFrame({
      type: "provider.login",
      provider: "openai",
      success: true,
    })).toEqual({
      type: "provider.login",
      provider: "openai",
      success: true,
    });
  });

  it("parses provider prompts and their selectable options without a chat session id", () => {
    expect(parseChatProviderFrame({
      type: "provider.prompt",
      provider: "anthropic",
      requestId: "prompt-1",
      kind: "select",
      message: "Choose an organization",
      options: ["Engineering", "Research"],
    })).toEqual({
      type: "provider.prompt",
      provider: "anthropic",
      requestId: "prompt-1",
      kind: "select",
      message: "Choose an organization",
      options: ["Engineering", "Research"],
    });
  });

  it("drops provider prompts with malformed options", () => {
    expect(parseChatProviderFrame({
      type: "provider.prompt",
      provider: "anthropic",
      requestId: "prompt-1",
      kind: "select",
      message: "Choose an organization",
      options: ["Engineering", 4],
    })).toBeNull();
  });
});
