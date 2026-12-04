import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import type { ReactNode } from "react";
import { createPortal } from "react-dom";
import { IconX } from "./icons";
import { MODAL_FOCUSABLE, modalStack } from "./modalStack";
import type { ModalStackEntry } from "./modalStack";

export interface ModalDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly labelledBy?: string;
  readonly id?: string;
  readonly closeLabel?: string;
  readonly initialFocusSelector?: string;
  /** Layout variants widen a media panel or pin a compact sheet to the viewport bottom. */
  readonly variant?: "default" | "media" | "sheet";
  readonly children: ReactNode;
}

export function ModalDialog({ open, onClose, labelledBy, id, closeLabel = "Close", initialFocusSelector, variant = "default", children }: ModalDialogProps) {
  const [mounted, setMounted] = useState(open);
  const panelRef = useRef<HTMLDivElement>(null);
  const overlayRef = useRef<HTMLDivElement>(null);
  const openRef = useRef(open);
  openRef.current = open;
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const selectorRef = useRef(initialFocusSelector);
  selectorRef.current = initialFocusSelector;
  const tokenRef = useRef<symbol | null>(null);
  if (tokenRef.current === null) tokenRef.current = Symbol("modal-dialog");
  const token = tokenRef.current;
  // Reactive top-state: only the top dialog advertises aria-modal. Lower
  // dialogs are made inert + aria-hidden imperatively by the stack.
  const isTop = useSyncExternalStore(modalStack.subscribe, () => modalStack.isTop(token));
  const close = useCallback(() => {
    if (openRef.current) onCloseRef.current();
  }, []);

  useEffect(() => {
    if (open) setMounted(true);
  }, [open]);

  useEffect(() => {
    const overlay = overlayRef.current;
    if (!mounted || !overlay) return;
    const finishExit = (event: AnimationEvent): void => {
      if (event.target === overlay && !openRef.current) setMounted(false);
    };
    overlay.addEventListener("animationend", finishExit);
    return () => overlay.removeEventListener("animationend", finishExit);
  }, [mounted]);

  useEffect(() => {
    if (!open || !mounted) return;
    const entry: ModalStackEntry = {
      token,
      getPanel: () => panelRef.current,
      getOverlay: () => overlayRef.current,
      getOnClose: () => close,
      focusInitial: () => {
        const panel = panelRef.current;
        if (!panel) return;
        const selector = selectorRef.current;
        const initial = selector ? panel.querySelector<HTMLElement>(selector) : null;
        const target = initial ?? panel.querySelector<HTMLElement>(MODAL_FOCUSABLE) ?? panel;
        target.focus();
      },
    };
    modalStack.push(entry);
    return () => modalStack.remove(token);
  }, [close, mounted, open, token]);

  if (!mounted) return null;

  return createPortal(
    <div
      ref={overlayRef}
      className={`th-modal-overlay${variant === "sheet" ? " th-modal-overlay--sheet" : ""}`}
      data-state={open ? "open" : "closing"}
      aria-hidden={!open || undefined}
      {...(!open ? { inert: "" } : {})}
    >
      <button
        type="button"
        className="th-modal-backdrop"
        tabIndex={-1}
        aria-label={closeLabel}
        onClick={() => {
          if (modalStack.isTop(token)) close();
        }}
      />
      <div
        ref={panelRef}
        id={id}
        className={`th-modal${variant === "media" ? " th-modal--media" : ""}${variant === "sheet" ? " th-modal--sheet" : ""}`}
        role={open ? "dialog" : undefined}
        aria-modal={isTop ? "true" : undefined}
        aria-labelledby={labelledBy}
        tabIndex={-1}
      >
        <button type="button" className="th-modal-close" onClick={close} aria-label={closeLabel} title={closeLabel}>
          <IconX size={15} />
        </button>
        {children}
      </div>
    </div>,
    document.body,
  );
}
