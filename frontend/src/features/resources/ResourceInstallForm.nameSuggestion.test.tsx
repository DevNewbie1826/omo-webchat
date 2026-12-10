import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ResourceInstallForm } from "./ResourceInstallForm";
import type { ResourceInstall } from "./resources";
import { suggestResourceName } from "./resources";

describe("suggestResourceName", () => {
  it.each([
    ["https://github.com/acme/portable-skill.git", "portable-skill"],
    ["https://github.com/acme/portable-skill/", "portable-skill"],
    ["git@github.com:acme/review-hook.git", "review-hook"],
    ["https://example.test/a/b/my skill.git?ref=main#top", "my-skill"],
    ["  report_tool.zip ", "report_tool"],
    ["https://example.test/..", ""],
    ["", ""],
  ])("maps %j to %j", (source, expected) => {
    expect(suggestResourceName(source)).toBe(expected);
  });
});

describe("ResourceInstallForm name suggestion", () => {
  let root: Root;
  let container: HTMLDivElement;
  let onInstall: ReturnType<typeof vi.fn<(request: ResourceInstall) => Promise<boolean>>>;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    onInstall = vi.fn(async () => true);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
  });

  async function mount(): Promise<void> {
    await act(async () => root.render(
      <ResourceInstallForm busy={false} title="Install" onInstall={onInstall} onDirtyChange={() => undefined} />,
    ));
  }

  function field(label: string): HTMLInputElement {
    const found = container.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`);
    if (found === null) throw new Error(`Missing input ${label}`);
    return found;
  }

  async function type(element: HTMLInputElement, value: string): Promise<void> {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("Missing native input value setter");
    await act(async () => {
      setter.call(element, value);
      element.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  it("fills an empty name from the Git URL and follows later URL edits", async () => {
    await mount();
    await type(field("admin.resources.gitUrl"), "https://github.com/acme/portable-skill.git");
    expect(field("admin.resources.name").value).toBe("portable-skill");

    await type(field("admin.resources.gitUrl"), "https://github.com/acme/other-skill");
    expect(field("admin.resources.name").value).toBe("other-skill");
  });

  it("keeps a typed name when the URL changes", async () => {
    await mount();
    await type(field("admin.resources.name"), "custom");
    await type(field("admin.resources.gitUrl"), "https://github.com/acme/portable-skill.git");
    expect(field("admin.resources.name").value).toBe("custom");
  });

  it("resumes suggesting after the name is cleared", async () => {
    await mount();
    await type(field("admin.resources.name"), "custom");
    await type(field("admin.resources.name"), "");
    await type(field("admin.resources.gitUrl"), "https://github.com/acme/portable-skill.git");
    expect(field("admin.resources.name").value).toBe("portable-skill");
  });

  it("submits the suggested name, which stays editable", async () => {
    await mount();
    await type(field("admin.resources.gitUrl"), "https://github.com/acme/portable-skill.git");
    await type(field("admin.resources.name"), "portable-skill-2");
    const submit = container.querySelector<HTMLButtonElement>("button[type=submit]");
    await act(async () => submit?.click());
    expect(onInstall).toHaveBeenCalledWith({
      kind: "skills",
      source: "git",
      name: "portable-skill-2",
      url: "https://github.com/acme/portable-skill.git",
    });
  });
});
