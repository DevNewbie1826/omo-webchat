import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../auth/auth";
import { useAppConfig } from "../../app-config";
import { I18nContext } from "../../i18n";
import { EngineRestartDialog } from "./EngineRestartDialog";

const admin: AuthUser = {
  userId: "admin-1",
  displayName: "Ada Lovelace",
  admin: true,
  mode: "multi-user",
};

const users = [
  {
    id: admin.userId,
    name: admin.displayName,
    email: "ada@example.com",
    verified: true,
    admin: true,
    disabled: false,
    lastLoginAt: null,
    osAccount: "omo-u-ada",
  },
  {
    id: "user-b",
    name: "Grace Hopper",
    email: "grace@example.com",
    verified: true,
    admin: false,
    disabled: false,
    lastLoginAt: null,
    osAccount: "omo-u-grace",
  },
];

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("EngineRestartDialog multi-user job", () => {
  let container: HTMLDivElement;
  let root: Root;
  let fetchMock: ReturnType<typeof vi.fn>;
  let jobReads: number;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.useFakeTimers();
    jobReads = 0;
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), window.location.origin).pathname;
      if (path === "/api/admin/users") return jsonResponse(users);
      if (path === "/api/system/engine/restart" && init?.method === "POST") {
        return jsonResponse({ jobId: "restart-1" }, 202);
      }
      if (path === "/api/system/engine/restart/restart-1") {
        jobReads += 1;
        return jobReads === 1
          ? jsonResponse({
            jobId: "restart-1",
            status: "running",
            engines: [{ userId: "user-b", status: "running" }],
          })
          : jsonResponse({
            jobId: "restart-1",
            status: "completed_with_errors",
            engines: [
              { userId: "admin-1", status: "succeeded", before: "0.14.0", after: "0.14.1" },
              { userId: "user-b", status: "failed", error: "daemon unavailable" },
            ],
          });
      }
      return new Response(null, { status: 404, statusText: "Not Found" });
    });
    vi.stubGlobal("fetch", fetchMock);
    window.localStorage.setItem("th-lang", "en");
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  function Harness() {
    const config = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <EngineRestartDialog
          open
          onClose={() => undefined}
          runningChats={2}
          mode="multi-user"
        />
      </I18nContext.Provider>
    );
  }

  function button(name: string): HTMLButtonElement {
    const found = [...document.body.querySelectorAll<HTMLButtonElement>("button")]
      .find((item) => item.textContent?.trim() === name);
    if (found === undefined) throw new Error(`Missing button ${name}`);
    return found;
  }

  async function flushRequests(): Promise<void> {
    await act(async () => {
      const responses = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(responses);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  it("follows the 202 job and renders per-user restart results", async () => {
    await act(async () => root.render(<Harness />));
    await flushRequests();
    await act(async () => button("Restart").click());
    await flushRequests();

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/system/engine/restart",
      expect.objectContaining({ method: "POST", body: JSON.stringify({}) }),
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    await flushRequests();
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    await flushRequests();

    expect(jobReads).toBeGreaterThanOrEqual(2);
    expect(document.body.textContent).toContain("Grace Hopper");
    expect(document.body.textContent).toContain("daemon unavailable");
    expect(document.body.textContent).toContain("0.14.0");
    expect(document.body.textContent).toContain("0.14.1");
    expect(document.body.textContent).not.toContain("user-b");
  });
});
