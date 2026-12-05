import { act } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthUser } from "../features/auth/auth";
import { useAppConfig } from "../app-config";
import { I18nContext } from "../i18n";
import { SidebarAccessProvider } from "./SidebarAccess";
import { SidebarFooter } from "./SidebarFooter";

const admin: AuthUser = {
  userId: "admin-1",
  displayName: "Ada Lovelace",
  admin: true,
  mode: "multi-user",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function responseFor(input: RequestInfo | URL): Response {
  const url = input instanceof Request
    ? new URL(input.url)
    : new URL(String(input), window.location.href);
  const prefix = "/api/admin/shared-credentials/";
  if (url.pathname.startsWith(prefix)) {
    return jsonResponse({
      provider: url.pathname.slice(prefix.length),
      configured: false,
      audience: { all: true },
    });
  }
  return jsonResponse([]);
}

describe("AdminConsoleDialog unsaved form changes", () => {
  let root: Root;
  let container: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => responseFor(input)));
    window.localStorage.setItem("th-lang", "en");
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    window.localStorage.clear();
  });

  function Harness(): ReactElement {
    const config = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <SidebarAccessProvider user={admin}>
          <SidebarFooter user={admin} onLogout={() => undefined} runningChats={0} />
        </SidebarAccessProvider>
      </I18nContext.Provider>
    );
  }

  async function openAdminConsole(): Promise<void> {
    await act(async () => root.render(<Harness />));
    const settings = container.querySelector<HTMLButtonElement>(".th-settings-menu > button");
    if (settings === null) throw new Error("Missing settings trigger");
    await act(async () => settings.click());
    const entry = [...container.querySelectorAll<HTMLButtonElement>("button")]
      .find((button) => button.textContent?.trim() === "Admin console");
    if (entry === undefined) throw new Error("Missing admin console entry");
    await act(async () => {
      entry.click();
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  function clickButton(label: string): HTMLButtonElement {
    const button = [...document.body.querySelectorAll<HTMLButtonElement>("button")]
      .find((candidate) => candidate.textContent?.trim() === label);
    if (button === undefined) throw new Error(`Missing button: ${label}`);
    return button;
  }

  function field(label: string): HTMLInputElement {
    const input = document.body.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`);
    if (input === null) throw new Error(`Missing input: ${label}`);
    return input;
  }

  function setInputValue(input: HTMLInputElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native input value setter");
    act(() => {
      setter.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  async function selectTab(id: "credentials" | "resources"): Promise<void> {
    const tab = document.body.querySelector<HTMLButtonElement>(`#th-admin-tab-${id}`);
    if (tab === null) throw new Error(`Missing admin tab: ${id}`);
    await act(async () => {
      tab.click();
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  async function closeAdminConsole(): Promise<void> {
    const close = document.body.querySelector<HTMLButtonElement>("#th-admin-dialog .th-modal-close");
    if (close === null) throw new Error("Missing admin console close button");
    await act(async () => {
      close.click();
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  it("asks before closing credential edits and preserves them when canceled", async () => {
    await openAdminConsole();
    await selectTab("credentials");
    setInputValue(field("API key for Anthropic"), "test-only-draft");

    await closeAdminConsole();

    expect(document.body.textContent).toContain("Discard unsaved changes?");
    await act(async () => clickButton("Cancel").click());
    expect(document.getElementById("th-admin-dialog")).not.toBeNull();
    expect(field("API key for Anthropic").value).toBe("test-only-draft");

    await closeAdminConsole();
    await act(async () => clickButton("Discard changes").click());
    expect(document.getElementById("th-admin-dialog")).toBeNull();
  });

  it("confirms before switching providers with a credential draft", async () => {
    await openAdminConsole();
    await selectTab("credentials");
    setInputValue(field("API key for Anthropic"), "test-only-draft");

    await act(async () => clickButton("Google").click());
    expect(document.body.textContent).toContain("Discard unsaved changes?");
    expect(clickButton("Anthropic").getAttribute("aria-pressed")).toBe("true");
    expect(field("API key for Anthropic").value).toBe("test-only-draft");

    await act(async () => clickButton("Cancel").click());
    expect(clickButton("Anthropic").getAttribute("aria-pressed")).toBe("true");
    expect(field("API key for Anthropic").value).toBe("test-only-draft");

    await act(async () => clickButton("Google").click());
    await act(async () => clickButton("Discard changes").click());
    await act(async () => { await Promise.resolve(); await Promise.resolve(); });
    expect(clickButton("Google").getAttribute("aria-pressed")).toBe("true");
    expect(field("API key for Google").value).toBe("");
  });

  it("asks before closing a global resource install draft", async () => {
    await openAdminConsole();
    await selectTab("resources");
    setInputValue(field("Resource name"), "test-skill");

    await closeAdminConsole();

    expect(document.body.textContent).toContain("Discard unsaved changes?");
    await act(async () => clickButton("Cancel").click());
    expect(document.getElementById("th-admin-dialog")).not.toBeNull();
    expect(field("Resource name").value).toBe("test-skill");
  });
});
