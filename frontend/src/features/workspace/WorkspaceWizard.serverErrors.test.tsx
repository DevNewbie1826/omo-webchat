import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext } from "../../i18n";
import type { I18nValue } from "../../i18n";
import { ApiError } from "../../lib/api";
import { createWorkspace } from "./workspace";
import type { Workspace } from "./workspace";
import { fsBrowse } from "../terminal/terminal";
import type { FsBrowse } from "../terminal/terminal";
import { WorkspaceWizard } from "./WorkspaceWizard";

vi.mock("./workspace", () => ({ createWorkspace: vi.fn() }));
vi.mock("../terminal/terminal", () => ({ fsBrowse: vi.fn() }));

const messages: Readonly<Record<string, string>> = {
  "wizard.pathOverlapError": "This folder overlaps an existing project. Choose a different folder.",
  "wizard.createError": "Failed to create workspace.",
  "wizard.createErrorNext": "Check the folder and try again.",
};

const english: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 13,
  setFontSize: () => undefined,
  t: (key) => messages[key] ?? key,
};

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((accept, decline) => {
    resolve = accept;
    reject = decline;
  });
  return { promise, resolve, reject };
}

describe("WorkspaceWizard server errors", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.mocked(createWorkspace).mockReset();
    vi.mocked(fsBrowse).mockResolvedValue({ path: "/work", parent: null, dirs: [] } satisfies FsBrowse);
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

  it.each([
    {
      name: "path overlap",
      error: new ApiError(409, "path overlaps an existing project", { code: "path_overlap" }),
      expected: "This folder overlaps an existing project. Choose a different folder.",
    },
    {
      name: "other server failure",
      error: new ApiError(500, "internal server error", { code: "internal" }),
      expected: "Failed to create workspace. Check the folder and try again.",
    },
  ])("explains a next step after a $name response", async ({ error, expected }) => {
    const request = deferred<Workspace>();
    vi.mocked(createWorkspace).mockReturnValue(request.promise);
    await act(async () => {
      root.render(
        <I18nContext.Provider value={english}>
          <WorkspaceWizard open onClose={() => undefined} onCreated={() => undefined} />
        </I18nContext.Provider>,
      );
      await Promise.resolve();
    });
    act(() => document.body.querySelector<HTMLButtonElement>(".th-picker-select button")?.click());
    act(() => document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--primary")?.click());
    act(() => {
      const name = document.body.querySelector<HTMLInputElement>("#th-ws-name");
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      if (name && setter) {
        setter.call(name, "project");
        name.dispatchEvent(new Event("input", { bubbles: true }));
      }
    });
    act(() => document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--primary")?.click());
    act(() => document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--primary")?.click());
    await act(async () => {
      request.reject(error);
      await request.promise.catch(() => undefined);
    });

    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain(expected);
  });
});
