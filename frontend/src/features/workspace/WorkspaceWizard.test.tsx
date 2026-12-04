import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { WorkspaceWizard } from "./WorkspaceWizard";
import { createWorkspace } from "./workspace";
import { fsBrowse } from "../terminal/terminal";
import type { FsBrowse } from "../terminal/terminal";
import type { Workspace } from "./workspace";
import { I18nContext } from "../../i18n";
import type { I18nValue, Lang } from "../../i18n";

vi.mock("./workspace", () => ({ createWorkspace: vi.fn() }));
vi.mock("../terminal/terminal", () => ({ fsBrowse: vi.fn(), fsCreateFolder: vi.fn() }));

const discardMessages: Readonly<Record<Lang, Readonly<Record<string, string>>>> = {
  en: {
    "wizard.discardTitle": "Discard project changes?",
    "wizard.discardMessage": "Your project name and folder selection will be lost.",
    "wizard.discardConfirm": "Discard changes",
    "wizard.cancel": "Cancel",
  },
  ko: {
    "wizard.discardTitle": "프로젝트 변경 사항을 버릴까요?",
    "wizard.discardMessage": "프로젝트 이름과 폴더 선택이 사라집니다.",
    "wizard.discardConfirm": "변경 사항 버리기",
    "wizard.cancel": "취소",
  },
};

const closePaths = [
  ["en", "close icon"],
  ["en", "Escape"],
  ["en", "cancel button"],
  ["ko", "close icon"],
  ["ko", "Escape"],
  ["ko", "cancel button"],
] as const;

function localizedI18n(lang: Lang): I18nValue {
  return {
    lang,
    setLang: () => undefined,
    font: "system",
    setFont: () => undefined,
    fontSize: 13,
    setFontSize: () => undefined,
    t: key => discardMessages[lang][key] ?? key,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise;
  });
  return { promise, resolve };
}

function footerPrimary(): HTMLButtonElement {
  const button = document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--primary");
  if (!button) throw new Error("expected wizard primary button");
  return button;
}

