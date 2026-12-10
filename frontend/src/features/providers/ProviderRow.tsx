import type { FormEvent } from "react";
import { useT } from "../../i18n";
import type { UserProvider } from "./providers";

export interface ProviderRowProps {
  readonly provider: UserProvider;
  readonly busy: boolean;
  readonly loginBusy: boolean;
  readonly socketReady: boolean;
  readonly activeLogin: boolean;
  readonly keyOpen: boolean;
  readonly apiKey: string;
  readonly region: string;
  readonly onConnect: () => void;
  readonly onOpenKey: () => void;
  readonly onChangeKey: (value: string) => void;
  readonly onChangeRegion: (value: string) => void;
  readonly onSaveKey: () => void;
  readonly onCancelKey: () => void;
  readonly onDisconnect: () => void;
  readonly onCancelLogin: () => void;
}

export function ProviderRow({
  provider,
  busy,
  loginBusy,
  socketReady,
  activeLogin,
  keyOpen,
  apiKey,
  region,
  onConnect,
  onOpenKey,
  onChangeKey,
  onChangeRegion,
  onSaveKey,
  onCancelKey,
  onDisconnect,
  onCancelLogin,
}: ProviderRowProps) {
  const { t } = useT();
  const connectionStateClass = provider.configured
    ? "th-provider-status--connected"
    : "th-provider-status--not-configured";
  const sharedStateClass = provider.usingSharedKey
    ? "th-provider-shared--using"
    : "th-provider-shared--available";
  const saveKey = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (apiKey.trim() !== "" && !busy) onSaveKey();
  };

  return (
    <li className="th-provider-row" aria-busy={busy || loginBusy}>
      <div className="th-provider-row-heading">
        <div className="th-provider-row-identity">
          <h3>{provider.name}</h3>
          <span className={`th-provider-status ${connectionStateClass}`}>
            {provider.configured ? t("providers.connected") : t("providers.notConfigured")}
          </span>
        </div>
        {provider.usingSharedKey ? (
          <span className={`th-provider-shared ${sharedStateClass}`}>{t("providers.shared.using")}</span>
        ) : provider.sharedAvailable ? (
          <span className={`th-provider-shared ${sharedStateClass}`}>{t("providers.shared.available")}</span>
        ) : null}
      </div>
      <div className="th-provider-actions">
        {activeLogin ? (
          <button className="th-btn th-btn--ghost" type="button" disabled={busy} onClick={onCancelLogin}>
            {t("providers.cancelLogin")}
          </button>
        ) : null}
        {provider.supportsOAuth ? (
          <button
            className="th-btn th-btn--ghost"
            type="button"
            disabled={busy || loginBusy || !socketReady}
            onClick={onConnect}
          >
            {t("providers.connect")}
          </button>
        ) : null}
        {provider.supportsApiKey ? (
          <button
            className="th-btn th-btn--ghost"
            type="button"
            disabled={busy || loginBusy}
            aria-expanded={keyOpen}
            onClick={onOpenKey}
          >
            {t("providers.addKey")}
          </button>
        ) : null}
        {provider.configured && !provider.usingSharedKey ? (
          <button
            className="th-btn th-btn--danger"
            type="button"
            disabled={busy || loginBusy}
            onClick={onDisconnect}
          >
            {t("providers.disconnect")}
          </button>
        ) : null}
      </div>
      {keyOpen && provider.supportsApiKey ? (
        <form className="th-provider-key-form" onSubmit={saveKey}>
          <label className="th-field">
            <span className="th-field-label">{t("providers.apiKey")}</span>
            <input
              className="th-input"
              type="password"
              autoComplete="new-password"
              aria-label={t("providers.apiKey")}
              placeholder={t("providers.apiKeyPlaceholder")}
              required
              value={apiKey}
              disabled={busy}
              onChange={(event) => onChangeKey(event.currentTarget.value)}
            />
          </label>
          <label className="th-field">
            <span className="th-field-label">{t("providers.region")}</span>
            <input
              className="th-input"
              type="text"
              autoComplete="off"
              aria-label={t("providers.region")}
              placeholder={t("providers.regionPlaceholder")}
              value={region}
              disabled={busy}
              onChange={(event) => onChangeRegion(event.currentTarget.value)}
            />
          </label>
          <div className="th-provider-actions">
            <button className="th-btn th-btn--primary" type="submit" disabled={busy || apiKey.trim() === ""}>
              {busy ? t("providers.savingKey") : t("providers.saveKey")}
            </button>
            <button className="th-btn th-btn--ghost" type="button" disabled={busy} onClick={onCancelKey}>
              {t("common.cancel")}
            </button>
          </div>
        </form>
      ) : null}
    </li>
  );
}
