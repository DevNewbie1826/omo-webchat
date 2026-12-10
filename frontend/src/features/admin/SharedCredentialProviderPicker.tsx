import { useId } from "react";
import { useT } from "../../i18n";
import { SHARED_CREDENTIAL_PROVIDERS } from "./admin";
import type { SharedCredentialProvider, SharedCredentialView } from "./admin";

export interface SharedCredentialProviderPickerProps {
  readonly views: Partial<Record<SharedCredentialProvider, SharedCredentialView>>;
  readonly selected: SharedCredentialProvider;
  readonly disabled: boolean;
  readonly onSelect: (provider: SharedCredentialProvider) => void;
}

export function SharedCredentialProviderPicker({
  views,
  selected,
  disabled,
  onSelect,
}: SharedCredentialProviderPickerProps) {
  const { t } = useT();
  const statusId = useId();
  return (
    <div className="th-admin-provider-list" role="group" aria-label={t("admin.credentials.providers")}>
      {SHARED_CREDENTIAL_PROVIDERS.map((provider) => {
        const configured = views[provider.id]?.configured === true;
        return (
          <div className="th-admin-provider-choice" key={provider.id}>
            <button
              className="th-btn th-btn--ghost"
              type="button"
              aria-pressed={selected === provider.id}
              aria-describedby={`${statusId}-${provider.id}`}
              disabled={disabled}
              onClick={() => onSelect(provider.id)}
            >
              {provider.label}
            </button>
            <span
              className={`th-admin-badge${configured ? " th-admin-badge--on" : ""}`}
              id={`${statusId}-${provider.id}`}
            >
              {configured ? t("admin.configured") : t("admin.notConfigured")}
            </span>
          </div>
        );
      })}
    </div>
  );
}
