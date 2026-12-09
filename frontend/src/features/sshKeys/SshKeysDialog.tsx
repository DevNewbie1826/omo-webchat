import { useCallback, useEffect, useState } from "react";
import type { FormEvent } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { ModalDialog } from "../../components/ModalDialog";
import { useT } from "../../i18n";
import type { Translate } from "../../i18n";
import { apiErrorCode } from "../../lib/api";
import { deleteSshKey, generateSshKey, importSshKey, listSshKeys } from "./sshKeys";
import type { SshKey } from "./sshKeys";
import "../../styles/providers.css";
import "../../styles/ssh-keys.css";

export interface SshKeysDialogProps {
  readonly open: boolean;
  readonly onClose: () => void;
}

type AddMode = "none" | "generate" | "import";

function sshKeyErrorMessage(error: unknown, t: Translate): string {
  switch (apiErrorCode(error)) {
    case "invalid_key":
      return t("sshKeys.error.invalidKey");
    case "passphrase_required":
      return t("sshKeys.error.passphraseRequired");
    case "passphrase_incorrect":
      return t("sshKeys.error.passphraseIncorrect");
    case "key_exists":
      return t("sshKeys.error.exists");
    case "account_not_ready":
      return t("sshKeys.error.accountNotReady");
    default:
      return t("sshKeys.error.generic");
  }
}

