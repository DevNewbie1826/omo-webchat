import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { listUserProviders } from "./providers";

function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

describe("user provider API", () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("reads authentication from providers[].status and returns only public status", async () => {
    fetchMock.mockResolvedValue(jsonResponse({
      origin: "omo",
      providers: [
        {
          id: "openai",
          name: "OpenAI",
          status: { configured: true, source: "stored" },
          sharedAvailable: true,
          usingSharedKey: false,
          apiKey: "must-not-escape",
        },
        {
          id: "anthropic",
          name: "Anthropic",
          status: { configured: true, source: "environment" },
          sharedAvailable: true,
          usingSharedKey: true,
        },
      ],
    }));

    const providers = await listUserProviders();

    expect(providers).toEqual([
      {
        id: "openai",
        name: "OpenAI",
        configured: true,
        source: "stored",
        sharedAvailable: true,
        usingSharedKey: false,
        supportsOAuth: true,
        supportsApiKey: true,
      },
      {
        id: "anthropic",
        name: "Anthropic",
        configured: true,
        source: "environment",
        sharedAvailable: true,
        usingSharedKey: true,
        supportsOAuth: true,
        supportsApiKey: true,
      },
    ]);
    expect(JSON.stringify(providers)).not.toContain("must-not-escape");
  });

  it("merges per-method rows by id and keeps only the offered methods", async () => {
    fetchMock.mockResolvedValue(jsonResponse({
      providers: [
        { id: "anthropic", name: "Anthropic", authType: "oauth", status: { configured: false } },
        { id: "openrouter", name: "OpenRouter", authType: "api_key", status: { configured: false } },
        {
          id: "anthropic", name: "Anthropic", authType: "api_key",
          status: { configured: true, source: "stored" },
        },
      ],
    }));

    const providers = await listUserProviders();

    expect(providers).toEqual([
      {
        id: "anthropic", name: "Anthropic", configured: true, source: "stored",
        sharedAvailable: false, usingSharedKey: false, supportsOAuth: true, supportsApiKey: true,
      },
      {
        id: "openrouter", name: "OpenRouter", configured: false,
        sharedAvailable: false, usingSharedKey: false, supportsOAuth: false, supportsApiKey: true,
      },
    ]);
  });

  it("rejects malformed nested provider status", async () => {
    fetchMock.mockResolvedValue(jsonResponse({
      providers: [{
        id: "openai",
        status: { configured: "yes" },
        sharedAvailable: false,
        usingSharedKey: false,
      }],
    }));

    await expect(listUserProviders()).rejects.toThrow("Invalid provider list response");
  });
});
