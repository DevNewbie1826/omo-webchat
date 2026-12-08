import { act } from "react";

export function completeModalExits(): void {
  act(() => {
    const overlays = document.querySelectorAll<HTMLElement>('.th-modal-overlay[data-state="closing"]');
    for (const overlay of overlays) {
      overlay.dispatchEvent(new Event("animationend", { bubbles: true }));
    }
  });
}