export function SshKeysDialog({ open, onClose }: SshKeysDialogProps) {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const [keys, setKeys] = useState<readonly SshKey[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [copied, setCopied] = useState<string | null>(null);
  const [mode, setMode] = useState<AddMode>("none");
  const [name, setName] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const titleId = "th-ssh-keys-title";

  const reload = useCallback(async (signal?: AbortSignal): Promise<void> => {
    setLoading(true);
    setLoadError(false);
    try {
      const next = await listSshKeys(signal);
      if (signal?.aborted) return;
      setKeys(next);
    } catch (loadFailure) {
      if (signal?.aborted || !(loadFailure instanceof Error)) return;
      setLoadError(true);
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [open, reload]);

  const resetForm = (): void => {
    setMode("none");
    setName("");
    setPrivateKey("");
    setPassphrase("");
  };

  const close = (): void => {
    resetForm();
    setError(null);
    setNotice(null);
    setCopied(null);
    onClose();
  };

  const run = async (action: () => Promise<string>): Promise<void> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      setNotice(await action());
      await reload();
    } catch (failure) {
      if (!(failure instanceof Error)) throw failure;
      setError(sshKeyErrorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  };

  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (busy || (mode === "import" && privateKey.trim() === "")) return;
    void run(async () => {
      const key = mode === "import"
        ? await importSshKey({ name: name.trim(), privateKey, passphrase })
        : await generateSshKey(name.trim());
      resetForm();
      return t("sshKeys.created", { name: key.name });
    });
  };

  const remove = async (key: SshKey): Promise<void> => {
    const ok = await confirm({
      title: t("sshKeys.deleteTitle", { name: key.name }),
      message: t("sshKeys.deleteMessage"),
      confirmLabel: t("sshKeys.delete"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (!ok) return;
    await run(async () => {
      await deleteSshKey(key.name);
      return t("sshKeys.deleted", { name: key.name });
    });
  };

  const copy = async (key: SshKey): Promise<void> => {
    try {
      await navigator.clipboard.writeText(key.publicKey);
      setCopied(key.name);
    } catch (failure) {
      if (!(failure instanceof Error)) throw failure;
      setError(t("sshKeys.error.copy"));
    }
  };

  return (
    <>
      <ModalDialog open={open} onClose={close} labelledBy={titleId} id="th-ssh-keys-dialog" closeLabel={t("common.close")}>
        <div className="th-providers" aria-busy={loading || busy}>
          <header className="th-providers-header">
            <h2 id={titleId}>{t("sshKeys.title")}</h2>
          </header>
          <div className="th-provider-body">
            <p className="th-provider-status-note">{t("sshKeys.intro")}</p>
            {loadError ? (
              <div className="th-alert th-alert--error" role="alert">
                <span>{t("sshKeys.loadError")}</span>
                <button className="th-btn th-btn--ghost" type="button" onClick={() => void reload()}>
                  {t("sshKeys.retry")}
                </button>
              </div>
            ) : null}
            {error !== null ? <p className="th-alert th-alert--error" role="alert">{error}</p> : null}
            {notice !== null ? <p className="th-provider-notice" role="status">{notice}</p> : null}
            <div className="th-provider-actions">
              <button
                className="th-btn th-btn--ghost"
                type="button"
                disabled={busy}
                aria-expanded={mode === "generate"}
                onClick={() => setMode(mode === "generate" ? "none" : "generate")}
              >
                {t("sshKeys.generate")}
              </button>
              <button
                className="th-btn th-btn--ghost"
                type="button"
                disabled={busy}
                aria-expanded={mode === "import"}
                onClick={() => setMode(mode === "import" ? "none" : "import")}
              >
                {t("sshKeys.import")}
              </button>
            </div>
            {mode !== "none" ? (
              <form className="th-ssh-key-form" onSubmit={submit}>
                <label className="th-field">
                  <span className="th-field-label">{t("sshKeys.name")}</span>
                  <input
                    className="th-input"
                    type="text"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder={t("sshKeys.namePlaceholder")}
                    value={name}
                    disabled={busy}
                    onChange={(event) => setName(event.currentTarget.value)}
                  />
                </label>
                {mode === "import" ? (
                  <>
                    <label className="th-field">
                      <span className="th-field-label">{t("sshKeys.privateKey")}</span>
                      <textarea
                        className="th-input th-ssh-key-private"
                        autoComplete="off"
                        spellCheck={false}
                        required
                        rows={6}
                        placeholder={t("sshKeys.privateKeyPlaceholder")}
                        value={privateKey}
                        disabled={busy}
                        onChange={(event) => setPrivateKey(event.currentTarget.value)}
                      />
                    </label>
                    <label className="th-field">
                      <span className="th-field-label">{t("sshKeys.passphrase")}</span>
                      <input
                        className="th-input"
                        type="password"
                        autoComplete="off"
                        value={passphrase}
                        disabled={busy}
                        onChange={(event) => setPassphrase(event.currentTarget.value)}
                      />
                    </label>
                    <p className="th-provider-status-note">{t("sshKeys.importNote")}</p>
                  </>
                ) : null}
                <div className="th-provider-actions">
                  <button
                    className="th-btn th-btn--primary"
                    type="submit"
                    disabled={busy || (mode === "import" && privateKey.trim() === "")}
                  >
                    {busy ? t("sshKeys.saving") : mode === "import" ? t("sshKeys.save") : t("sshKeys.create")}
                  </button>
                  <button className="th-btn th-btn--ghost" type="button" disabled={busy} onClick={resetForm}>
                    {t("common.cancel")}
                  </button>
                </div>
              </form>
            ) : null}
            {loading && keys.length === 0 ? (
              <p className="th-provider-status-note" role="status">{t("sshKeys.loading")}</p>
            ) : null}
            {!loading && !loadError && keys.length === 0 ? (
              <p className="th-provider-empty">{t("sshKeys.empty")}</p>
            ) : null}
            {keys.length > 0 ? (
              <ul className="th-provider-list">
                {keys.map((key) => (
                  <li key={key.name} className="th-provider-row th-ssh-key-row">
                    <div className="th-provider-row-identity">
                      <h3>{key.name}</h3>
                      <span className="th-provider-status">{key.type}</span>
                    </div>
                    <p className="th-ssh-key-fingerprint">
                      <span className="th-field-label">{t("sshKeys.fingerprint")}</span> <code>{key.fingerprint}</code>
                    </p>
                    <label className="th-field">
                      <span className="th-field-label">{t("sshKeys.publicKey")}</span>
                      <textarea className="th-input th-ssh-key-public" readOnly rows={3} value={key.publicKey} />
                    </label>
                    <div className="th-provider-actions">
                      <button className="th-btn th-btn--ghost" type="button" onClick={() => void copy(key)}>
                        {copied === key.name ? t("sshKeys.copied") : t("sshKeys.copy")}
                      </button>
                      <button className="th-btn th-btn--danger" type="button" disabled={busy} onClick={() => void remove(key)}>
                        {t("sshKeys.delete")}
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            ) : null}
          </div>
        </div>
      </ModalDialog>
      {confirmDialog}
    </>
  );
}