describe("WorkspaceWizard creation", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.clearAllMocks();
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function renderWizard(open: boolean, lang: Lang, onClose: () => void): void {
    root.render(
      <I18nContext.Provider value={localizedI18n(lang)}>
        <WorkspaceWizard open={open} onClose={onClose} onCreated={() => undefined} />
      </I18nContext.Provider>,
    );
  }

  it.each(closePaths)("keeps edited project values when discard is canceled via %s in %s", async (lang, closePath) => {
    const { "wizard.discardTitle": title, "wizard.discardMessage": message, "wizard.discardConfirm": discard, "wizard.cancel": cancel } = discardMessages[lang];
    vi.mocked(fsBrowse).mockResolvedValue({ path: "/work", parent: null, dirs: [] });
    const onClose = vi.fn();
    act(() => renderWizard(true, lang, onClose));
    await act(async () => Promise.resolve());

    const select = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button"))
      .find(button => button.textContent?.includes("wizard.selectHere"));
    act(() => select?.click());
    const name = document.body.querySelector<HTMLInputElement>(".th-wizard-body input");
    if (!name) throw new Error("expected project name input");
    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      setter?.call(name, "Draft project");
      name.dispatchEvent(new Event("input", { bubbles: true }));
      name.dispatchEvent(new Event("change", { bubbles: true }));
    });

    const requestClose: Readonly<Record<typeof closePaths[number][1], () => void>> = {
      "close icon": () => document.body.querySelector<HTMLButtonElement>(".th-modal-close")?.click(),
      Escape: () => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })),
      "cancel button": () => document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--ghost")?.click(),
    };
    act(requestClose[closePath]);
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    const confirm = document.querySelector<HTMLElement>('[role="dialog"]');
    expect(confirm?.textContent).toContain(title);
    expect(confirm?.textContent).toContain(message);
    expect(confirm?.textContent).toContain(cancel);
    await act(async () => confirm?.querySelector<HTMLButtonElement>(".th-wizard-discard-cancel")?.click());

    expect(document.body.querySelector<HTMLInputElement>(".th-wizard-body input")?.value).toBe("Draft project");
    expect(onClose).not.toHaveBeenCalled();

    act(requestClose[closePath]);
    const reopenedConfirm = document.querySelector<HTMLElement>('[role="dialog"]');
    expect(reopenedConfirm?.textContent).toContain(discard);
    await act(async () => reopenedConfirm?.querySelector<HTMLButtonElement>(".th-wizard-discard-confirm")?.click());
    expect(onClose).toHaveBeenCalledOnce();
    act(() => renderWizard(false, lang, onClose));
    act(() => document.querySelector(".th-modal-overlay")?.dispatchEvent(new Event("animationend", { bubbles: true })));
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(0);
  });

  it.each(["en", "ko"] as const)("closes a pristine project wizard without confirmation in %s", async lang => {
    vi.mocked(fsBrowse).mockResolvedValue({ path: "/work", parent: null, dirs: [] });
    const onClose = vi.fn();
    act(() => renderWizard(true, lang, onClose));
    await act(async () => Promise.resolve());
    await act(async () => document.body.querySelector<HTMLButtonElement>(".th-modal-close")?.click());

    expect(onClose).toHaveBeenCalledOnce();
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    act(() => renderWizard(false, lang, onClose));
    act(() => document.querySelector(".th-modal-overlay")?.dispatchEvent(new Event("animationend", { bubbles: true })));
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(0);
  });

  it.each(["en", "ko"] as const)("confirms a changed folder before closing in %s", async lang => {
    vi.mocked(fsBrowse).mockImplementation(async path => ({
      path: path || "/work",
      parent: "/",
      dirs: ["src"],
    }));
    const onClose = vi.fn();
    act(() => renderWizard(true, lang, onClose));
    await act(async () => Promise.resolve());
    const folder = Array.from(document.body.querySelectorAll<HTMLButtonElement>(".th-picker-row"))
      .find(button => button.textContent?.includes("src"));
    act(() => folder?.click());
    await act(async () => Promise.resolve());
    act(() => document.body.querySelector<HTMLButtonElement>(".th-modal-close")?.click());

    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    expect(document.querySelector('[role="dialog"]')?.textContent)
      .toContain(discardMessages[lang]["wizard.discardTitle"]);
    expect(onClose).not.toHaveBeenCalled();
  });

  it.each(["en", "ko"] as const)("preserves the selected folder when discard is canceled in %s", async lang => {
    vi.mocked(fsBrowse).mockImplementation(async path => ({
      path: path || "/work",
      parent: "/",
      dirs: ["src"],
    }));
    const onClose = vi.fn();
    act(() => renderWizard(true, lang, onClose));
    await act(async () => Promise.resolve());
    const folder = Array.from(document.body.querySelectorAll<HTMLButtonElement>(".th-picker-row"))
      .find(button => button.textContent?.includes("src"));
    act(() => folder?.click());
    await act(async () => Promise.resolve());
    act(() => document.body.querySelector<HTMLButtonElement>(".th-modal-close")?.click());

    const confirm = document.querySelector<HTMLElement>('[role="dialog"]');
    await act(async () => confirm?.querySelector<HTMLButtonElement>(".th-wizard-discard-cancel")?.click());

    expect(onClose).not.toHaveBeenCalled();
    expect(document.body.querySelector(".th-picker-select-path")?.textContent).toBe("/work/src");
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
  });

  it("keeps a pending create open until its result is surfaced", async () => {
    const browse = deferred<FsBrowse>();
    vi.mocked(fsBrowse).mockReturnValue(browse.promise);
    const pending = deferred<Workspace>();
    const create = vi.mocked(createWorkspace);
    create.mockReturnValue(pending.promise);
    const onClose = vi.fn();
    const onCreated = vi.fn();
    const render = (open: boolean): void => {
      root.render(<WorkspaceWizard open={open} onClose={onClose} onCreated={onCreated} />);
    };

    act(() => {
      render(true);
    });
    expect(fsBrowse).toHaveBeenCalledTimes(1);
    await act(async () => {
      browse.resolve({ path: "/work", parent: null, dirs: [] });
    });

    const select = Array.from(document.body.querySelectorAll<HTMLButtonElement>("button"))
      .find((button) => button.textContent?.includes("wizard.selectHere"));
    expect(select).toBeDefined();
    act(() => {
      select?.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    act(() => {
      footerPrimary().dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    act(() => {
      footerPrimary().dispatchEvent(new MouseEvent("click", { bubbles: true }));
      footerPrimary().dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    expect(create).toHaveBeenCalledTimes(1);

    act(() => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    act(() => document.body.querySelector<HTMLButtonElement>(".th-modal-close")?.click());
    act(() => document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--ghost")?.click());
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    expect(onClose).not.toHaveBeenCalled();

    await act(async () => {
      pending.resolve({ id: "ws-1", name: "work", path: "/work", chats: [] });
    });
    expect(onCreated).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
    act(() => {
      render(false);
    });
    act(() => document.querySelector(".th-modal-overlay")?.dispatchEvent(new Event("animationend", { bubbles: true })));
  });
});
