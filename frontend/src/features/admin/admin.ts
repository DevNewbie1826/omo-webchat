import { ApiError, apiJson, apiRaw, apiVoid } from "../../lib/api";
import { isRecord } from "../../lib/chatWsParseFields";
import type { Translate } from "../../i18n";
import type { Team } from "../teams/teams";

export interface AdminUser {
  readonly id: string;
  readonly name: string;
  readonly email: string;
  readonly verified: boolean;
  readonly admin: boolean;
  readonly disabled: boolean;
  readonly lastLoginAt: string | null;
  readonly osAccount: string;
}

export interface AdminProject {
  readonly id: string;
  readonly name: string;
}

export const SHARED_CREDENTIAL_PROVIDERS = [
  { id: "anthropic", label: "Anthropic" },
  { id: "google", label: "Google" },
  { id: "openai", label: "OpenAI" },
  { id: "openrouter", label: "OpenRouter" },
] as const;

export type SharedCredentialProvider = typeof SHARED_CREDENTIAL_PROVIDERS[number]["id"];

export interface SharedAudience {
  readonly all: boolean;
  readonly teamIds?: readonly string[];
}

export interface SharedCredentialView {
  readonly provider: SharedCredentialProvider;
  readonly configured: boolean;
  readonly baseUrl?: string;
  readonly audience?: SharedAudience;
  readonly usage?: Readonly<Record<string, number>>;
}

export type ResourceKind = "skills" | "extensions";

export interface GlobalResource {
  readonly name: string;
  readonly scope: "global";
  readonly kind: ResourceKind;
  readonly enabled: boolean;
}

export type GlobalResourceInstall =
  | { readonly kind: "skills"; readonly source: "zip"; readonly name: string; readonly archive: File }
  | { readonly kind: ResourceKind; readonly source: "git"; readonly name: string; readonly url: string };

export interface AdminUserPatch {
  readonly admin?: boolean;
  readonly disabled?: boolean;
}

export interface AdminUserDelete {
  readonly transferTo?: Readonly<Record<string, string>>;
  readonly orphan?: boolean;
  readonly takeoverToOwners?: boolean;
}

export function adminResponseCode(error: unknown): string | null {
  if (!(error instanceof ApiError) || !isRecord(error.body)) return null;
  const code = error.body["code"];
  return typeof code === "string" ? code : null;
}

export function adminResponseIds(error: unknown, key: string): readonly string[] {
  if (!(error instanceof ApiError) || !isRecord(error.body)) return [];
  const ids = error.body[key];
  return Array.isArray(ids) ? ids.filter((id): id is string => typeof id === "string" && id !== "") : [];
}

export function adminUserError(error: unknown, t: Translate): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return t("admin.users.error.forbidden");
    if (error.status === 409) {
      switch (adminResponseCode(error)) {
        case "last_admin":
          return t("admin.users.error.lastAdmin");
        case "protected_user":
          return t("admin.users.error.protected");
        case "owns_chats":
          return t("admin.users.error.ownsChats");
      }
    }
  }
  return t("admin.users.error.generic");
}

export async function listAdminUsers(signal?: AbortSignal): Promise<readonly AdminUser[]> {
  return apiJson<readonly AdminUser[]>("/api/admin/users", signal === undefined ? {} : { signal });
}

export async function listAdminProjects(signal?: AbortSignal): Promise<readonly AdminProject[]> {
  return apiJson<readonly AdminProject[]>("/api/workspaces", signal === undefined ? {} : { signal });
}

export async function updateAdminUser(userId: string, patch: AdminUserPatch): Promise<AdminUser> {
  return apiJson<AdminUser>(`/api/admin/users/${encodeURIComponent(userId)}`, {
    method: "PATCH",
    body: patch,
  });
}

export async function deleteAdminUser(userId: string, request: AdminUserDelete): Promise<void> {
  await apiVoid(`/api/admin/users/${encodeURIComponent(userId)}`, {
    method: "DELETE",
    body: request,
  });
}

export async function listAdminTeams(signal?: AbortSignal): Promise<readonly Team[]> {
  return apiJson<readonly Team[]>("/api/teams", signal === undefined ? {} : { signal });
}

export async function getSharedCredential(
  provider: SharedCredentialProvider,
  signal?: AbortSignal,
): Promise<SharedCredentialView> {
  return apiJson<SharedCredentialView>(
    `/api/admin/shared-credentials/${encodeURIComponent(provider)}`,
    signal === undefined ? {} : { signal },
  );
}

export async function putSharedCredential(
  provider: SharedCredentialProvider,
  request: { readonly apiKey: string; readonly baseUrl: string; readonly audience: "all" | { readonly teams: readonly string[] } },
): Promise<SharedCredentialView> {
  return apiJson<SharedCredentialView>(
    `/api/admin/shared-credentials/${encodeURIComponent(provider)}`,
    { method: "PUT", body: request },
  );
}

export async function deleteSharedCredential(provider: SharedCredentialProvider): Promise<void> {
  await apiVoid(`/api/admin/shared-credentials/${encodeURIComponent(provider)}`, { method: "DELETE" });
}

export async function listGlobalResources(
  kind: ResourceKind,
  signal?: AbortSignal,
): Promise<readonly GlobalResource[]> {
  return apiJson<readonly GlobalResource[]>(
    `/api/resources/global/${kind}`,
    signal === undefined ? {} : { signal },
  );
}

export async function installGlobalResource(kind: ResourceKind, form: FormData): Promise<void> {
  await apiRaw(`/api/resources/global/${kind}`, { method: "POST", body: form });
}

export async function setGlobalResourceEnabled(
  kind: ResourceKind,
  name: string,
  enabled: boolean,
): Promise<void> {
  await apiJson(`/api/resources/global/${kind}/${encodeURIComponent(name)}`, {
    method: "PATCH",
    body: { enabled },
  });
}

export async function removeGlobalResource(kind: ResourceKind, name: string): Promise<void> {
  await apiVoid(`/api/resources/global/${kind}/${encodeURIComponent(name)}`, { method: "DELETE" });
}
