import { useId } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
import type { ResourceEntry, ResourceKind } from "./resources";

export interface ResourceKindSectionProps {
  readonly kind: ResourceKind;
  readonly resources: readonly ResourceEntry[];
  readonly canManage: boolean;
  readonly busy: boolean;
  readonly onToggle: (resource: ResourceEntry) => Promise<void>;
  readonly onRemove: (resource: ResourceEntry) => Promise<void>;
}

export function ResourceKindSection({
  kind,
  resources,
  canManage,
  busy,
  onToggle,
  onRemove,
}: ResourceKindSectionProps) {
  const { t } = useT();
  const titleId = useId();
  const title = (() => {
    switch (kind) {
      case "skills":
        return t("admin.resources.skills");
      case "extensions":
        return t("admin.resources.plugins");
      default:
        return assertNever(kind);
    }
  })();

  return (
    <section className="th-admin-resource-group" aria-labelledby={titleId}>
      <h4 id={titleId}>
        {title}
        <span className="th-admin-count">{resources.length}</span>
      </h4>
      {resources.length === 0 ? (
        <p className="th-admin-empty">{t("resources.emptyKind", { kind: title.toLocaleLowerCase() })}</p>
      ) : (
        <ul className="th-admin-resource-list">
          {resources.map((resource) => (
            <li className="th-admin-resource th-resource-row" key={resource.name}>
              <strong className="th-admin-resource-name">{resource.name}</strong>
              <span className={`th-admin-badge${resource.enabled ? " th-admin-badge--on" : ""}`}>
                {resource.enabled ? t("admin.resources.enabled") : t("admin.resources.disabled")}
              </span>
              {canManage ? (
                <div className="th-admin-actions">
                  {resource.name.startsWith("npm:") ? null : (
                    <button
                      className="th-btn th-btn--ghost"
                      type="button"
                      disabled={busy}
                      aria-label={resource.enabled
                        ? t("admin.resources.disableFor", { name: resource.name })
                        : t("admin.resources.enableFor", { name: resource.name })}
                      onClick={() => void onToggle(resource)}
                    >
                      {resource.enabled ? t("admin.resources.disable") : t("admin.resources.enable")}
                    </button>
                  )}
                  <button
                    className="th-btn th-btn--danger-outline"
                    type="button"
                    disabled={busy}
                    aria-label={t("admin.resources.removeFor", { name: resource.name })}
                    onClick={() => void onRemove(resource)}
                  >
                    {t("admin.resources.remove")}
                  </button>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
