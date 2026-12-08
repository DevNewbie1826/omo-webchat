import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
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
  const [kind, setKind] = useState<ResourceKind>("skills");
  const [source, setSource] = useState<InstallSource>("git");
  const [name, setName] = useState("");
  const [gitUrl, setGitUrl] = useState("");
  const [archive, setArchive] = useState<File | null>(null);
  const archiveInput = useRef<HTMLInputElement>(null);

  const reportDirty = (nextName = name, nextGitUrl = gitUrl, nextArchive = archive): void => {
    onDirtyChange(nextName.trim() !== "" || nextGitUrl.trim() !== "" || nextArchive !== null);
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
          <label className="th-field">
            <span className="th-field-label">{t("admin.resources.gitUrl")}</span>
            <input
              className="th-input"
              type="url"
              aria-label={t("admin.resources.gitUrl")}
              required
              value={gitUrl}
              disabled={busy}
              onChange={(event) => {
                const next = event.currentTarget.value;
                setGitUrl(next);
                reportDirty(name, next, archive);
              }}
            />
          </label>
        );
      case "zip":
        return (
          <label className="th-field">
            <span className="th-field-label">{t("admin.resources.archive")}</span>
            <input
              className="th-input"
              ref={archiveInput}
              type="file"
              accept=".zip,application/zip"
              aria-label={t("admin.resources.archive")}
              required
              disabled={busy}
              onChange={(event) => {
                const next = event.currentTarget.files?.[0] ?? null;
                setArchive(next);
                reportDirty(name, gitUrl, next);
              }}
            />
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
      setGitUrl("");
      setArchive(null);
      onDirtyChange(false);
      if (archiveInput.current !== null) archiveInput.current.value = "";
    });
  };

  return (
    <section className="th-admin-resource-group th-resource-install-form" aria-labelledby={titleId}>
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
            <option value="skills">{t("admin.resources.skills")}</option>
            <option value="extensions">{t("admin.resources.plugins")}</option>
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
        <label className="th-field">
          <span className="th-field-label">{t("admin.resources.name")}</span>
          <input
            className="th-input"
            aria-label={t("admin.resources.name")}
            required
            value={name}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setName(next);
              reportDirty(next);
            }}
          />
        </label>
        {sourceInput}
        <button
          className="th-btn th-btn--primary"
          type="submit"
          disabled={busy || name.trim() === "" || !sourceReady}
        >
          {busy ? t("admin.loading") : t("admin.resources.install")}
        </button>
        <p className="th-admin-help">{t("admin.resources.sourceNote")}</p>
      </form>
    </section>
  );
}
