import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { useT } from "../../i18n";
import type { Translate } from "../../i18n";
import { ApiError, apiErrorCode } from "../../lib/api";
import { formatByteLength } from "../../lib/chatMedia";
import { TOOL_NAME_PATTERN, fetchTool, listTools, removeTool, uploadTool } from "./tools";
import type { Tool } from "./tools";

export interface ToolsSectionProps {
  readonly active: boolean;
  readonly onDirtyChange: (dirty: boolean) => void;
}

function toolErrorMessage(error: unknown, t: Translate): string {
  switch (apiErrorCode(error)) {
    case "invalid_name":
    case "invalid_tool":
      return t("tools.error.invalidName");
    case "invalid_url":
      return t("tools.error.invalidUrl");
    case "tool_too_large":
      return t("tools.error.tooLarge");
    case "fetch_failed":
      return t("tools.error.fetchFailed");
    case "upload_failed":
      return t("tools.error.uploadFailed");
    case "tool_exists":
      return t("tools.error.exists");
    case "account_not_ready":
      return t("tools.error.accountNotReady");
    default:
      // A proxy may cap the body before the server answers.
      return error instanceof ApiError && error.status === 413 ? t("tools.error.tooLarge") : t("tools.error.generic");
  }
}

export function ToolsSection({ active, onDirtyChange }: ToolsSectionProps) {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const titleId = useId();
  const [tools, setTools] = useState<readonly Tool[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [file, setFile] = useState<File | null>(null);
  const [uploadName, setUploadName] = useState("");
  const [url, setUrl] = useState("");
  const [fetchName, setFetchName] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);

  const reload = useCallback(async (signal?: AbortSignal): Promise<void> => {
    setLoadError(false);
    try {
      const next = await listTools(signal);
      if (signal?.aborted) return;
      setTools(next);
      setLoaded(true);
    } catch (failure) {
      if (signal?.aborted || !(failure instanceof Error)) return;
      setLoadError(true);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [active, reload]);

  const reportDirty = (next: { file?: File | null; uploadName?: string; url?: string; fetchName?: string }): void => {
    const values = { file, uploadName, url, fetchName, ...next };
    onDirtyChange(values.file !== null || [values.uploadName, values.url, values.fetchName].some((value) => value.trim() !== ""));
  };

  const run = async (action: () => Promise<string>): Promise<boolean> => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      setNotice(await action());
      await reload();
      return true;
    } catch (failure) {
      if (!(failure instanceof Error)) throw failure;
      setError(toolErrorMessage(failure, t));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const invalidName = (name: string): boolean => {
    if (name === "" || TOOL_NAME_PATTERN.test(name)) return false;
    setNotice(null);
    setError(t("tools.error.invalidName"));
    return true;
  };

  const submitUpload = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const name = uploadName.trim();
    if (busy || file === null || invalidName(name)) return;
    void run(async () => {
      const tool = await uploadTool(name, file);
      return t("tools.installed", { name: tool.name });
    }).then((installed) => {
      if (!installed) return;
      setFile(null);
      setUploadName("");
      if (fileInput.current !== null) fileInput.current.value = "";
      reportDirty({ file: null, uploadName: "" });
    });
  };

  const submitFetch = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const source = url.trim();
    const name = fetchName.trim();
    if (busy || source === "" || invalidName(name)) return;
    void run(async () => {
      const tool = await fetchTool(source, name);
      return t("tools.installed", { name: tool.name });
    }).then((installed) => {
      if (!installed) return;
      setUrl("");
      setFetchName("");
      reportDirty({ url: "", fetchName: "" });
    });
  };

  const remove = async (tool: Tool): Promise<void> => {
    const accepted = await confirm({
      title: t("tools.removeTitle", { name: tool.name }),
      message: t("tools.removeMessage"),
      confirmLabel: t("tools.removeConfirm"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (!accepted) return;
    await run(async () => {
      await removeTool(tool.name);
      return t("tools.removed", { name: tool.name });
    });
  };

  return (
    <section className="th-admin-resource-group th-resource-tools" aria-labelledby={titleId} aria-busy={busy}>
      <h4 id={titleId}>{t("tools.title")}</h4>
      <p className="th-admin-help">{t("tools.help")}</p>
      {loadError ? (
        <div className="th-alert th-alert--error" role="alert">
          <span>{t("tools.error.load")}</span>
          <button className="th-btn th-btn--ghost" type="button" onClick={() => void reload()}>
            {t("resources.retry")}
          </button>
        </div>
      ) : null}
      {error !== null ? <p className="th-alert th-alert--error" role="alert">{error}</p> : null}
      {notice !== null ? <p className="th-admin-notice" role="status">{notice}</p> : null}
      {loaded && tools.length === 0 ? <p className="th-admin-empty">{t("tools.empty")}</p> : null}
      {tools.length > 0 ? (
        <ul className="th-admin-resource-list">
          {tools.map((tool) => (
            <li className="th-admin-resource th-resource-row" key={tool.name}>
              <strong>{tool.name}</strong>
              <span className="th-admin-resource-status">
                {tool.symlink ? t("tools.symlink") : formatByteLength(tool.size)}
              </span>
              <div className="th-admin-actions">
                <button className="th-btn th-btn--danger" type="button" disabled={busy} onClick={() => void remove(tool)}>
                  {t("tools.removeFor", { name: tool.name })}
                </button>
              </div>
            </li>
          ))}
        </ul>
      ) : null}
      <form className="th-admin-form th-resource-tools-form" onSubmit={submitUpload}>
        <label className="th-field">
          <span className="th-field-label">{t("tools.file")}</span>
          <input
            className="th-input"
            ref={fileInput}
            type="file"
            aria-label={t("tools.file")}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.files?.[0] ?? null;
              setFile(next);
              reportDirty({ file: next });
            }}
          />
        </label>
        <label className="th-field">
          <span className="th-field-label">{t("tools.name")}</span>
          <input
            className="th-input"
            type="text"
            autoComplete="off"
            aria-label={t("tools.uploadName")}
            placeholder={file?.name ?? t("tools.namePlaceholder")}
            value={uploadName}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setUploadName(next);
              reportDirty({ uploadName: next });
            }}
          />
        </label>
        <button className="th-btn th-btn--primary" type="submit" disabled={busy || file === null}>
          {t("tools.upload")}
        </button>
      </form>
      <form className="th-admin-form th-resource-tools-form" onSubmit={submitFetch}>
        <label className="th-field">
          <span className="th-field-label">{t("tools.url")}</span>
          <input
            className="th-input"
            type="url"
            autoComplete="off"
            aria-label={t("tools.url")}
            placeholder="https://"
            required
            value={url}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setUrl(next);
              reportDirty({ url: next });
            }}
          />
        </label>
        <label className="th-field">
          <span className="th-field-label">{t("tools.name")}</span>
          <input
            className="th-input"
            type="text"
            autoComplete="off"
            aria-label={t("tools.fetchName")}
            placeholder={t("tools.namePlaceholder")}
            value={fetchName}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setFetchName(next);
              reportDirty({ fetchName: next });
            }}
          />
        </label>
        <button className="th-btn th-btn--primary" type="submit" disabled={busy || url.trim() === ""}>
          {t("tools.fetch")}
        </button>
      </form>
      <p className="th-admin-help">{t("tools.limits")}</p>
      {confirmDialog}
    </section>
  );
}
