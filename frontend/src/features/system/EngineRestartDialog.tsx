import { useEffect, useRef, useState } from "react";
import { useT } from "../../i18n";
import { ModalDialog } from "../../components/ModalDialog";
import { assertNever } from "../../lib/assertNever";
import type { AuthMode } from "../auth/auth";
import { listAdminUsers } from "../admin/admin";
import type { AdminUser } from "../admin/admin";
import { getMultiUserRestartJob, restartEngine, startMultiUserRestart } from "./system";
import type { MultiUserRestartJob } from "./system";
import { EngineRestartDialogContent } from "./EngineRestartDialogContent";
import type { EngineRestartPhase } from "./EngineRestartDialogContent";

export interface EngineRestartDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly mode?: AuthMode;
  /** Chats the sidebar currently treats as running; drives the confirm warning. */
  readonly runningChats: number;
}

const RESTART_JOB_POLL_MS = 1000;

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export function EngineRestartDialog({
  open,
  onClose,
  runningChats,
  mode = "password",
}: EngineRestartDialogProps) {
  const { t } = useT();
  const [phase, setPhase] = useState<EngineRestartPhase>({ kind: "confirm" });
  const [userNames, setUserNames] = useState<ReadonlyMap<string, string>>(new Map());
  const [userNamesError, setUserNamesError] = useState<string | null>(null);
  const inFlightRef = useRef(false);

  useEffect(() => {
    if (!open || inFlightRef.current) return;
    setPhase((current) => {
      switch (current.kind) {
        case "job":
        case "job-error":
        case "job-success":
          return current;
        case "confirm":
        case "running":
        case "success":
        case "error":
          return { kind: "confirm" };
        default:
          return assertNever(current);
      }
    });
  }, [open]);

  useEffect(() => {
    if (!open || mode !== "multi-user") return;
    const controller = new AbortController();
    setUserNamesError(null);
    void listAdminUsers(controller.signal).then((users) => {
      if (!controller.signal.aborted) {
        setUserNames(new Map(users.map((user: AdminUser) => [user.id, user.name])));
      }
    }).catch((cause: unknown) => {
      if (!controller.signal.aborted && !isAbortError(cause)) {
        setUserNamesError(t("engineRestart.usersLoadError"));
      }
    });
    return () => controller.abort();
  }, [mode, open, t]);

  useEffect(() => {
    const activeJobPhase = (() => {
      switch (phase.kind) {
        case "job":
          return phase;
        case "confirm":
        case "running":
        case "success":
        case "error":
        case "job-error":
        case "job-success":
          return null;
        default:
          return assertNever(phase);
      }
    })();
    if (activeJobPhase === null) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void getMultiUserRestartJob(activeJobPhase.jobId, controller.signal).then((job) => {
        if (controller.signal.aborted) return;
        switch (job.status) {
          case "running":
            setPhase({ kind: "job", jobId: activeJobPhase.jobId, job });
            break;
          case "completed":
          case "completed_with_errors":
            setPhase({ kind: "job-success", job });
            break;
          default:
            assertNever(job.status);
        }
      }).catch((cause: unknown) => {
        if (!controller.signal.aborted && !isAbortError(cause)) {
          setPhase({
            kind: "job-error",
            jobId: activeJobPhase.jobId,
            job: activeJobPhase.job,
            message: cause instanceof Error ? cause.message : t("engineRestart.error"),
          });
        }
      });
    }, RESTART_JOB_POLL_MS);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [phase, t]);

  const start = (): void => {
    if (inFlightRef.current) return;
    inFlightRef.current = true;
    setPhase({ kind: "running" });
    const request = (() => {
      switch (mode) {
        case "multi-user":
          return startMultiUserRestart().then((jobId) => {
            setPhase({ kind: "job", jobId, job: null });
          });
        case "password":
        case "sso-dev":
          return restartEngine().then((res) => {
            setPhase({ kind: "success", before: res.engineVersionBefore, after: res.engineVersionAfter });
          });
        default:
          return assertNever(mode);
      }
    })();
    request
      .catch((err: unknown) => {
        setPhase({ kind: "error", message: err instanceof Error ? err.message : t("engineRestart.error") });
      })
      .finally(() => {
        inFlightRef.current = false;
      });
  };

  const retryJobStatus = (): void => {
    switch (phase.kind) {
      case "job-error":
        setPhase({ kind: "job", jobId: phase.jobId, job: phase.job });
        return;
      case "confirm":
      case "running":
      case "success":
      case "error":
      case "job":
      case "job-success":
        return;
      default:
        return assertNever(phase);
    }
  };

  return (
    <ModalDialog open={open} onClose={onClose} labelledBy="th-engine-restart-title" closeLabel={t("common.close")}>
      <EngineRestartDialogContent
        phase={phase}
        runningChats={runningChats}
        userNames={userNames}
        userNamesError={userNamesError}
        onClose={onClose}
        onStart={start}
        onRetryJob={retryJobStatus}
        onRestartAgain={() => setPhase({ kind: "confirm" })}
      />
    </ModalDialog>
  );
}
