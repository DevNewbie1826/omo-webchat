import { useId, useState } from "react";
import type { FormEvent } from "react";
import { useConfirm } from "../../components/ConfirmDialog";
import { useT } from "../../i18n";
import type { Team } from "../teams/teams";
import { SHARED_CREDENTIAL_PROVIDERS } from "./admin";
import type { SharedCredentialProvider, SharedCredentialView } from "./admin";

export interface SharedCredentialEditorProps {
  readonly provider: SharedCredentialProvider;
  readonly view: SharedCredentialView;
  readonly teams: readonly Team[];
  readonly busy: boolean;
  readonly actionError: string | null;
  readonly notice: string | null;
  readonly onDirtyChange: (dirty: boolean) => void;
  readonly onSave: (request: {
    readonly apiKey: string;
    readonly baseUrl: string;
    readonly audience: "all" | { readonly teams: readonly string[] };
  }) => Promise<SharedCredentialView | null>;
  readonly onRemove: () => Promise<boolean>;
}

export function SharedCredentialEditor({
  provider,
  view,
  teams,
  busy,
  actionError,
  notice,
  onDirtyChange,
  onSave,
  onRemove,
}: SharedCredentialEditorProps) {
  const { t } = useT();
  const { confirm, dialog: confirmDialog } = useConfirm(t);
  const keyHelpId = useId();
  const providerLabel = SHARED_CREDENTIAL_PROVIDERS.find(({ id }) => id === provider)?.label ?? provider;
  const initialBaseUrl = view.baseUrl ?? "";
  const initialAudienceAll = !view.configured || view.audience?.all !== false;
  const initialAudienceTeams = view.configured ? view.audience?.teamIds ?? [] : [];
  const initialAudienceTeamSet = new Set(initialAudienceTeams);
  const [draft, setDraft] = useState({
    apiKey: "",
    baseUrl: initialBaseUrl,
    audienceAll: initialAudienceAll,
    audienceTeams: initialAudienceTeams,
  });
  const updateDraft = (patch: Partial<typeof draft>): void => {
    const next = { ...draft, ...patch };
    setDraft(next);
    const teamsChanged = next.audienceTeams.length !== initialAudienceTeams.length ||
      next.audienceTeams.some((teamId) => !initialAudienceTeamSet.has(teamId));
    onDirtyChange(
      next.apiKey !== "" ||
      next.baseUrl !== initialBaseUrl ||
      next.audienceAll !== initialAudienceAll ||
      teamsChanged,
    );
  };

  const save = async (event: FormEvent<HTMLFormElement>): Promise<void> => {
    event.preventDefault();
    if (draft.apiKey.trim() === "" || draft.baseUrl.trim() === "" || (!draft.audienceAll && draft.audienceTeams.length === 0)) return;
    const saved = await onSave({
      apiKey: draft.apiKey,
      baseUrl: draft.baseUrl.trim(),
      audience: draft.audienceAll ? "all" : { teams: draft.audienceTeams },
    });
    if (saved !== null) {
      setDraft({
        apiKey: "",
        baseUrl: saved.baseUrl ?? "",
        audienceAll: saved.audience?.all ?? true,
        audienceTeams: saved.audience?.teamIds ?? [],
      });
      onDirtyChange(false);
    }
  };

  const remove = async (): Promise<void> => {
    const accepted = await confirm({
      title: t("admin.credentials.removeConfirmTitle"),
      message: t("admin.credentials.removeConfirmMessage", { provider: providerLabel }),
      confirmLabel: t("admin.credentials.remove"),
      cancelLabel: t("common.cancel"),
      danger: true,
    });
    if (!accepted) return;
    if (await onRemove()) {
      setDraft({ apiKey: "", baseUrl: "", audienceAll: true, audienceTeams: [] });
      onDirtyChange(false);
    }
  };

  return (
    <div className="th-admin-credential-detail" aria-busy={busy}>
      <SharedCredentialSummary view={view} />
      {actionError !== null ? <p className="th-alert th-alert--error" role="alert">{actionError}</p> : null}
      {notice !== null ? <p className="th-admin-notice" role="status">{notice}</p> : null}
      <form className="th-admin-form" onSubmit={(event) => void save(event)}>
        <label className="th-field">
          <span className="th-field-label">{t("admin.credentials.key")}</span>
          <input
            className="th-input"
            type="password"
            autoComplete="new-password"
            aria-label={t("admin.credentials.keyFor", { provider: providerLabel })}
            value={draft.apiKey}
            disabled={busy}
            aria-describedby={keyHelpId}
            onChange={(event) => updateDraft({ apiKey: event.currentTarget.value })}
          />
          <span className="th-field-help" id={keyHelpId}>{t("admin.credentials.keyHelp")}</span>
        </label>
        <label className="th-field">
          <span className="th-field-label">{t("admin.credentials.baseUrl")}</span>
          <input
            className="th-input th-input--mono"
            type="url"
            required
            spellCheck={false}
            value={draft.baseUrl}
            disabled={busy}
            onChange={(event) => updateDraft({ baseUrl: event.currentTarget.value })}
          />
        </label>
        <SharedCredentialAudience
          provider={provider}
          teams={teams}
          busy={busy}
          audienceAll={draft.audienceAll}
          audienceTeams={draft.audienceTeams}
          onAudienceAllChange={(audienceAll) => updateDraft({ audienceAll })}
          onAudienceTeamsChange={(audienceTeams) => updateDraft({ audienceTeams })}
        />
        <div className="th-admin-form-footer">
          {view.configured ? (
            <button
              className="th-btn th-btn--danger-outline th-admin-footer-start"
              type="button"
              disabled={busy}
              onClick={() => void remove()}
            >
              {t("admin.credentials.removeFor", { provider: providerLabel })}
            </button>
          ) : null}
          <button
            className="th-btn th-btn--primary"
            type="submit"
            disabled={busy || draft.apiKey.trim() === "" || draft.baseUrl.trim() === "" ||
              (!draft.audienceAll && draft.audienceTeams.length === 0)}
          >
            {t("admin.credentials.save", { provider: providerLabel })}
          </button>
        </div>
      </form>
      {confirmDialog}
    </div>
  );
}

