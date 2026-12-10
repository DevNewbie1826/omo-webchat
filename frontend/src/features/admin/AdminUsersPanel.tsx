import { useCallback, useEffect, useMemo, useState } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { ApiError } from "../../lib/api";
import { assertNever } from "../../lib/assertNever";
import { useT } from "../../i18n";
import type { AdminProject, AdminUser, AdminUserDelete, AdminUserPatch } from "./admin";
import {
  adminResponseCode,
  adminResponseIds,
  adminUserError,
  deleteAdminUser,
  listAdminProjects,
  listAdminUsers,
  updateAdminUser,
} from "./admin";
import { AdminUserDeleteResolution } from "./AdminUserDeleteResolution";
import type { AdminUserDeleteFlow } from "./AdminUserDeleteResolution";
import { AdminUserRow } from "./AdminUserRow";

export function AdminUsersPanel() {
  const { t, lang } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const [users, setUsers] = useState<readonly AdminUser[]>([]);
  const [projects, setProjects] = useState<readonly AdminProject[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<{ readonly userId: string; readonly message: string } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busyUserId, setBusyUserId] = useState<string | null>(null);
  const [deleteFlow, setDeleteFlow] = useState<AdminUserDeleteFlow | null>(null);
  const dateFormatter = useMemo(() => new Intl.DateTimeFormat(lang, { dateStyle: "medium" }), [lang]);

  const load = useCallback(async (signal?: AbortSignal): Promise<void> => {
    setLoading(true);
    setLoadError(null);
    try {
      const [nextUsers, nextProjects] = await Promise.all([
        listAdminUsers(signal),
        listAdminProjects(signal),
      ]);
      if (signal?.aborted) return;
      setUsers(nextUsers);
      setProjects(nextProjects);
    } catch (cause) {
      if (!signal?.aborted && !(cause instanceof DOMException && cause.name === "AbortError")) {
        setLoadError(adminUserError(cause, t));
      }
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const updateUser = useCallback(async (
    user: AdminUser,
    patch: AdminUserPatch,
  ): Promise<void> => {
    setBusyUserId(user.id);
    setActionError(null);
    setNotice(null);
    try {
      const updated = await updateAdminUser(user.id, patch);
      setUsers((current) => current.map((item) => item.id === user.id ? updated : item));
      setNotice(t("admin.users.updated", { name: user.name }));
    } catch (cause) {
      setActionError({ userId: user.id, message: adminUserError(cause, t) });
    } finally {
      setBusyUserId(null);
    }
  }, [t]);

  const deleteRequest = useCallback(async (
    user: AdminUser,
    request: AdminUserDelete,
  ): Promise<void> => {
    setBusyUserId(user.id);
    setActionError(null);
    setNotice(null);
    try {
      await deleteAdminUser(user.id, request);
      setDeleteFlow(null);
      setUsers((current) => current.map((item) => item.id === user.id ? { ...item, disabled: true } : item));
      setNotice(t("admin.users.deleted", { name: user.name }));
      await load();
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409 && adminResponseCode(cause) === "last_owner") {
        setDeleteFlow({
          kind: "owners",
          user,
          projectIds: adminResponseIds(cause, "projectIds"),
          choices: {},
          takeoverToOwners: request.takeoverToOwners === true,
        });
      } else if (cause instanceof ApiError && cause.status === 409 && adminResponseCode(cause) === "owns_chats") {
        if (request.takeoverToOwners === true) {
          setActionError({ userId: user.id, message: t("admin.users.error.takeoverFailed") });
        } else {
          setDeleteFlow({
            kind: "chats",
            user,
            chatCount: adminResponseIds(cause, "chatIds").length,
          });
        }
      } else {
        setActionError({ userId: user.id, message: adminUserError(cause, t) });
      }
    } finally {
      setBusyUserId(null);
    }
  }, [load, t]);

  const beginDelete = useCallback(async (user: AdminUser): Promise<void> => {
    const accepted = await confirm({
      title: t("admin.users.deleteConfirmTitle"),
      message: t("admin.users.deleteConfirmMessage", { name: user.name }),
      confirmLabel: t("admin.users.deleteConfirm"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (accepted) await deleteRequest(user, {});
  }, [confirm, deleteRequest, t]);

  const resolveDeleteFlow = async (): Promise<void> => {
    if (deleteFlow === null) return;
    switch (deleteFlow.kind) {
      case "chats":
        await deleteRequest(deleteFlow.user, { takeoverToOwners: true });
        return;
      case "owners": {
        if (deleteFlow.projectIds.some((projectId) => deleteFlow.choices[projectId] === undefined)) return;
        const transferTo: Record<string, string> = {};
        let orphan = false;
        for (const projectId of deleteFlow.projectIds) {
          const choice = deleteFlow.choices[projectId];
          if (choice === "orphan") orphan = true;
          else if (choice !== undefined) transferTo[projectId] = choice;
        }
        await deleteRequest(deleteFlow.user, {
          transferTo,
          orphan,
          ...(deleteFlow.takeoverToOwners ? { takeoverToOwners: true } : {}),
        });
        return;
      }
      default:
        return assertNever(deleteFlow);
    }
  };

  return (
    <section className="th-admin-section" aria-labelledby="th-admin-users-title" aria-busy={loading || busyUserId !== null}>
      <header className="th-admin-section-head">
        <h3 id="th-admin-users-title">
          {t("admin.users.title")}
          {users.length > 0 ? <span className="th-admin-count">{users.length}</span> : null}
        </h3>
        <p className="th-admin-description">{t("admin.users.description")}</p>
      </header>
      {loadError !== null ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{loadError}</span>
          <button className="th-btn th-btn--ghost th-alert-action" type="button" onClick={() => void load()}>
            {t("admin.retry")}
          </button>
        </div>
      ) : null}
      {notice !== null ? <p className="th-admin-notice" role="status">{notice}</p> : null}
      {loading && users.length === 0 ? (
        <p className="th-admin-status" role="status">{t("admin.loading")}</p>
      ) : null}
      {!loading && loadError === null && users.length === 0 ? (
        <p className="th-admin-empty">{t("admin.users.empty")}</p>
      ) : null}
      {users.length > 0 ? (
        <ul className="th-admin-user-list">
          {users.map((user) => (
            <AdminUserRow
              key={user.id}
              user={user}
              busy={busyUserId === user.id}
              rowError={actionError?.userId === user.id ? actionError.message : null}
              dateFormatter={dateFormatter}
              onUpdate={updateUser}
              onDelete={beginDelete}
            />
          ))}
        </ul>
      ) : null}
      <AdminUserDeleteResolution
        flow={deleteFlow}
        users={users}
        projects={projects}
        onCancel={() => setDeleteFlow(null)}
          onChoice={(projectId, choice) => setDeleteFlow((current) => {
            if (current === null) return current;
            switch (current.kind) {
              case "chats":
                return current;
              case "owners":
                return { ...current, choices: { ...current.choices, [projectId]: choice } };
              default:
                return assertNever(current);
            }
          })}
        onResolve={() => void resolveDeleteFlow()}
      />
      {confirmDialog}
    </section>
  );
}
