import { useEffect, useRef } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
import type { AdminProject, AdminUser } from "./admin";

export type AdminUserDeleteFlow =
  | {
      readonly kind: "chats";
      readonly user: AdminUser;
      readonly chatCount: number;
    }
  | {
      readonly kind: "owners";
      readonly user: AdminUser;
      readonly projectIds: readonly string[];
      readonly choices: Readonly<Record<string, string>>;
      readonly takeoverToOwners: boolean;
    };

export interface AdminUserDeleteResolutionProps {
  readonly flow: AdminUserDeleteFlow | null;
  readonly users: readonly AdminUser[];
  readonly projects: readonly AdminProject[];
  readonly onCancel: () => void;
  readonly onChoice: (projectId: string, choice: string) => void;
  readonly onResolve: () => void;
}

export function AdminUserDeleteResolution({
  flow,
  users,
  projects,
  onCancel,
  onChoice,
  onResolve,
}: AdminUserDeleteResolutionProps) {
  const { t } = useT();
  const sectionRef = useRef<HTMLElement>(null);
  const flowKey = flow === null ? null : `${flow.kind}:${flow.user.id}`;
  // The panel renders below the user list; focus scrolls it into view.
  useEffect(() => {
    if (flowKey !== null) sectionRef.current?.focus();
  }, [flowKey]);
  if (flow === null) return null;

  switch (flow.kind) {
    case "chats":
      return (
        <section className="th-admin-delete-resolution" aria-labelledby="th-admin-takeover-title" ref={sectionRef} tabIndex={-1}>
          <h4 id="th-admin-takeover-title">{t("admin.users.takeoverTitle")}</h4>
          <p className="th-admin-description">{t("admin.users.takeoverMessage", { name: flow.user.name, count: flow.chatCount })}</p>
          <div className="th-admin-form-footer">
            <button className="th-btn th-btn--ghost" type="button" onClick={onCancel}>
              {t("common.cancel")}
            </button>
            <button className="th-btn th-btn--danger" type="button" onClick={onResolve}>
              {t("admin.users.takeover")}
            </button>
          </div>
        </section>
      );
    case "owners": {
      const projectNames = new Map(projects.map((project) => [project.id, project.name]));
      return (
        <section className="th-admin-delete-resolution" aria-labelledby="th-admin-last-owner-title" ref={sectionRef} tabIndex={-1}>
          <h4 id="th-admin-last-owner-title">{t("admin.users.lastOwnerTitle")}</h4>
          <p className="th-admin-description">{t("admin.users.lastOwnerMessage", { name: flow.user.name })}</p>
          {flow.projectIds.map((projectId, index) => {
            const projectName = projectNames.get(projectId) ?? t("admin.users.unnamedProject", { index: index + 1 });
            return (
              <label className="th-field" key={projectId}>
                <span className="th-field-label">{t("admin.users.ownerFor", { project: projectName })}</span>
                <select
                  className="th-input"
                  aria-label={t("admin.users.ownerFor", { project: projectName })}
                  value={flow.choices[projectId] ?? ""}
                  onChange={(event) => onChoice(projectId, event.currentTarget.value)}
                >
                  <option value="">{t("admin.users.chooseOwner")}</option>
                  <option value="orphan">{t("admin.users.orphan")}</option>
                  {users.filter((candidate) => candidate.id !== flow.user.id && !candidate.disabled).map((candidate) => (
                    <option value={candidate.id} key={candidate.id}>{candidate.name}</option>
                  ))}
                </select>
              </label>
            );
          })}
          <div className="th-admin-form-footer">
            <button className="th-btn th-btn--ghost" type="button" onClick={onCancel}>
              {t("common.cancel")}
            </button>
            <button
              className="th-btn th-btn--danger"
              type="button"
              disabled={flow.projectIds.some((projectId) => flow.choices[projectId] === undefined || flow.choices[projectId] === "")}
              onClick={onResolve}
            >
              {t("admin.users.confirmDelete")}
            </button>
          </div>
        </section>
      );
  }
    default:
      return assertNever(flow);
  }
}