function SharedCredentialSummary({ view }: { readonly view: SharedCredentialView }) {
  const { t } = useT();
  const totalUsage = Object.values(view.usage ?? {}).reduce((total, count) => total + count, 0);
  return (
    <div className="th-admin-credential-summary">
      <span className={`th-admin-badge${view.configured ? " th-admin-badge--on" : ""}`}>
        {view.configured ? t("admin.configured") : t("admin.notConfigured")}
      </span>
      {view.configured && view.baseUrl ? <span className="th-admin-mono">{view.baseUrl}</span> : null}
      {view.configured ? <span>{t("admin.credentials.usage", { count: totalUsage })}</span> : null}
      {view.configured && view.audience ? (
        <span>
          {view.audience.all
            ? t("admin.credentials.audienceAll")
            : t("admin.credentials.audienceTeams", { count: view.audience.teamIds?.length ?? 0 })}
        </span>
      ) : null}
    </div>
  );
}

interface SharedCredentialAudienceProps {
  readonly provider: SharedCredentialProvider;
  readonly teams: readonly Team[];
  readonly busy: boolean;
  readonly audienceAll: boolean;
  readonly audienceTeams: readonly string[];
  readonly onAudienceAllChange: (audienceAll: boolean) => void;
  readonly onAudienceTeamsChange: (audienceTeams: readonly string[]) => void;
}

function SharedCredentialAudience({
  provider,
  teams,
  busy,
  audienceAll,
  audienceTeams,
  onAudienceAllChange,
  onAudienceTeamsChange,
}: SharedCredentialAudienceProps) {
  const { t } = useT();
  const audienceTeamSet = new Set(audienceTeams);
  return (
    <fieldset className="th-admin-audience th-field--wide">
      <legend>{t("admin.credentials.audience")}</legend>
      <label className="th-admin-choice">
        <input
          type="radio"
          name={`audience-${provider}`}
          checked={audienceAll}
          disabled={busy}
          onChange={() => onAudienceAllChange(true)}
        />
        <span>{t("admin.credentials.audienceAll")}</span>
      </label>
      <label className="th-admin-choice">
        <input
          type="radio"
          name={`audience-${provider}`}
          checked={!audienceAll}
          disabled={busy}
          onChange={() => onAudienceAllChange(false)}
        />
        <span>{t("admin.credentials.audienceTeamsLabel")}</span>
      </label>
      {!audienceAll ? (
        <div className="th-admin-team-options">
          {teams.map((team) => (
            <label className="th-admin-choice" key={team.id}>
              <input
                type="checkbox"
                checked={audienceTeamSet.has(team.id)}
                disabled={busy}
                onChange={(event) => {
                  const checked = event.currentTarget.checked;
                  onAudienceTeamsChange(
                    checked ? [...audienceTeams, team.id] : audienceTeams.filter((id) => id !== team.id),
                  );
                }}
              />
              <span>{team.name}</span>
            </label>
          ))}
        </div>
      ) : null}
    </fieldset>
  );
}
