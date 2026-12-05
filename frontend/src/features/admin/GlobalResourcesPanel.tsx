import { useCallback, useEffect, useState } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { ApiError } from "../../lib/api";
import { assertNever } from "../../lib/assertNever";
import { useT } from "../../i18n";
import type { GlobalResource, GlobalResourceInstall, ResourceKind } from "./admin";
import { installGlobalResource, listGlobalResources, removeGlobalResource, setGlobalResourceEnabled } from "./admin";
import { GlobalResourceInstallForm } from "./GlobalResourceInstallForm";

type ResourceMap = Record<ResourceKind, readonly GlobalResource[]>;

export interface GlobalResourcesPanelProps {
  readonly onDirtyChange: (dirty: boolean) => void;
}

function globalResourceError(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError && error.status === 403) return t("admin.error.forbidden");
  if (error instanceof ApiError && error.status === 400) return t("admin.resources.error.invalid");
  if (error instanceof ApiError && error.status === 409) return t("admin.resources.error.exists");
  return t("admin.resources.error.generic");
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export function GlobalResourcesPanel({ onDirtyChange }: GlobalResourcesPanelProps) {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const [resources, setResources] = useState<ResourceMap>({ skills: [], extensions: [] });
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const reload = useCallback(async (signal?: AbortSignal): Promise<void> => {
    setLoading(true);
    setLoadError(null);
    try {
      const [skills, extensions] = await Promise.all([
        listGlobalResources("skills", signal),
        listGlobalResources("extensions", signal),
      ]);
      if (!signal?.aborted) setResources({ skills, extensions });
    } catch (cause) {
      if (!signal?.aborted && !isAbortError(cause)) setLoadError(globalResourceError(cause, t));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);

  const install = async (request: GlobalResourceInstall): Promise<boolean> => {
    const form = new FormData();
    form.append("name", request.name);
    form.append("source", request.source);
    switch (request.source) {
      case "git":
        form.append("url", request.url);
        break;
      case "zip":
        form.append("file", request.archive);
        break;
      default:
        assertNever(request);
    }
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await installGlobalResource(request.kind, form);
      await reload();
      setNotice(t("admin.resources.installed", { name: request.name }));
      return true;
    } catch (cause) {
      setActionError(globalResourceError(cause, t));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const toggle = async (resource: GlobalResource): Promise<void> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await setGlobalResourceEnabled(resource.kind, resource.name, !resource.enabled);
      setResources((current) => ({
        ...current,
        [resource.kind]: current[resource.kind].map((item) => item.name === resource.name
          ? { ...item, enabled: !resource.enabled }
          : item),
      }));
      setNotice(t("admin.resources.updated", { name: resource.name }));
    } catch (cause) {
      setActionError(globalResourceError(cause, t));
    } finally {
      setBusy(false);
    }
  };

  const remove = async (resource: GlobalResource): Promise<void> => {
    const accepted = await confirm({
      title: t("admin.resources.removeConfirmTitle"),
      message: t("admin.resources.removeConfirmMessage", { name: resource.name }),
      confirmLabel: t("admin.resources.removeConfirm"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (!accepted) return;
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await removeGlobalResource(resource.kind, resource.name);
      setResources((current) => ({
        ...current,
        [resource.kind]: current[resource.kind].filter((item) => item.name !== resource.name),
      }));
      setNotice(t("admin.resources.removed", { name: resource.name }));
    } catch (cause) {
      setActionError(globalResourceError(cause, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="th-admin-section" aria-labelledby="th-admin-resources-title" aria-busy={loading || busy}>
      <h3 id="th-admin-resources-title">{t("admin.resources.title")}</h3>
      {loadError !== null ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{loadError}</span>
          <button className="th-btn th-btn--ghost" type="button" onClick={() => void reload()}>
            {t("admin.retry")}
          </button>
        </div>
      ) : null}
      {actionError !== null ? <p className="th-alert th-alert--error" role="alert">{actionError}</p> : null}
      {notice !== null ? <p className="th-admin-notice" role="status">{notice}</p> : null}
      {loading && resources.skills.length + resources.extensions.length === 0 ? (
        <p className="th-admin-status" role="status">{t("admin.resources.loading")}</p>
      ) : null}
      {(["skills", "extensions"] as const).map((resourceKind) => {
        const list = resources[resourceKind];
        const title = t(resourceKind === "skills" ? "admin.resources.skills" : "admin.resources.plugins");
        return (
          <section className="th-admin-resource-group" aria-labelledby={`th-admin-${resourceKind}-title`} key={resourceKind}>
            <h4 id={`th-admin-${resourceKind}-title`}>{title}</h4>
            {list.length === 0 ? (
              <p className="th-admin-empty">{t("admin.resources.emptyKind", { kind: title.toLocaleLowerCase() })}</p>
            ) : (
              <ul className="th-admin-resource-list">
                {list.map((resource) => (
                  <li className="th-admin-resource" key={resource.name}>
                    <strong>{resource.name}</strong>
                    <span className="th-admin-resource-status">
                      {resource.enabled ? t("admin.resources.enabled") : t("admin.resources.disabled")}
                    </span>
                    <div className="th-admin-actions">
                      <button
                        className="th-btn th-btn--ghost"
                        type="button"
                        disabled={busy}
                        onClick={() => void toggle(resource)}
                      >
                        {resource.enabled
                          ? t("admin.resources.disableFor", { name: resource.name })
                          : t("admin.resources.enableFor", { name: resource.name })}
                      </button>
                      <button
                        className="th-btn th-btn--danger"
                        type="button"
                        disabled={busy}
                        onClick={() => void remove(resource)}
                      >
                        {t("admin.resources.removeFor", { name: resource.name })}
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
        );
      })}
      <GlobalResourceInstallForm busy={busy} onInstall={install} onDirtyChange={onDirtyChange} />
      {confirmDialog}
    </section>
  );
}
