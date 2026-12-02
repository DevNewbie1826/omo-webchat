import { afterEach, describe, expect, it, vi } from "vitest";
import { apiJson, apiVoid } from "../../lib/api";
import { checkAuth, currentUserIsAdmin, logout } from "./auth";

vi.mock("../../lib/api", () => ({
  ApiError: class ApiError extends Error {
    constructor(readonly status: number) {
      super(String(status));
    }
  },
  apiJson: vi.fn(),
  apiVoid: vi.fn(),
}));

afterEach(() => {
  vi.clearAllMocks();
});

describe("frontend auth state", () => {
  it("returns the identity and role reported by auth/check", async () => {
    vi.mocked(apiJson).mockResolvedValue({
      status: "ok",
      userId: "u-ada",
      displayName: "Ada Lovelace",
      admin: false,
      mode: "sso-dev",
      passwordLogin: false,
    });

    await expect(checkAuth()).resolves.toEqual({
      userId: "u-ada",
      displayName: "Ada Lovelace",
      admin: false,
      mode: "sso-dev",
    });
    expect(currentUserIsAdmin()).toBe(false);
  });

  it("returns the provider logout URL so the browser can finish sign-out", async () => {
    vi.mocked(apiJson).mockResolvedValue({
      status: "ok",
      redirect: "https://idp.example/logout",
    });

    await expect(logout()).resolves.toBe("https://idp.example/logout");
    expect(apiJson).toHaveBeenCalledWith("/api/logout", { method: "POST" });
  });
});
