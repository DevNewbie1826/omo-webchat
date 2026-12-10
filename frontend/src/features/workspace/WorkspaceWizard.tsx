import { useCallback, useEffect, useRef, useState } from "react";
import { useT } from "../../i18n";
import { ApiError } from "../../lib/api";
import { isRecord } from "../../lib/chatWsParseFields";
import { ModalDialog } from "../../components/ModalDialog";
import { IconAlert } from "../../components/icons";
import { createWorkspace } from "./workspace";
import type { Workspace } from "./workspace";
import { fsBrowse } from "../terminal/terminal";
import type { FsBrowse } from "../terminal/terminal";
import { WorkspaceCloneField, isCloneUrl } from "./WorkspaceCloneField";
import { WorkspaceConfirmationStep } from "./WorkspaceConfirmationStep";
import { WorkspaceFolderPickerStep } from "./WorkspaceFolderPickerStep";
import { WorkspaceNameStep } from "./WorkspaceNameStep";
import { WorkspaceWizardHeader } from "./WorkspaceWizardHeader";

export interface WorkspaceWizardProps {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly onCreated: (ws: Workspace) => void;
  /** Offers cloning a Git repository; the server allows it only in multi-user mode. */
  readonly canClone?: boolean;
}

const cloneErrorKeys: Readonly<Record<string, string>> = {
  invalid_clone_url: "wizard.cloneUrlError",
  clone_target_not_empty: "wizard.cloneTargetError",
  clone_target_root: "wizard.cloneTargetError",
};

