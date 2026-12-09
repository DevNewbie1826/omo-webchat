import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { useAppConfig } from "../app-config";
import { I18nContext } from "../i18n";
import type { ChatHandlers } from "../lib/chatWs";
import { SidebarAccessProvider, SidebarUserMenu } from "./SidebarAccess";

vi.mock("../lib/useMediaQuery", () => ({ useMediaQuery: () => false }));
vi.mock("../lib/chatWs", () => ({
  connectChat: (handlers: ChatHandlers) => {
    handlers.onHello?.("test-instance");
    return { send: () => true, close: () => undefined };
  },
}));

const admin: AuthUser = {
  userId: "admin-1",
  displayName: "Ada Lovelace",
  admin: true,
  mode: "multi-user",
};

const singleUser: AuthUser = {
  userId: "local-1",
  displayName: "Local user",
  admin: false,
  mode: "sso-dev",
};

function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

describe("SidebarAccess provider actions", () => {
  let root: Root;
  let container: HTMLDivElement;
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), window.location.origin);
      if (url.pathname === "/api/invites") return jsonResponse([]);
      if (url.pathname === "/api/teams") return jsonResponse([]);
      if (url.pathname === "/api/me/ssh-keys") return jsonResponse({ keys: [] });
      if (url.pathname === "/api/me/providers") {
        return jsonResponse({
          origin: "omo",
          providers: [
            {
              id: "openai",
              name: "OpenAI",
              status: { configured: true, source: "stored" },
              sharedAvailable: true,
              usingSharedKey: false,
            },
            {
              id: "anthropic",
              name: "Anthropic",
              status: { configured: true, source: "environment" },
              sharedAvailable: true,
              usingSharedKey: true,
            },
          ],
        });
      }
      return new Response(null, { status: 204 });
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
    document.body.style.overflow = "";
    window.localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function Harness({ user }: { readonly user: AuthUser }): ReactElement {
    const config = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <SidebarAccessProvider user={user}>
          <SidebarUserMenu user={user} onLogout={() => undefined} />
        </SidebarAccessProvider>
      </I18nContext.Provider>
    );
  }

  async function mount(user: AuthUser): Promise<void> {
    await act(async () => root.render(<Harness user={user} />));
    await act(async () => {
      const responses = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(responses);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  async function openMenu(): Promise<void> {
    const toggle = container.querySelector<HTMLButtonElement>(".th-user-menu-toggle");
    if (toggle === null) throw new Error("Missing user-menu trigger");
    await act(async () => toggle.click());
  }

  async function openProviders(): Promise<void> {
    const item = container.querySelector<HTMLButtonElement>(
      '[role="menuitem"][aria-controls="th-providers-dialog"]',
    );
    if (item === null) throw new Error("Missing provider dialog action");
    await act(async () => item.click());
    await act(async () => {
      const responses = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(responses);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  it("offers Providers to multi-user accounts", async () => {
    await mount(admin);
    await openMenu();
    expect(container.querySelector('[role="menuitem"][aria-controls="th-providers-dialog"]')).not.toBeNull();
  });

  it("keeps provider and resource actions out of single-user mode", async () => {
    await mount(singleUser);
    await openMenu();
    expect(container.querySelector('[role="menuitem"][aria-controls="th-providers-dialog"]')).toBeNull();
    expect(container.querySelector('[role="menuitem"][aria-controls="th-resources-dialog"]')).toBeNull();
    expect(container.querySelector('[role="menuitem"][aria-controls="th-ssh-keys-dialog"]')).toBeNull();
  });

  it("opens SSH key management from the multi-user menu", async () => {
    await mount(admin);
    await openMenu();
    const item = container.querySelector<HTMLButtonElement>('[role="menuitem"][aria-controls="th-ssh-keys-dialog"]');
    if (item === null) throw new Error("Missing SSH key dialog action");
    await act(async () => item.click());

    expect(document.querySelector('[role="dialog"][id="th-ssh-keys-dialog"]')).not.toBeNull();
    expect(fetchMock.mock.calls.some((call) => String(call[0]) === "/api/me/ssh-keys")).toBe(true);
  });

  it("exposes a scoped resource manager in multi-user mode", async () => {
    await mount(admin);
    await openMenu();

    expect(container.querySelector('[role="menuitem"][aria-controls="th-resources-dialog"]')).not.toBeNull();
  });

  it("opens provider management and exposes personal versus shared controls", async () => {
    await mount(admin);
    await openMenu();
    await openProviders();

    expect(document.querySelector('[role="dialog"][id="th-providers-dialog"]')).not.toBeNull();
    const rows = [...document.querySelectorAll<HTMLLIElement>(".th-provider-row")];
    expect(rows).toHaveLength(2);
    const personal = rows[0];
    const shared = rows[1];
    if (personal === undefined || shared === undefined) throw new Error("Missing provider status rows");
    expect(personal.querySelector(".th-provider-status--connected")).not.toBeNull();
    expect(personal.querySelector(".th-provider-shared--available")).not.toBeNull();
    expect(shared.querySelector(".th-provider-status--connected")).not.toBeNull();
    expect(shared.querySelector(".th-provider-shared--using")).not.toBeNull();
    expect(personal.querySelectorAll(".th-btn--danger")).toHaveLength(1);
    expect(shared.querySelectorAll(".th-btn--danger")).toHaveLength(0);
  });
});
