import { useId, useState } from "react";
import type { FormEvent } from "react";
import { useT } from "../../i18n";
import type { NpmPluginInstall } from "./resources";

export interface NpmPluginInstallFormProps {
  readonly busy: boolean;
  readonly onInstall: (request: NpmPluginInstall) => Promise<boolean>;
  readonly onDirtyChange: (dirty: boolean) => void;
}

export function NpmPluginInstallForm({ busy, onInstall, onDirtyChange }: NpmPluginInstallFormProps) {
  const { t } = useT();
  const [packageSpec, setPackageSpec] = useState("");
  const titleId = useId();

  const install = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    const packageName = packageSpec.trim();
    if (packageName === "" || busy) return;
    void onInstall({ package: packageName }).then((installed) => {
      if (!installed) return;
      setPackageSpec("");
      onDirtyChange(false);
    });
  };

  return (
    <section className="th-admin-resource-group th-resource-npm-form" aria-labelledby={titleId}>
      <h4 id={titleId}>{t("resources.npmInstallTitle")}</h4>
      <form className="th-admin-form" onSubmit={install}>
        <label className="th-field">
          <span className="th-field-label">{t("resources.npmPackage")}</span>
          <input
            className="th-input"
            type="text"
            autoComplete="off"
            aria-label={t("resources.npmPackage")}
            placeholder={t("resources.npmPackagePlaceholder")}
            required
            value={packageSpec}
            disabled={busy}
            onChange={(event) => {
              const next = event.currentTarget.value;
              setPackageSpec(next);
              onDirtyChange(next.trim() !== "");
            }}
          />
        </label>
        <button className="th-btn th-btn--primary" type="submit" disabled={busy || packageSpec.trim() === ""}>
          {busy ? t("admin.loading") : t("resources.npmInstall")}
        </button>
      </form>
      <p className="th-admin-help">{t("resources.npmHelp")}</p>
    </section>
  );
}
