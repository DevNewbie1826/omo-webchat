import { act, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { ModalDialog } from "./ModalDialog";

function Harness() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" data-opener onClick={() => setOpen(true)}>Open dialog</button>
      <button type="button" data-reopen onClick={() => setOpen(true)}>Reopen dialog</button>
      <ModalDialog open={open} onClose={() => setOpen(false)} labelledBy="exit-title">
        <h2 id="exit-title">Project actions</h2>
        <button type="button">Rename</button>
      </ModalDialog>
    </>
  );
}

describe("ModalDialog exit", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    act(() => root.render(<Harness />));
    container.querySelector<HTMLButtonElement>("[data-opener]")?.focus();
    act(() => container.querySelector<HTMLButtonElement>("[data-opener]")?.click());
  });

  afterEach(() => {
    act(() => root.unmount());
    container.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
  });

  it("fades a hidden visual exit after restoring focus", () => {
    const close = document.querySelector<HTMLButtonElement>(".th-modal-close");
    close?.focus();
    act(() => close?.click());

    const overlay = document.querySelector<HTMLElement>(".th-modal-overlay");
    const panel = overlay?.querySelector<HTMLElement>(".th-modal");
    expect(overlay?.getAttribute("data-state")).toBe("closing");
    expect(overlay?.getAttribute("aria-hidden")).toBe("true");
    expect(overlay?.hasAttribute("inert")).toBe(true);
    expect(panel?.getAttribute("role")).toBeNull();
    expect(panel?.getAttribute("aria-modal")).toBeNull();
    expect(document.activeElement).toBe(container.querySelector("[data-opener]"));
    expect(document.body.style.overflow).toBe("");
    act(() => overlay?.dispatchEvent(new Event("animationend", { bubbles: true })));

    expect(document.querySelector(".th-modal")).toBeNull();
  });

  it("does not let an interrupted exit unmount a reopened dialog", () => {
    act(() => document.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }),
    ));
    const exitingOverlay = document.querySelector(".th-modal-overlay");
    expect(exitingOverlay).not.toBeNull();
    act(() => container.querySelector<HTMLButtonElement>("[data-reopen]")?.click());
    act(() => exitingOverlay?.dispatchEvent(new Event("animationend", { bubbles: true })));
    expect(document.querySelector('[role="dialog"]')).not.toBeNull();
  });
});
