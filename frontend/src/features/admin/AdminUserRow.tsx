import { useT } from "../../i18n";
import type { AdminUser, AdminUserPatch } from "./admin";

export interface AdminUserRowProps {
  readonly user: AdminUser;
  readonly busy: boolean;
  readonly rowError: string | null;
  readonly dateFormatter: Intl.DateTimeFormat;
  readonly onUpdate: (user: AdminUser, patch: AdminUserPatch) => Promise<void>;
  readonly onDelete: (user: AdminUser) => Promise<void>;
}

export function AdminUserRow({
  user,
  busy,
  rowError,
  dateFormatter,
  onUpdate,
  onDelete,
}: AdminUserRowProps) {
  const { t } = useT();
  return (
    <li className={`th-admin-user${user.disabled ? " th-admin-user--disabled" : ""}`} aria-busy={busy}>
      <div className="th-admin-user-identity">
        <strong>{user.name}</strong>
        <span className="th-admin-user-email">{user.email}</span>
        <span className="th-admin-user-badges">
          <span className={`th-admin-badge${user.disabled ? " th-admin-badge--warn" : " th-admin-badge--on"}`}>
            {user.disabled ? t("admin.users.disabled") : t("admin.users.enabled")}
          </span>
          {user.verified ? null : (
            <span className="th-admin-badge th-admin-badge--warn">{t("admin.users.unverified")}</span>
          )}
          {user.id === "local" ? (
            <span className="th-admin-badge">{t("admin.users.protected")}</span>
          ) : null}
        </span>
      </div>
      <dl className="th-admin-user-meta">
        <div>
          <dt>{t("admin.users.lastLogin")}</dt>
          <dd>{user.lastLoginAt === null ? t("admin.users.neverLoggedIn") : dateFormatter.format(new Date(user.lastLoginAt))}</dd>
        </div>
        <div>
          <dt>{t("admin.users.osAccount")}</dt>
          {user.osAccount
            ? <dd className="th-admin-mono">{user.osAccount}</dd>
            : <dd>{t("admin.users.noOsAccount")}</dd>}
        </div>
      </dl>
      <div className="th-admin-user-controls">
        <label className="th-admin-user-admin">
          <input
            type="checkbox"
            checked={user.admin}
            disabled={busy}
            aria-label={t("admin.users.makeAdminFor", { name: user.name })}
            onChange={(event) => void onUpdate(user, { admin: event.currentTarget.checked })}
          />
          <span>{t("admin.users.admin")}</span>
        </label>
        <button
          className="th-btn th-btn--ghost"
          type="button"
          disabled={busy}
          aria-label={t(user.disabled ? "admin.users.enableFor" : "admin.users.disableFor", { name: user.name })}
          onClick={() => void onUpdate(user, { disabled: !user.disabled })}
        >
          {user.disabled ? t("admin.users.enable") : t("admin.users.disable")}
        </button>
        {user.id === "local" ? null : (
          <button
            className="th-btn th-btn--danger-outline"
            type="button"
            disabled={busy}
            aria-label={t("admin.users.deleteFor", { name: user.name })}
            onClick={() => void onDelete(user)}
          >
            {t("admin.users.delete")}
          </button>
        )}
      </div>
      {rowError !== null ? <p className="th-alert th-alert--error th-admin-row-error" role="alert">{rowError}</p> : null}
    </li>
  );
}
