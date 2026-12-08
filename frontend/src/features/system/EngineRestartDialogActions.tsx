import type { ReactNode } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
import type { EngineRestartPhase } from "./EngineRestartDialogContent";

export interface EngineRestartDialogActionsProps {
  readonly phase: EngineRestartPhase;
  readonly onClose: () => void;
  readonly onStart: () => void;
  readonly onRetryJob: () => void;
  readonly onRestartAgain: () => void;
}

export function EngineRestartDialogActions({
  phase,
  onClose,
  onStart,
  onRetryJob,
  onRestartAgain,
}: EngineRestartDialogActionsProps) {
  const { t } = useT();
  let closeLabel: string;
  switch (phase.kind) {
    case "success":
    case "job-success":
      closeLabel = t("common.close");
      break;
    case "confirm":
    case "running":
    case "error":
    case "job":
    case "job-error":
      closeLabel = t("wizard.cancel");
      break;
    default:
      return assertNever(phase);
  }

  let action: ReactNode = null;
  switch (phase.kind) {
    case "confirm":
      action = (
        <button type="button" className="th-btn th-btn--danger" onClick={onStart}>
          {t("engineRestart.confirm")}
        </button>
      );
      break;
    case "running":
      action = (
        <button type="button" className="th-btn th-btn--danger" disabled onClick={onStart}>
          {t("engineRestart.confirm")}
        </button>
      );
      break;
    case "error":
      action = (
        <button type="button" className="th-btn th-btn--primary" onClick={onStart}>
          {t("engineRestart.retry")}
        </button>
      );
      break;
    case "job-error":
      action = (
        <button type="button" className="th-btn th-btn--primary" onClick={onRetryJob}>
          {t("engineRestart.retryStatus")}
        </button>
      );
      break;
    case "job-success":
      action = (
        <button type="button" className="th-btn th-btn--primary" onClick={onRestartAgain}>
          {t("engineRestart.restartAgain")}
        </button>
      );
      break;
    case "success":
    case "job":
      break;
    default:
      return assertNever(phase);
  }

  return (
    <div className="th-confirm-actions">
      <button type="button" className="th-btn th-btn--ghost" onClick={onClose}>
        {closeLabel}
      </button>
      {action}
    </div>
  );
}
