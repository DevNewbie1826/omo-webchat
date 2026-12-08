import { ModalDialog } from "./ModalDialog";
import { useT } from "../i18n";
import { useProjectSharing } from "../features/workspace/useProjectSharing";
import type { Workspace } from "../features/workspace/workspace";
import { ProjectShareContent } from "./ProjectShareContent";
import "../styles/project-share.css";

export interface ProjectShareDialogProps {
  readonly workspace: Workspace | null;
  readonly onClose: () => void;
  readonly onAccessChange?: () => void;
}

export function ProjectShareDialog({ workspace, onClose, onAccessChange }: ProjectShareDialogProps) {
  const { t } = useT();
  const sharing = useProjectSharing(workspace, t, onAccessChange);
  const open = workspace !== null;

  return (
    <ModalDialog
      open={open}
      id="th-project-share"
      onClose={onClose}
      labelledBy="th-project-share-title"
      closeLabel={t("common.close")}
      initialFocusSelector=".th-project-share-email"
    >
      {workspace !== null ? (
        <ProjectShareContent workspace={workspace} sharing={sharing} />
      ) : null}
    </ModalDialog>
  );
}
