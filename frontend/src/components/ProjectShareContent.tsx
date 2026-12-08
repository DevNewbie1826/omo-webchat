import { useT } from "../i18n";
import type { Workspace } from "../features/workspace/workspace";
import type { ProjectSharingState } from "../features/workspace/useProjectSharing";
import { ProjectShareAccess } from "./ProjectShareAccess";
import { ProjectSharePeople } from "./ProjectSharePeople";

interface ProjectShareContentProps {
  readonly workspace: Workspace;
  readonly sharing: ProjectSharingState;
}

export function ProjectShareContent({ workspace, sharing }: ProjectShareContentProps) {
  const { t } = useT();

  return (
    <div className="th-project-share">
      <header className="th-project-share-header">
        <h2 id="th-project-share-title">{t("projects.share.title", { name: workspace.name })}</h2>
        <p>{t("projects.share.warning")}</p>
      </header>
      <div className="th-project-share-body">
        {sharing.error !== null ? (
          <p className="th-alert th-alert--error" role="alert">{sharing.error}</p>
        ) : null}
        {sharing.notice !== null ? (
          <p className="th-project-share-notice" role="status">{sharing.notice}</p>
        ) : null}
        {sharing.loading ? (
          <p className="th-project-share-loading" role="status">{t("projects.share.loading")}</p>
        ) : (
          <>
            <ProjectSharePeople workspace={workspace} sharing={sharing} />
            <ProjectShareAccess workspace={workspace} sharing={sharing} />
          </>
        )}
      </div>
    </div>
  );
}
