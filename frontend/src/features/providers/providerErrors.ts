import type { Translate } from "../../i18n";
import { ApiError } from "../../lib/api";
import { isRecord } from "../../lib/chatWsParseFields";

export function providerErrorCode(error: unknown): string | null {
  if (!(error instanceof ApiError) || !isRecord(error.body)) return null;
  const code = error.body["code"];
  return typeof code === "string" ? code : null;
}

export function providerErrorMessage(error: unknown, t: Translate): string {
  if (error instanceof ApiError && error.status === 403) return t("providers.error.forbidden");
  switch (providerErrorCode(error)) {
    case "login_in_progress":
      return t("providers.loginInProgress");
    case "login_unsupported_remote":
      return t("providers.loginUnsupportedRemote");
    default:
      return t("providers.error.generic");
  }
}

export function providerLoginURL(value: string): string | null {
  try {
    const url = new URL(value);
    return url.protocol === "https:" || url.protocol === "http:" ? url.toString() : null;
  } catch (error) {
    if (error instanceof TypeError) return null;
    throw error;
  }
}
