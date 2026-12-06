import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { ApiError } from "../../lib/api";
import { assertNever } from "../../lib/assertNever";
import { useT } from "../../i18n";
import type { Translate } from "../../i18n";
import {
  installResource,
  listResources,
  removeResource,
  setResourceEnabled,
} from "./resources";
import type {
  NpmPluginInstall,
  ResourceEntry,
  ResourceInstall,
  ResourceKind,
  ResourceScopePath,
} from "./resources";

type ResourceMap = Record<ResourceKind, readonly ResourceEntry[]>;

export interface ResourceScopeView {
  readonly resources: ResourceMap;
  readonly loading: boolean;
  readonly busy: boolean;
  readonly loadError: boolean;
  readonly actionError: string | null;
  readonly notice: string | null;
}

export interface ResourceScopeActions {
  readonly reload: () => Promise<void>;
  readonly install: (request: ResourceInstall) => Promise<boolean>;
  readonly installNpm: (request: NpmPluginInstall) => Promise<boolean>;
  readonly toggle: (resource: ResourceEntry) => Promise<void>;
  readonly remove: (resource: ResourceEntry) => Promise<void>;
}

export interface ResourceScopeState {
  readonly view: ResourceScopeView;
  readonly actions: ResourceScopeActions;
  readonly confirmDialog: ReactNode;
}

function resourceError(error: unknown, t: Translate): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return t("resources.error.forbidden");
    if (error.status === 400) return t("resources.error.invalid");
    if (error.status === 409) return t("resources.error.exists");
  }
  return t("resources.error.generic");
}

export function useResourceScope(
  scope: ResourceScopePath,
  scopeLabel: string,
  active: boolean,
): ResourceScopeState {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const [resources, setResources] = useState<ResourceMap>({ skills: [], extensions: [] });
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const loadControllerRef = useRef<AbortController | null>(null);

  const reload = useCallback(async (): Promise<void> => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    setLoadError(false);
    try {
      const [skills, extensions] = await Promise.all([
        listResources(scope, "skills", controller.signal),
        listResources(scope, "extensions", controller.signal),
      ]);
      if (!controller.signal.aborted) setResources({ skills, extensions });
    } catch (error) {
      if (controller.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
      if (error instanceof Error) {
        setLoadError(true);
        return;
      }
      throw error;
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [scope]);

  useEffect(() => {
    if (!active) return;
    void reload();
    return () => {
      loadControllerRef.current?.abort();
      loadControllerRef.current = null;
    };
  }, [active, reload]);

  const performInstall = async (
    kind: ResourceKind,
    form: FormData,
    name: string,
  ): Promise<boolean> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await installResource(scope, kind, form);
      await reload();
      setNotice(t("admin.resources.installed", { name }));
      return true;
    } catch (error) {
      if (error instanceof Error) {
        setActionError(resourceError(error, t));
        return false;
      }
      throw error;
    } finally {
      setBusy(false);
    }
  };

  const install = async (request: ResourceInstall): Promise<boolean> => {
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
    return performInstall(request.kind, form, request.name);
  };

  const installNpm = async (request: NpmPluginInstall): Promise<boolean> => {
    const form = new FormData();
    form.append("source", "npm");
    form.append("package", request.package);
    return performInstall("extensions", form, request.package);
  };

  const toggle = async (resource: ResourceEntry): Promise<void> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await setResourceEnabled(scope, resource.kind, resource.name, !resource.enabled);
      setResources((current) => ({
        ...current,
        [resource.kind]: current[resource.kind].map((item) => item.name === resource.name
          ? { ...item, enabled: !resource.enabled }
          : item),
      }));
      setNotice(t("admin.resources.updated", { name: resource.name }));
    } catch (error) {
      if (error instanceof Error) {
        setActionError(resourceError(error, t));
        return;
      }
      throw error;
    } finally {
      setBusy(false);
    }
  };

  const remove = async (resource: ResourceEntry): Promise<void> => {
    const accepted = await confirm({
      title: t("resources.removeConfirmTitle"),
      message: t("resources.removeConfirmMessage", { name: resource.name, scope: scopeLabel }),
      confirmLabel: t("admin.resources.removeConfirm"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (!accepted) return;
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await removeResource(scope, resource.kind, resource.name);
      setResources((current) => ({
        ...current,
        [resource.kind]: current[resource.kind].filter((item) => item.name !== resource.name),
      }));
      setNotice(t("admin.resources.removed", { name: resource.name }));
    } catch (error) {
      if (error instanceof Error) {
        setActionError(resourceError(error, t));
        return;
      }
      throw error;
    } finally {
      setBusy(false);
    }
  };

  return {
    view: { resources, loading, busy, loadError, actionError, notice },
    actions: { reload, install, installNpm, toggle, remove },
    confirmDialog,
  };
}
