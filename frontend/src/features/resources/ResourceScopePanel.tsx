import { useId, useRef } from "react";
import { useT } from "../../i18n";
import type { ResourceEntry, ResourceScopePath } from "./resources";
import { NpmPluginInstallForm } from "./NpmPluginInstallForm";
import { ResourceInstallForm } from "./ResourceInstallForm";
import { ResourceKindSection } from "./ResourceKindSection";
import { ToolsSection } from "./ToolsSection";
import { useResourceScope } from "./useResourceScope";

export interface ResourceScopePanelProps {
  readonly scope: ResourceScopePath;
  readonly scopeLabel: string;
  readonly canManage: boolean;
  readonly active: boolean;
  readonly onDirtyChange: (dirty: boolean) => void;
}

export function ResourceScopePanel({
  scope,
  scopeLabel,
  canManage,
  active,
  onDirtyChange,
}: ResourceScopePanelProps) {
  const { t } = useT();
  const state = useResourceScope(scope, scopeLabel, active);
  const titleId = useId();
  const installDirtyRef = useRef(false);
  const npmDirtyRef = useRef(false);
  const toolsDirtyRef = useRef(false);
  const personal = scope === "user";
  const installTitle = scope === "global"
    ? t("admin.resources.installTitle")
    : t("resources.installTitle");
  const description = scope === "global"
    ? t("resources.scopeDescription.global")
    : scope === "user"
      ? t("resources.scopeDescription.user")
      : t("resources.scopeDescription.team");

  const reportDirty = (): void => {
    onDirtyChange(installDirtyRef.current || npmDirtyRef.current || toolsDirtyRef.current);
  };

  const reportInstallDirty = (dirty: boolean): void => {
    installDirtyRef.current = dirty;
    reportDirty();
  };

  const reportNpmDirty = (dirty: boolean): void => {
    npmDirtyRef.current = dirty;
    reportDirty();
  };

  const reportToolsDirty = (dirty: boolean): void => {
    toolsDirtyRef.current = dirty;
    reportDirty();
  };

  return (
    <section
      className="th-admin-section th-resource-scope-panel"
      aria-labelledby={titleId}
      aria-busy={state.view.loading || state.view.busy}
    >
      <header className="th-admin-section-head">
        <h3 id={titleId}>{scopeLabel}</h3>
        <p className="th-admin-description">{description}</p>
      </header>
      {state.view.loadError ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{t("resources.error.load")}</span>
          <button className="th-btn th-btn--ghost th-alert-action" type="button" onClick={() => void state.actions.reload()}>
            {t("resources.retry")}
          </button>
        </div>
      ) : null}
      {state.view.actionError !== null ? (
        <p className="th-alert th-alert--error" role="alert">{state.view.actionError}</p>
      ) : null}
      {state.view.notice !== null ? <p className="th-admin-notice" role="status">{state.view.notice}</p> : null}
      {!canManage ? <p className="th-admin-help">{t("resources.readOnly")}</p> : null}
      {state.view.loading && state.view.resources.skills.length + state.view.resources.extensions.length === 0 ? (
        <p className="th-admin-status" role="status">{t("resources.loading")}</p>
      ) : null}
      <ResourceKindSection
        kind="skills"
        resources={state.view.resources.skills}
        canManage={canManage}
        busy={state.view.busy}
        onToggle={state.actions.toggle}
        onRemove={state.actions.remove}
      />
      <ResourceKindSection
        kind="extensions"
        resources={state.view.resources.extensions}
        canManage={canManage}
        busy={state.view.busy}
        onToggle={state.actions.toggle}
        onRemove={state.actions.remove}
      />
      {canManage ? (
        <>
          <ResourceInstallForm
            busy={state.view.busy}
            title={installTitle}
            onInstall={state.actions.install}
            onDirtyChange={reportInstallDirty}
          />
          {personal ? (
            <NpmPluginInstallForm
              busy={state.view.busy}
              onInstall={state.actions.installNpm}
              onDirtyChange={reportNpmDirty}
            />
          ) : null}
        </>
      ) : null}
      {personal ? <ToolsSection active={active} onDirtyChange={reportToolsDirty} /> : null}
      {state.confirmDialog}
    </section>
  );
}