export function WorkspaceWizard({ open, onClose, onCreated, canClone = false }: WorkspaceWizardProps) {
  const { t } = useT();
  const [step, setStep] = useState(1);
  const [name, setName] = useState("");
  const [nameTouched, setNameTouched] = useState(false);
  const [cloneEnabled, setCloneEnabled] = useState(false);
  const [cloneUrl, setCloneUrl] = useState("");
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState("");
  const [folderChanged, setFolderChanged] = useState(false);
  const [discardPending, setDiscardPending] = useState(false);
  const picker = useFolderPicker(open, () => setFolderChanged(true));
  const creatingRef = useRef(false);
  const createGeneration = useRef(0);

  // Reset wizard state each time it opens, and invalidate a request if its
  // owner closes the dialog through any external path.
  useEffect(() => {
    if (open) {
      setStep(1);
      setName("");
      setNameTouched(false);
      setCloneEnabled(false);
      setCloneUrl("");
      setFolderChanged(false);
      setDiscardPending(false);
      creatingRef.current = false;
      setCreating(false);
      setError("");
      return;
    }
    createGeneration.current += 1;
    creatingRef.current = false;
  }, [open]);

  const finishClose = useCallback((): void => {
    createGeneration.current += 1;
    creatingRef.current = false;
    onClose();
  }, [onClose]);

  const closeWizard = useCallback((): void => {
    if (creatingRef.current) return;
    if (discardPending) {
      setDiscardPending(false);
      return;
    }
    if (name.length > 0 || step > 1 || folderChanged || cloneUrl.length > 0) {
      setDiscardPending(true);
      return;
    }
    finishClose();
  }, [cloneUrl, discardPending, finishClose, folderChanged, name, step]);

  const cloning = canClone && cloneEnabled;
  const trimmedCloneUrl = cloneUrl.trim();
  const canConfirmName = name.trim().length > 0 && (!cloning || isCloneUrl(trimmedCloneUrl));
  const nextFromName = (): void => {
    if (canConfirmName) setStep(3);
  };

  const create = async (): Promise<void> => {
    const path = picker.selected;
    if (creatingRef.current || !path) return;
    creatingRef.current = true;
    const generation = createGeneration.current;
    setCreating(true);
    setError("");
    try {
      const ws = cloning
        ? await createWorkspace(name.trim(), path, trimmedCloneUrl)
        : await createWorkspace(name.trim(), path);
      if (generation !== createGeneration.current) return;
      onCreated(ws);
      finishClose();
    } catch (err) {
      if (generation !== createGeneration.current) return;
      const responseCode = err instanceof ApiError && isRecord(err.body) ? err.body["code"] : undefined;
      const cloneErrorKey = typeof responseCode === "string" ? cloneErrorKeys[responseCode] : undefined;
      setError(responseCode === "path_overlap"
        ? t("wizard.pathOverlapError")
        : cloneErrorKey !== undefined
          ? t(cloneErrorKey)
          : `${t("wizard.createError")} ${t("wizard.createErrorNext")}`);
    } finally {
      if (generation === createGeneration.current) {
        creatingRef.current = false;
        setCreating(false);
      }
    }
  };

  const nextFromPicker = (): void => {
    if (!picker.selected) return;
    if (name.trim().length === 0) setName(basename(picker.selected));
    setStep(2);
  };
  return (
    <ModalDialog
      open={open}
      onClose={closeWizard}
      labelledBy={discardPending ? "th-wizard-discard-title" : "th-wizard-title"}
      closeLabel={t("common.close")}
    >
      {discardPending ? (
        <div className="th-confirm">
          <h2 id="th-wizard-discard-title" className="th-confirm-title">{t("wizard.discardTitle")}</h2>
          <p className="th-confirm-message">{t("wizard.discardMessage")}</p>
          <div className="th-confirm-actions">
            <button type="button" className="th-btn th-btn--ghost th-wizard-discard-cancel" onClick={() => setDiscardPending(false)}>
              {t("wizard.cancel")}
            </button>
            <button type="button" className="th-btn th-btn--danger th-wizard-discard-confirm" onClick={finishClose}>
              {t("wizard.discardConfirm")}
            </button>
          </div>
        </div>
      ) : (
        <>
      <WorkspaceWizardHeader step={step} />

      <div className="th-wizard-body">
        {error.length > 0 && (
          <div className="th-alert th-alert--error" role="alert" style={{ marginBottom: "var(--th-space-4)" }}>
            <IconAlert size={15} />
            <span>{error}</span>
          </div>
        )}

        {step === 1 && <WorkspaceFolderPickerStep picker={picker} onSelect={nextFromPicker} />}

        {step === 2 && (
          <WorkspaceNameStep
            name={name}
            nameTouched={nameTouched}
            onNameChange={setName}
            onNameTouched={() => setNameTouched(true)}
            onNext={nextFromName}
          />
        )}

        {step === 2 && canClone && (
          <WorkspaceCloneField
            enabled={cloneEnabled}
            url={cloneUrl}
            onEnabledChange={setCloneEnabled}
            onUrlChange={setCloneUrl}
            onNext={nextFromName}
          />
        )}

        {step === 3 && (
          <WorkspaceConfirmationStep name={name} path={picker.selected} cloneUrl={cloning ? trimmedCloneUrl : undefined} />
        )}
      </div>

      <div className="th-wizard-foot">
        <button type="button" className="th-btn th-btn--ghost" disabled={creating} onClick={closeWizard}>
          {t("wizard.cancel")}
        </button>
        <div className="th-wizard-foot-spacer" />
        {step > 1 && (
          <button
            type="button"
            className="th-btn th-btn--ghost"
            disabled={creating}
            onClick={() => setStep(step - 1)}
          >
            {t("wizard.back")}
          </button>
        )}
        {step === 1 && (
          <button
            type="button"
            className="th-btn th-btn--primary"
            disabled={!picker.selected}
            onClick={nextFromPicker}
          >
            {t("wizard.next")}
          </button>
        )}
        {step === 2 && (
          <button
            type="button"
            className="th-btn th-btn--primary"
            disabled={!canConfirmName}
            onClick={nextFromName}
          >
            {t("wizard.next")}
          </button>
        )}
        {step === 3 && (
          <button type="button" className="th-btn th-btn--primary" disabled={creating} onClick={create}>
            {creating ? t("wizard.creating") : t("wizard.create")}
          </button>
        )}
      </div>
        </>
      )}
    </ModalDialog>
  );
}

function basename(path: string): string {
  const trimmed = path.endsWith("/") && path.length > 1 ? path.slice(0, -1) : path;
  const idx = trimmed.lastIndexOf("/");
  return idx >= 0 ? trimmed.slice(idx + 1) : trimmed;
}

export interface FolderPickerState {
  readonly data: FsBrowse | null;
  readonly selected: string | null;
  readonly loading: boolean;
  readonly error: string;
  readonly navigate: (path: string) => void;
  readonly reload: () => void;
}

function useFolderPicker(active: boolean, onNavigate: () => void): FolderPickerState {
  const { t } = useT();
  const [data, setData] = useState<FsBrowse | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!active) {
      setData(null);
      setSelected(null);
      setError("");
      setTick(0);
      return;
    }
  }, [active]);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    setLoading(true);
    setError("");
    fsBrowse(selected ?? "")
      .then((res) => {
        if (cancelled) return;
        setData(res);
        setSelected(res.path);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : t("wizard.browseError"));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [active, selected, tick, t]);

  const navigate = useCallback((path: string) => {
    onNavigate();
    setSelected(path);
  }, [onNavigate]);
  const reload = useCallback(() => setTick((n) => n + 1), []);

  return { data, selected, loading, error, navigate, reload };
}

