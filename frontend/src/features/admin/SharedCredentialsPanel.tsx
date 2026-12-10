import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { ApiError } from "../../lib/api";
import { useT } from "../../i18n";
import type { Team } from "../teams/teams";
import {
  deleteSharedCredential,
  getSharedCredential,
  listAdminTeams,
  putSharedCredential,
  SHARED_CREDENTIAL_PROVIDERS,
} from "./admin";
import type { SharedCredentialProvider, SharedCredentialView } from "./admin";
import { SharedCredentialEditor } from "./SharedCredentialEditor";
import { SharedCredentialProviderPicker } from "./SharedCredentialProviderPicker";

function credentialError(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError && error.status === 403) return t("admin.error.forbidden");
  if (error instanceof ApiError && error.status === 400) return t("admin.credentials.error.invalid");
  return t("admin.credentials.error.generic");
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export interface SharedCredentialsPanelProps {
  readonly onDirtyChange: (dirty: boolean) => void;
}

export function SharedCredentialsPanel({ onDirtyChange }: SharedCredentialsPanelProps) {
  const { t } = useT();
  const { confirm, dialog: discardDialog } = useConfirm(t);
  const [views, setViews] = useState<Partial<Record<SharedCredentialProvider, SharedCredentialView>>>({});
  const [teams, setTeams] = useState<readonly Team[]>([]);
  const [selectedProvider, setSelectedProvider] = useState<SharedCredentialProvider>("anthropic");
  const editorDirty = useRef(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const reload = useCallback(async (signal?: AbortSignal): Promise<void> => {
    setLoading(true);
    setLoadError(null);
    try {
      const [nextViews, nextTeams] = await Promise.all([
        Promise.all(SHARED_CREDENTIAL_PROVIDERS.map(({ id }) => getSharedCredential(id, signal))),
        listAdminTeams(signal),
      ]);
      if (signal?.aborted) return;
      setViews(Object.fromEntries(nextViews.map((view) => [view.provider, view])));
      setTeams(nextTeams);
    } catch (cause) {
      if (!signal?.aborted && !isAbortError(cause)) setLoadError(credentialError(cause, t));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);

  const save = useCallback(async (
    request: {
      readonly apiKey: string;
      readonly baseUrl: string;
      readonly audience: "all" | { readonly teams: readonly string[] };
    },
  ): Promise<SharedCredentialView | null> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      const saved = await putSharedCredential(selectedProvider, request);
      setViews((current) => ({ ...current, [selectedProvider]: saved }));
      setNotice(t("admin.credentials.saved", {
        provider: SHARED_CREDENTIAL_PROVIDERS.find(({ id }) => id === selectedProvider)?.label ?? selectedProvider,
      }));
      return saved;
    } catch (cause) {
      setActionError(credentialError(cause, t));
      return null;
    } finally {
      setBusy(false);
    }
  }, [selectedProvider, t]);

  const remove = useCallback(async (): Promise<boolean> => {
    setBusy(true);
    setActionError(null);
    setNotice(null);
    try {
      await deleteSharedCredential(selectedProvider);
      setViews((current) => ({
        ...current,
        [selectedProvider]: { provider: selectedProvider, configured: false },
      }));
      setNotice(t("admin.credentials.removed", {
        provider: SHARED_CREDENTIAL_PROVIDERS.find(({ id }) => id === selectedProvider)?.label ?? selectedProvider,
      }));
      return true;
    } catch (cause) {
      setActionError(credentialError(cause, t));
      return false;
    } finally {
      setBusy(false);
    }
  }, [selectedProvider, t]);

  const selectProvider = async (provider: SharedCredentialProvider): Promise<void> => {
    if (provider === selectedProvider) return;
    if (editorDirty.current) {
      const currentProvider = SHARED_CREDENTIAL_PROVIDERS.find(({ id }) => id === selectedProvider)?.label ?? selectedProvider;
      const accepted = await confirm({
        title: t("admin.drafts.discardTitle"),
        message: t("admin.drafts.switchProviderMessage", { provider: currentProvider }),
        confirmLabel: t("admin.drafts.discardConfirm"),
        cancelLabel: t("common.cancel"),
        danger: true,
      });
      if (!accepted) return;
    }
    editorDirty.current = false;
    onDirtyChange(false);
    setSelectedProvider(provider);
  };

  const view = views[selectedProvider];

  return (
    <section className="th-admin-section" aria-labelledby="th-admin-credentials-title" aria-busy={loading || busy}>
      <header className="th-admin-section-head">
        <h3 id="th-admin-credentials-title">{t("admin.credentials.title")}</h3>
        <p className="th-admin-description">{t("admin.credentials.description")}</p>
      </header>
      {loadError !== null ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{loadError}</span>
          <button className="th-btn th-btn--ghost th-alert-action" type="button" onClick={() => void reload()}>
            {t("admin.retry")}
          </button>
        </div>
      ) : null}
      <SharedCredentialProviderPicker
        views={views}
        selected={selectedProvider}
        disabled={busy}
        onSelect={(provider) => { void selectProvider(provider); }}
      />
      {loading && view === undefined ? (
        <p className="th-admin-status" role="status">{t("admin.loading")}</p>
      ) : null}
      {view !== undefined ? (
        <SharedCredentialEditor
          key={selectedProvider}
          provider={selectedProvider}
          view={view}
          teams={teams}
          busy={busy}
          actionError={actionError}
          notice={notice}
          onDirtyChange={(dirty) => {
            editorDirty.current = dirty;
            onDirtyChange(dirty);
          }}
          onSave={save}
          onRemove={remove}
        />
      ) : null}
      {discardDialog}
    </section>
  );
}
