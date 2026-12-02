import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { I18nContext, translate } from "../i18n";
import type { I18nValue } from "../i18n";
import { useMediaQuery } from "../lib/useMediaQuery";
import type { AuthUser } from "../features/auth/auth";
import { UserMenu } from "./UserMenu";

const media = vi.hoisted(() => ({ compact: false }));

vi.mock("../lib/useMediaQuery", () => ({ useMediaQuery: () => media.compact }));

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

const user: AuthUser = {
  userId: "u-ada",
  displayName: "Ada Lovelace",
  admin: false,
  mode: "sso-dev",
};

describe("UserMenu", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    media.compact = false;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function renderMenu(): void {
    act(() => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <UserMenu user={user} onLogout={() => undefined} />
        </I18nContext.Provider>,
      );
    });
  }

  it("opens a compact modal sheet with a visible close action and restores focus", () => {
    media.compact = true;
    renderMenu();
    const toggle = container.querySelector<HTMLButtonElement>(".th-user-menu-toggle");
    act(() => toggle?.click());

    const dialog = document.querySelector('[role="dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.querySelector('[role="menu"]')).not.toBeNull();
    expect(dialog?.querySelector('[role="group"][aria-label="Ada Lovelace"]')).not.toBeNull();
    expect(dialog?.querySelector('[role="separator"]')).not.toBeNull();
    expect(dialog?.querySelector('[role="menu"]')?.querySelectorAll(":scope > *")).toHaveLength(3);
    const close = dialog?.querySelector<HTMLButtonElement>(".th-modal-close");
    expect(close?.getAttribute("aria-label")).toBe(translate("en", "common.close"));
    act(() => close?.click());
    const closingPanel = dialog?.querySelector<HTMLElement>(".th-user-menu-sheet");
    expect(closingPanel?.dataset["state"]).toBe("closing");
    act(() => closingPanel?.dispatchEvent(new Event("transitionend", { bubbles: true })));

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.activeElement).toBe(toggle);
  });

  it("names the compact dialog with the user menu label", () => {
    media.compact = true;
    renderMenu();
    const toggle = container.querySelector<HTMLButtonElement>(".th-user-menu-toggle");
    act(() => toggle?.click());

    const expected = translate("en", "sidebar.userMenu", { name: user.displayName });
    expect(expected).toBe("User menu for Ada Lovelace");
    expect(document.querySelector('[role="dialog"]')).not.toBeNull();
    expect(document.querySelector('[role="dialog"]')?.getAttribute("aria-labelledby"))
      .not.toBeNull();
    const named = document.querySelector(`[id="${document.querySelector('[role="dialog"]')?.getAttribute("aria-labelledby")}"]`);
    expect(named?.textContent).toBe(expected);
  });

  it("closes on an outside pointer press and restores focus to the trigger", () => {
    renderMenu();
    const toggle = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    act(() => toggle?.click());

    act(() => document.body.dispatchEvent(new Event("pointerdown", { bubbles: true })));

    const panel = container.querySelector<HTMLElement>(".th-user-menu-panel");
    expect(panel?.dataset["state"]).toBe("closing");
    act(() => panel?.dispatchEvent(new Event("transitionend", { bubbles: true })));
    expect(container.querySelector('[role="menu"]')).toBeNull();
    expect(document.activeElement).toBe(toggle);
  });

  it("exposes identity and divider as valid desktop menu children", () => {
    renderMenu();
    const toggle = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    act(() => toggle?.click());

    const menu = container.querySelector<HTMLElement>('[role="menu"]');
    expect(menu?.querySelector('[role="group"][aria-label="Ada Lovelace"]')).not.toBeNull();
    expect(menu?.querySelector('[role="separator"]')).not.toBeNull();
    expect(menu?.querySelectorAll(":scope > *")).toHaveLength(3);
  });

  it("keeps the exit transition mounted and can reopen it before exit completes", () => {
    renderMenu();
    const toggle = container.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]');
    act(() => toggle?.click());
    const panel = container.querySelector<HTMLElement>('[role="menu"]');
    act(() => document.body.dispatchEvent(new Event("pointerdown", { bubbles: true })));

    expect(panel?.dataset["state"]).toBe("closing");
    act(() => toggle?.click());
    expect(container.querySelector('[role="menu"]')).toBe(panel);
    expect(panel?.dataset["state"]).toBe("open");

    act(() => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(panel?.dataset["state"]).toBe("closing");
    act(() => panel?.dispatchEvent(new Event("transitionend", { bubbles: true })));
    expect(container.querySelector('[role="menu"]')).toBeNull();
  });
});
