import { useT } from "../../i18n";
import { ResourceScopePanel } from "../resources/ResourceScopePanel";

export interface GlobalResourcesPanelProps {
  readonly onDirtyChange: (dirty: boolean) => void;
}

export function GlobalResourcesPanel({ onDirtyChange }: GlobalResourcesPanelProps) {
  const { t } = useT();
  return (
    <ResourceScopePanel
      scope="global"
      scopeLabel={t("admin.resources.title")}
      canManage
      active
      onDirtyChange={onDirtyChange}
    />
  );
}
