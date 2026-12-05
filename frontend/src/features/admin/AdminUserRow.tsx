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
    <li className="th-admin-user" aria-busy={busy}>
      <div className="th-admin-user-identity">
        <strong>{user.name}</strong>
        <span>{user.email}</span>
        <span>{user.verified ? t("admin.users.verified") : t("admin.users.unverified")}</span>
      </div>
      <dl className="th-admin-user-meta">
        <div>
          <dt>{t("admin.users.lastLogin")}</dt>
          <dd>{user.lastLoginAt === null ? t("admin.users.neverLoggedIn") : dateFormatter.format(new Date(user.lastLoginAt))}</dd>
        </div>
        <div>
          <dt>{t("admin.users.osAccount")}</dt>
          <dd>{user.osAccount || t("admin.users.noOsAccount")}</dd>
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
        <span className={`th-admin-user-status${user.disabled ? " th-admin-user-status--disabled" : ""}`}>
          {user.disabled ? t("admin.users.disabled") : t("admin.users.enabled")}
        </span>
        <button
          className="th-btn th-btn--ghost"
          type="button"
          disabled={busy}
          aria-label={t(user.disabled ? "admin.users.enableFor" : "admin.users.disableFor", { name: user.name })}
          onClick={() => void onUpdate(user, { disabled: !user.disabled })}
        >
          {user.disabled ? t("admin.users.enable") : t("admin.users.disable")}
        </button>
        {user.id === "local" ? (
          <span className="th-admin-user-protected">{t("admin.users.protected")}</span>
        ) : (
          <button
            className="th-btn th-btn--danger"
            type="button"
            disabled={busy}
            onClick={() => void onDelete(user)}
          >
            {t("admin.users.deleteFor", { name: user.name })}
          </button>
        )}
      </div>
      {rowError !== null ? <p className="th-alert th-alert--error" role="alert">{rowError}</p> : null}
    </li>
  );
}
