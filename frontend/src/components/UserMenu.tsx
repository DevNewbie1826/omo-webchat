import { useEffect, useId, useRef, useState } from "react";
import { useT } from "../i18n";
import type { AuthUser } from "../features/auth/auth";
import { IconFile, IconGlobe, IconKey, IconLogOut, IconUsers } from "./icons";
import { ModalDialog } from "./ModalDialog";
import { useMediaQuery } from "../lib/useMediaQuery";
import "../styles/sidebar-user-menu.css";

export interface UserMenuProps {
  readonly user: AuthUser;
  readonly onLogout: () => void;
  readonly onOpenTeams?: () => void;
  readonly onOpenProviders?: () => void;
  readonly onOpenResources?: () => void;
  readonly onOpenSshKeys?: () => void;
}

export function UserMenu({ user, onLogout, onOpenTeams, onOpenProviders, onOpenResources, onOpenSshKeys }: UserMenuProps) {
  const { t } = useT();
  const compact = useMediaQuery("(max-width: 768px)");
  const [open, setOpen] = useState(false);
  const [rendered, setRendered] = useState(false);
  const [closing, setClosing] = useState(false);
  const toggleId = useId();
  const menuId = useId();
  const dialogLabelId = useId();
  const toggleRef = useRef<HTMLButtonElement>(null);
  const firstMenuItemRef = useRef<HTMLButtonElement>(null);
  const showProviders = user.mode === "multi-user" && onOpenProviders !== undefined;
  const showResources = user.mode === "multi-user" && onOpenResources !== undefined;
  const showSshKeys = user.mode === "multi-user" && onOpenSshKeys !== undefined;
  const firstAction = showProviders
    ? "providers"
    : showSshKeys
      ? "sshKeys"
      : showResources
        ? "resources"
        : onOpenTeams !== undefined ? "teams" : "logout";

  const closeMenu = (): void => {
    if (!open) return;
    setOpen(false);
    setClosing(true);
    toggleRef.current?.focus();
  };

  useEffect(() => {
    if (!open || compact) return;
    firstMenuItemRef.current?.focus();
    const onPointerDown = (event: PointerEvent): void => {
      const target = event.target;
      if (target instanceof Node && !toggleRef.current?.parentElement?.contains(target)) {
        closeMenu();
      }
    };
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        closeMenu();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [compact, open]);

  const initials = user.displayName.trim().split(/\s+/).slice(0, 2)
    .map((part) => part.charAt(0)).join("").toLocaleUpperCase();
  const menuContent = (
    <>
      <div className="th-user-menu-identity" role="group" aria-label={user.displayName}>
        <span className="th-user-menu-avatar" aria-hidden="true">{initials}</span>
        <span className="th-user-menu-name">{user.displayName}</span>
      </div>
      <div className="th-user-menu-divider" role="separator" />
      {showProviders ? (
        <button
          ref={firstAction === "providers" ? firstMenuItemRef : undefined}
          className="th-user-menu-item"
          type="button"
          role="menuitem"
          tabIndex={open ? 0 : -1}
          aria-haspopup="dialog"
          aria-controls="th-providers-dialog"
          onClick={() => {
            onOpenProviders?.();
            closeMenu();
          }}
        >
          <IconGlobe size={15} />
          <span>{t("providers.menu")}</span>
        </button>
      ) : null}
      {showSshKeys ? (
        <button
          ref={firstAction === "sshKeys" ? firstMenuItemRef : undefined}
          className="th-user-menu-item"
          type="button"
          role="menuitem"
          tabIndex={open ? 0 : -1}
          aria-haspopup="dialog"
          aria-controls="th-ssh-keys-dialog"
          onClick={() => {
            onOpenSshKeys?.();
            closeMenu();
          }}
        >
          <IconKey size={15} />
          <span>{t("sshKeys.menu")}</span>
        </button>
      ) : null}
      {showResources ? (
        <button
          ref={firstAction === "resources" ? firstMenuItemRef : undefined}
          className="th-user-menu-item"
          type="button"
          role="menuitem"
          tabIndex={open ? 0 : -1}
          aria-haspopup="dialog"
          aria-controls="th-resources-dialog"
          onClick={() => {
            onOpenResources?.();
            closeMenu();
          }}
        >
          <IconFile size={15} />
          <span>{t("resources.menu")}</span>
        </button>
      ) : null}
      {onOpenTeams ? (
        <button
          ref={firstAction === "teams" ? firstMenuItemRef : undefined}
          className="th-user-menu-item"
          type="button"
          role="menuitem"
          tabIndex={open ? 0 : -1}
          onClick={() => {
            onOpenTeams();
            closeMenu();
          }}
        >
          <IconUsers size={15} />
          <span>{t("teams.menu")}</span>
        </button>
      ) : null}
      <button
        ref={firstAction === "logout" ? firstMenuItemRef : undefined}
        className="th-user-menu-item"
        type="button"
        role="menuitem"
        tabIndex={open ? 0 : -1}
        onClick={onLogout}
      >
        <IconLogOut size={15} />
        <span>{t("sidebar.logout")}</span>
      </button>
    </>
  );

  return (
    <div className="th-user-menu">
      <button
        ref={toggleRef}
        id={toggleId}
        className={`th-user-menu-toggle${open ? " th-user-menu-toggle--on" : ""}`}
        type="button"
        aria-label={t("sidebar.userMenu", { name: user.displayName })}
        aria-haspopup={compact ? "dialog" : "menu"}
        aria-expanded={open}
        aria-controls={menuId}
        onClick={() => {
          if (open) {
            closeMenu();
          } else {
            toggleRef.current?.focus();
            setRendered(true);
            setClosing(false);
            setOpen(true);
          }
        }}
      >
        <span className="th-user-menu-avatar" aria-hidden="true">{initials}</span>
        <span className="th-user-menu-name">{user.displayName}</span>
      </button>

      {!compact && rendered && (
        <div
          id={menuId}
          className="th-user-menu-panel"
          data-state={closing ? "closing" : "open"}
          role={open ? "menu" : undefined}
          aria-hidden={!open}
          aria-labelledby={toggleId}
          onTransitionEnd={(event) => {
            if (event.currentTarget === event.target && closing) setRendered(false);
          }}
        >
          {menuContent}
        </div>
      )}

      {compact && (
        <ModalDialog
          open={rendered}
          onClose={closeMenu}
          labelledBy={dialogLabelId}
          closeLabel={t("common.close")}
          initialFocusSelector='[role="menuitem"]'
        >
          <span id={dialogLabelId} className="th-visually-hidden">
            {t("sidebar.userMenu", { name: user.displayName })}
          </span>
          <div
            id={menuId}
            className="th-user-menu-panel th-user-menu-sheet"
            data-state={closing ? "closing" : "open"}
            role={open ? "menu" : undefined}
            aria-hidden={!open}
            aria-labelledby={toggleId}
            onTransitionEnd={(event) => {
              if (event.currentTarget === event.target && closing) setRendered(false);
            }}
          >
            {menuContent}
          </div>
        </ModalDialog>
      )}
    </div>
  );
}
