import type { FormEvent } from "react";
import { useT } from "../../i18n";
import { assertNever } from "../../lib/assertNever";
import type { ProviderPromptFrame } from "../../lib/contract/types_gen";

export interface ProviderPromptProps {
  readonly prompt: ProviderPromptFrame;
  readonly value: string;
  readonly busy: boolean;
  readonly socketReady: boolean;
  readonly onChange: (value: string) => void;
  readonly onSubmit: () => void;
  readonly onCancel: () => void;
}

export function ProviderPrompt({
  prompt,
  value,
  busy,
  socketReady,
  onChange,
  onSubmit,
  onCancel,
}: ProviderPromptProps) {
  const { t } = useT();
  const hasChoices = prompt.kind !== "select" || (prompt.options?.length ?? 0) > 0;
  const answerControl = (() => {
    switch (prompt.kind) {
      case "select":
        return hasChoices ? (
          <label className="th-field">
            <span className="th-field-label">{t("providers.prompt.answer")}</span>
            <select
              className="th-input"
              aria-label={t("providers.prompt.answer")}
              value={value}
              disabled={busy || !socketReady}
              required
              onChange={(event) => onChange(event.currentTarget.value)}
            >
              {prompt.options?.map((option) => <option key={option} value={option}>{option}</option>)}
            </select>
          </label>
        ) : <p className="th-provider-error">{t("providers.prompt.noOptions")}</p>;
      case "text":
      case "manual_code":
      case "secret":
        return (
          <label className="th-field">
            <span className="th-field-label">{t("providers.prompt.answer")}</span>
            <input
              className="th-input"
              aria-label={t("providers.prompt.answer")}
              type={prompt.kind === "secret" ? "password" : "text"}
              autoComplete="off"
              required
              value={value}
              disabled={busy || !socketReady}
              onChange={(event) => onChange(event.currentTarget.value)}
            />
          </label>
        );
      default:
        return assertNever(prompt.kind);
    }
  })();

  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (value.trim() !== "" && socketReady && !busy && hasChoices) onSubmit();
  };

  return (
    <section className="th-provider-prompt" aria-labelledby="th-provider-prompt-title">
      <h3 id="th-provider-prompt-title">{t("providers.prompt.title")}</h3>
      <p className="th-provider-prompt-message">{prompt.message}</p>
      <form onSubmit={submit}>
        {answerControl}
        <div className="th-provider-actions">
          <button
            className="th-btn th-btn--primary"
            type="submit"
            disabled={busy || !socketReady || value.trim() === "" || !hasChoices}
          >
            {t("providers.prompt.submit")}
          </button>
          <button className="th-btn th-btn--ghost" type="button" disabled={busy} onClick={onCancel}>
            {t("providers.cancelLogin")}
          </button>
        </div>
      </form>
    </section>
  );
}
