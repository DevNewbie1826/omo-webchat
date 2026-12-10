import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
import { suggestResourceName } from "./resources";
import type { ResourceInstall, ResourceKind } from "./resources";

type InstallSource = "git" | "zip";

export interface ResourceInstallFormProps {
  readonly busy: boolean;
  readonly title: string;
  readonly onInstall: (request: ResourceInstall) => Promise<boolean>;
  readonly onDirtyChange: (dirty: boolean) => void;
}

function parseResourceKind(value: string): ResourceKind | null {
  switch (value) {
    case "skills":
      return "skills";
    case "extensions":
      return "extensions";
    default:
      return null;
  }
}

function parseInstallSource(value: string): InstallSource | null {
  switch (value) {
    case "git":
      return "git";
    case "zip":
      return "zip";
    default:
      return null;
  }
}

export function ResourceInstallForm({ busy, title, onInstall, onDirtyChange }: ResourceInstallFormProps) {
  const { t } = useT();
  const titleId = useId();
  const sourceHelpId = useId();
  const nameHelpId = useId();
  const [kind, setKind] = useState<ResourceKind>("skills");
  const [source, setSource] = useState<InstallSource>("git");
  const [name, setName] = useState("");
  // Name follows the source until the user types one.
  const [nameFollowsSource, setNameFollowsSource] = useState(true);
  const [gitUrl, setGitUrl] = useState("");
  const [archive, setArchive] = useState<File | null>(null);
  const archiveInput = useRef<HTMLInputElement>(null);

  const reportDirty = (nextName = name, nextGitUrl = gitUrl, nextArchive = archive): void => {
    onDirtyChange(nextName.trim() !== "" || nextGitUrl.trim() !== "" || nextArchive !== null);
  };

  const followSource = (sourceName: string): string => {
    if (!nameFollowsSource) return name;
    const suggested = suggestResourceName(sourceName);
    setName(suggested);
    return suggested;
  };

  const changeKind = (next: ResourceKind): void => {
    setKind(next);
    switch (next) {
      case "skills":
        return;
      case "extensions":
        switch (source) {
          case "git":
            return;
          case "zip":
            setSource("git");
            return;
          default:
            return assertNever(source);
        }
      default:
        return assertNever(next);
    }
  };

  const sourceInput = (() => {
    switch (source) {
      case "git":
        return (
          <label className="th-field th-field--wide">
            <span className="th-field-label">{t("admin.resources.gitUrl")}</span>
            {/* Text, not url: personal installs accept scp-style git@host:repo. */}
            <input
              className="th-input th-input--mono"
              type="text"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              aria-label={t("admin.resources.gitUrl")}
              aria-describedby={sourceHelpId}
              placeholder={t("admin.resources.gitUrlPlaceholder")}
              required
              value={gitUrl}
              disabled={busy}
              onChange={(event) => {
                const next = event.currentTarget.value;
                setGitUrl(next);
                reportDirty(followSource(next), next, archive);
              }}
            />
            <span className="th-field-help" id={sourceHelpId}>{t("admin.resources.sourceNote")}</span>
          </label>
        );
      case "zip":
        return (
          <label className="th-field th-field--wide">
            <span className="th-field-label">{t("admin.resources.archive")}</span>
            <input
              className="th-input"
              ref={archiveInput}
              type="file"
              accept=".zip,application/zip"
              aria-label={t("admin.resources.archive")}
              aria-describedby={sourceHelpId}
              required
              disabled={busy}
              onChange={(event) => {
                const next = event.currentTarget.files?.[0] ?? null;
                setArchive(next);
                reportDirty(followSource(next?.name ?? ""), gitUrl, next);
              }}
            />
            <span className="th-field-help" id={sourceHelpId}>{t("admin.resources.sourceNote")}</span>
          </label>
        );
      default:
        return assertNever(source);
    }
  })();

  const zipOption = (() => {
    switch (kind) {
      case "skills":
        return <option value="zip">{t("admin.resources.source.zip")}</option>;
      case "extensions":
        return null;
      default:
        return assertNever(kind);
    }
  })();

  const sourceReady = (() => {
    switch (source) {
      case "git":
        return gitUrl.trim() !== "";
      case "zip":
        switch (kind) {
          case "skills":
            return archive !== null;
          case "extensions":
            return false;
          default:
            return assertNever(kind);
        }
      default:
        return assertNever(source);
    }
  })();

  const install = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const resourceName = name.trim();
    if (resourceName === "") return;
    let request: ResourceInstall | null = null;
    switch (source) {
      case "git":
        if (gitUrl.trim() !== "") request = { kind, source, name: resourceName, url: gitUrl.trim() };
        break;
      case "zip":
        switch (kind) {
          case "skills":
            if (archive !== null) request = { kind, source, name: resourceName, archive };
            break;
          case "extensions":
            request = null;
            break;
          default:
            assertNever(kind);
        }
        break;
      default:
        assertNever(source);
    }
    if (request === null) return;
    void onInstall(request).then((installed) => {
      if (!installed) return;
      setName("");
      setNameFollowsSource(true);
      setGitUrl("");
      setArchive(null);
      onDirtyChange(false);
      if (archiveInput.current !== null) archiveInput.current.value = "";
    });
  };

  return (
    <section className="th-admin-resource-group th-admin-card th-resource-install-form" aria-labelledby={titleId}>
      <h4 id={titleId}>{title}</h4>
      <form className="th-admin-form" onSubmit={install}>
        <label className="th-field">
          <span className="th-field-label">{t("admin.resources.type")}</span>
          <select
            className="th-input th-resource-kind-select"
            aria-label={t("admin.resources.type")}
            value={kind}
            disabled={busy}
            onChange={(event) => {
              const next = parseResourceKind(event.currentTarget.value);
              if (next !== null) changeKind(next);
            }}
          >
            <option value="skills">{t("admin.resources.skill")}</option>
            <option value="extensions">{t("admin.resources.plugin")}</option>
          </select>
        </label>
        <label className="th-field">
          <span className="th-field-label">{t("admin.resources.installSource")}</span>
          <select
            className="th-input th-resource-source-select"
            aria-label={t("admin.resources.installSource")}
            value={source}
            disabled={busy}
            onChange={(event) => {
              const next = parseInstallSource(event.currentTarget.value);
              if (next !== null) setSource(next);
            }}
          >
            <option value="git">{t("admin.resources.source.git")}</option>
            {zipOption}
          </select>
        </label>
        {sourceInput}
        <label className="th-field th-field--wide">
          <span className="th-field-label">{t("admin.resources.name")}</span>
          <input
            className="th-input th-input--mono"
            autoComplete="off"
            spellCheck={false}
            aria-label={t("admin.resources.name")}
            aria-describedby={nameHelpId}
            required
            value={name}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setName(next);
              setNameFollowsSource(next.trim() === "");
              reportDirty(next);
            }}
          />
          <span className="th-field-help" id={nameHelpId}>{t("admin.resources.nameHelp")}</span>
        </label>
        <div className="th-admin-form-footer">
          <button
            className="th-btn th-btn--primary"
            type="submit"
            disabled={busy || name.trim() === "" || !sourceReady}
          >
            {busy ? t("admin.resources.installing") : t("admin.resources.install")}
          </button>
        </div>
      </form>
    </section>
  );
}
