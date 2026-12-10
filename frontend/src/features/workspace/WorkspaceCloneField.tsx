import { IconAlert } from "../../components/icons";
import { useT } from "../../i18n";

// Mirrors the server's accepted shapes loosely; privproto.ValidateCloneURL decides.
const cloneUrlPattern = /^(?:https:\/\/|ssh:\/\/|[A-Za-z0-9._-]+@[^\s:/]+:)\S+$/;

export function isCloneUrl(value: string): boolean {
  return cloneUrlPattern.test(value.trim());
}

interface WorkspaceCloneFieldProps {
  readonly enabled: boolean;
  readonly url: string;
  readonly onEnabledChange: (enabled: boolean) => void;
  readonly onUrlChange: (url: string) => void;
  readonly onNext: () => void;
}

export function WorkspaceCloneField({ enabled, url, onEnabledChange, onUrlChange, onNext }: WorkspaceCloneFieldProps) {
  const { t } = useT();
  const invalid = url.trim().length > 0 && !isCloneUrl(url);

  return (
    <div className="th-wizard-clone">
      <label className="th-wizard-clone-toggle">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(ev) => onEnabledChange(ev.currentTarget.checked)}
        />
        <span>{t("wizard.cloneToggle")}</span>
      </label>
      {enabled && (
        <div className="th-field">
          <label className="th-field-label" htmlFor="th-ws-clone-url">
            {t("wizard.cloneUrlLabel")}
          </label>
          <input
            id="th-ws-clone-url"
            className="th-input th-input--mono"
            value={url}
            placeholder={t("wizard.cloneUrlPlaceholder")}
            spellCheck={false}
            autoCapitalize="off"
            autoComplete="off"
            aria-describedby="th-ws-clone-hint"
            aria-invalid={invalid}
            onChange={(ev) => onUrlChange(ev.target.value)}
            onKeyDown={(ev) => {
              if (ev.key === "Enter") onNext();
            }}
          />
          <span id="th-ws-clone-hint" className="th-wizard-clone-hint">{t("wizard.cloneUrlHint")}</span>
          {invalid && (
            <span className="th-alert th-alert--warning" role="alert">
              <IconAlert size={14} />
              <span>{t("wizard.cloneUrlInvalid")}</span>
            </span>
          )}
        </div>
      )}
    </div>
  );
}
