import { apiJson, apiVoid } from "../../lib/api";
import { isRecord, optBoolean, optString, reqString } from "../../lib/chatWsParseFields";

export interface UserProvider {
  readonly id: string;
  readonly name: string;
  readonly configured: boolean;
  readonly source?: string;
  readonly sharedAvailable: boolean;
  readonly usingSharedKey: boolean;
}

export interface ProviderLoginStart {
  readonly url: string;
  readonly apiKeyEndpoint: string;
  /** The provider redirects to a loopback address on the server; the user pastes that address back. */
  readonly localCallback: boolean;
}

function parseUserProvider(value: unknown): UserProvider | null {
  if (!isRecord(value)) return null;
  const id = reqString(value, "id");
  const name = optString(value, "name");
  const rawStatus = value["status"];
  if (id === null || id.trim() === "" || name === null) return null;

  let configured = false;
  let source: string | undefined;
  if (rawStatus !== undefined && rawStatus !== null) {
    if (!isRecord(rawStatus)) return null;
    const statusConfigured = optBoolean(rawStatus, "configured");
    const statusSource = optString(rawStatus, "source");
    if (statusConfigured === null || statusSource === null) return null;
    configured = statusConfigured ?? false;
    source = statusSource;
  }

  const sharedAvailable = optBoolean(value, "sharedAvailable");
  const usingSharedKey = optBoolean(value, "usingSharedKey");
  if (sharedAvailable === null || usingSharedKey === null) return null;

  return {
    id,
    name: name ?? id,
    configured,
    ...(source === undefined ? {} : { source }),
    sharedAvailable: sharedAvailable ?? false,
    usingSharedKey: usingSharedKey ?? false,
  };
}

export async function listUserProviders(signal?: AbortSignal): Promise<readonly UserProvider[]> {
  const response = await apiJson<unknown>(
    "/api/me/providers",
    signal === undefined ? {} : { signal },
  );
  if (!isRecord(response) || !Array.isArray(response["providers"])) {
    throw new TypeError("Invalid provider list response");
  }
  const providers = response["providers"].map(parseUserProvider);
  if (providers.some((provider) => provider === null)) {
    throw new TypeError("Invalid provider list response");
  }
  return providers.filter((provider): provider is UserProvider => provider !== null);
}

export async function startUserProviderLogin(provider: string): Promise<ProviderLoginStart> {
  const response = await apiJson<unknown>(
    `/api/me/providers/${encodeURIComponent(provider)}/login`,
    { method: "POST" },
  );
  if (!isRecord(response)) throw new TypeError("Invalid provider login response");
  const url = reqString(response, "url");
  const apiKeyEndpoint = reqString(response, "apiKeyEndpoint");
  const localCallback = optBoolean(response, "localCallback");
  if (url === null || apiKeyEndpoint === null || localCallback === null) {
    throw new TypeError("Invalid provider login response");
  }
  return { url, apiKeyEndpoint, localCallback: localCallback ?? false };
}

export async function saveUserProviderKey(
  provider: string,
  key: string,
  region?: string,
): Promise<void> {
  await apiVoid(`/api/me/providers/${encodeURIComponent(provider)}/api-key`, {
    method: "POST",
    body: { key, ...(region === undefined || region === "" ? {} : { region }) },
  });
}

export async function disconnectUserProvider(provider: string): Promise<void> {
  await apiVoid(`/api/me/providers/${encodeURIComponent(provider)}`, { method: "DELETE" });
}

export async function cancelUserProviderLogin(): Promise<void> {
  await apiVoid("/api/me/provider-login/cancel", { method: "POST" });
}
