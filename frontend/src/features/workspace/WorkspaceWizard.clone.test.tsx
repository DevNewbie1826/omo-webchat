import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api";
import { createWorkspace } from "./workspace";
import type { Workspace } from "./workspace";
import { fsBrowse } from "../terminal/terminal";
import type { FsBrowse } from "../terminal/terminal";
import { WorkspaceWizard } from "./WorkspaceWizard";

vi.mock("./workspace", () => ({ createWorkspace: vi.fn() }));
vi.mock("../terminal/terminal", () => ({ fsBrowse: vi.fn() }));

const created: Workspace = { id: "ws-1", name: "work", path: "/work", chats: [] };

function footerPrimary(): HTMLButtonElement {
  const button = document.body.querySelector<HTMLButtonElement>(".th-wizard-foot .th-btn--primary");
  if (!button) throw new Error("missing footer primary button");
  return button;
}

function typeInto(selector: string, value: string): void {
  const input = document.body.querySelector<HTMLInputElement>(selector);
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  if (!input || !setter) throw new Error(`missing input ${selector}`);
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("WorkspaceWizard clone from Git", () => {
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

  async function openNameStep(canClone: boolean): Promise<void> {
    await act(async () => {
      root.render(<WorkspaceWizard open canClone={canClone} onClose={() => undefined} onCreated={() => undefined} />);
      await Promise.resolve();
    });
    act(() => document.body.querySelector<HTMLButtonElement>(".th-picker-select button")?.click());
    expect(document.body.querySelector("#th-ws-name")).not.toBeNull();
  }

  it("hides the clone option outside multi-user mode", async () => {
    await openNameStep(false);
    expect(document.body.querySelector("#th-ws-name")).not.toBeNull();
    expect(document.body.querySelector(".th-wizard-clone")).toBeNull();
  });

  it("sends the trimmed clone URL and shows it before creating", async () => {
    vi.mocked(createWorkspace).mockResolvedValue(created);
    await openNameStep(true);
    act(() => document.body.querySelector<HTMLInputElement>(".th-wizard-clone-toggle input")?.click());
    typeInto("#th-ws-clone-url", "  git@github.com:org/app.git ");
    act(() => footerPrimary().click());

    expect(document.body.querySelector(".th-summary")?.textContent).toContain("git@github.com:org/app.git");
    await act(async () => footerPrimary().click());
    expect(createWorkspace).toHaveBeenCalledWith("work", "/work", "git@github.com:org/app.git");
  });

  it("blocks the next step until the URL looks like https or ssh", async () => {
    await openNameStep(true);
    act(() => document.body.querySelector<HTMLInputElement>(".th-wizard-clone-toggle input")?.click());
    expect(footerPrimary().disabled).toBe(true);
    typeInto("#th-ws-clone-url", "http://example.com/app.git");
    expect(footerPrimary().disabled).toBe(true);
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain("wizard.cloneUrlInvalid");
    typeInto("#th-ws-clone-url", "https://example.com/app.git");
    expect(footerPrimary().disabled).toBe(false);
  });

  it("creates without a clone URL when the option is off", async () => {
    vi.mocked(createWorkspace).mockResolvedValue(created);
    await openNameStep(true);
    act(() => footerPrimary().click());
    await act(async () => footerPrimary().click());
    expect(createWorkspace).toHaveBeenCalledWith("work", "/work");
  });

  it("explains a non-empty clone target", async () => {
    vi.mocked(createWorkspace).mockRejectedValue(
      new ApiError(409, "the project folder must be new or empty", { code: "clone_target_not_empty" }),
    );
    await openNameStep(true);
    act(() => document.body.querySelector<HTMLInputElement>(".th-wizard-clone-toggle input")?.click());
    typeInto("#th-ws-clone-url", "https://example.com/app.git");
    act(() => footerPrimary().click());
    await act(async () => footerPrimary().click());
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain("wizard.cloneTargetError");
  });
});
