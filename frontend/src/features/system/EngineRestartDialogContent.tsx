import { useT } from "../../i18n";
import { IconAlert } from "../../components/icons";
import { assertNever } from "../../lib/assertNever";
import { EngineRestartDialogActions } from "./EngineRestartDialogActions";
import type { MultiUserRestartJob } from "./system";

export type EngineRestartPhase =
  | { readonly kind: "confirm" }
  | { readonly kind: "running" }
  | { readonly kind: "success"; readonly before: string; readonly after: string }
  | { readonly kind: "error"; readonly message: string }
  | { readonly kind: "job"; readonly jobId: string; readonly job: MultiUserRestartJob | null }
  | { readonly kind: "job-error"; readonly jobId: string; readonly job: MultiUserRestartJob | null; readonly message: string }
  | { readonly kind: "job-success"; readonly job: MultiUserRestartJob };

export interface EngineRestartDialogContentProps {
  readonly phase: EngineRestartPhase;
  readonly runningChats: number;
  readonly userNames: ReadonlyMap<string, string>;
  readonly userNamesError: string | null;
  readonly onClose: () => void;
  readonly onStart: () => void;
  readonly onRetryJob: () => void;
  readonly onRestartAgain: () => void;
}

export function EngineRestartDialogContent({
  phase,
  runningChats,
  userNames,
  userNamesError,
  onClose,
  onStart,
  onRetryJob,
  onRestartAgain,
}: EngineRestartDialogContentProps) {
  const { t } = useT();
  return (
    <div className="th-confirm">
      <h2 id="th-engine-restart-title" className="th-confirm-title">
        {t("engineRestart.title")}
      </h2>
      <RestartPhaseDetails
        phase={phase}
        runningChats={runningChats}
        userNames={userNames}
        userNamesError={userNamesError}
      />
      <EngineRestartDialogActions
        phase={phase}
        onClose={onClose}
        onStart={onStart}
        onRetryJob={onRetryJob}
        onRestartAgain={onRestartAgain}
      />
    </div>
  );
}

interface RestartPhaseDetailsProps {
  readonly phase: EngineRestartPhase;
  readonly runningChats: number;
  readonly userNames: ReadonlyMap<string, string>;
  readonly userNamesError: string | null;
}

function RestartPhaseDetails({ phase, runningChats, userNames, userNamesError }: RestartPhaseDetailsProps) {
  switch (phase.kind) {
    case "confirm":
    case "running":
    case "success":
    case "error":
      return <SingleEnginePhaseDetails phase={phase} runningChats={runningChats} />;
    case "job":
    case "job-error":
    case "job-success":
      return <MultiEnginePhaseDetails phase={phase} userNames={userNames} userNamesError={userNamesError} />;
    default:
      return assertNever(phase);
  }
}

type SingleEnginePhase = Extract<EngineRestartPhase, { readonly kind: "confirm" | "running" | "success" | "error" }>;

function SingleEnginePhaseDetails({ phase, runningChats }: {
  readonly phase: SingleEnginePhase;
  readonly runningChats: number;
}) {
  const { t } = useT();
  switch (phase.kind) {
    case "confirm":
      return (
        <>
          <p className="th-confirm-message">{t("engineRestart.description")}</p>
          {runningChats > 0 ? (
            <span className="th-alert th-alert--warning">
              <IconAlert size={15} />
              <span>{t("engineRestart.runningWarning", { count: runningChats })}</span>
            </span>
          ) : null}
        </>
      );
    case "running":
      return (
        <>
          <p className="th-confirm-message">{t("engineRestart.description")}</p>
          <p className="th-confirm-message" role="status" aria-live="polite">
            {t("engineRestart.running")}
          </p>
        </>
      );
    case "success":
      return (
        <p className="th-confirm-message" role="status" aria-live="polite">
          {t("engineRestart.success", { before: phase.before, after: phase.after })}
        </p>
      );
    case "error":
      return (
        <span className="th-alert th-alert--error" role="alert">
          <IconAlert size={15} />
          <span>{phase.message}</span>
        </span>
      );
    default:
      return assertNever(phase);
  }
}

type MultiEnginePhase = Extract<EngineRestartPhase, { readonly kind: "job" | "job-error" | "job-success" }>;

function MultiEnginePhaseDetails({ phase, userNames, userNamesError }: {
  readonly phase: MultiEnginePhase;
  readonly userNames: ReadonlyMap<string, string>;
  readonly userNamesError: string | null;
}) {
  const { t } = useT();
  switch (phase.kind) {
    case "job":
      return (
        <>
          <p className="th-confirm-message" role="status" aria-live="polite">
            {t("engineRestart.multiRunning")}
          </p>
          {phase.job !== null ? (
            <>
              <RestartJobResults job={phase.job} userNames={userNames} />
              {userNamesError !== null ? <p className="th-admin-help" role="status">{userNamesError}</p> : null}
            </>
          ) : null}
        </>
      );
    case "job-error":
      return (
        <>
          <span className="th-alert th-alert--error" role="alert">
            <IconAlert size={15} />
            <span>{phase.message}</span>
          </span>
          {phase.job !== null ? (
            <>
              <RestartJobResults job={phase.job} userNames={userNames} />
              {userNamesError !== null ? <p className="th-admin-help" role="status">{userNamesError}</p> : null}
            </>
          ) : null}
        </>
      );
    case "job-success": {
      let completionMessage: string;
      switch (phase.job.status) {
        case "running":
          completionMessage = t("engineRestart.multiRunning");
          break;
        case "completed":
          completionMessage = t("engineRestart.multiCompleted");
          break;
        case "completed_with_errors":
          completionMessage = t("engineRestart.multiCompletedWithErrors");
          break;
        default:
          completionMessage = assertNever(phase.job.status);
      }
      return (
        <>
          <p className="th-confirm-message" role="status" aria-live="polite">{completionMessage}</p>
          <RestartJobResults job={phase.job} userNames={userNames} />
          {userNamesError !== null ? <p className="th-admin-help" role="status">{userNamesError}</p> : null}
        </>
      );
    }
    default:
      return assertNever(phase);
  }
}

function RestartJobResults({
  job,
  userNames,
}: {
  readonly job: MultiUserRestartJob;
  readonly userNames: ReadonlyMap<string, string>;
}) {
  const { t } = useT();
  return (
    <ul className="th-restart-job-results" aria-label={t("engineRestart.userResults")}>
      {job.engines.map((engine, index) => {
        const name = userNames.get(engine.userId) ?? t("engineRestart.userFallback", { index: index + 1 });
        return (
          <li className="th-restart-job-result" key={engine.userId}>
            <strong>{name}</strong>
            <span>{t(`engineRestart.engineStatus.${engine.status}`)}</span>
            {engine.before !== undefined && engine.after !== undefined ? (
              <span>{t("engineRestart.engineVersions", { before: engine.before, after: engine.after })}</span>
            ) : null}
            {engine.error !== undefined ? <span className="th-restart-job-error">{engine.error}</span> : null}
          </li>
        );
      })}
    </ul>
  );
}
