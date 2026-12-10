import { apiJson, apiRaw, apiVoid } from "../../lib/api";
import { isRecord, optString, reqBoolean, reqString } from "../../lib/chatWsParseFields";

export type ResourceKind = "skills" | "extensions";
export type ResourceScopePath = "user" | "global" | `team:${string}`;
export type ResourceScopeName = "user" | "team" | "global";

export interface ResourceEntry {
  readonly name: string;
  readonly scope: ResourceScopeName;
  readonly scopeId?: string;
  readonly kind: ResourceKind;
  readonly enabled: boolean;
}

export type ResourceInstall =
  | { readonly kind: "skills"; readonly source: "zip"; readonly name: string; readonly archive: File }
  | { readonly kind: ResourceKind; readonly source: "git"; readonly name: string; readonly url: string };

export interface NpmPluginInstall {
  readonly package: string;
}

function parseResourceEntries(
  value: unknown,
  scope: ResourceScopePath,
  kind: ResourceKind,
): readonly ResourceEntry[] {
  const expectedScope = scope.startsWith("team:") ? "team" : scope;
  const expectedScopeId = scope.startsWith("team:") ? scope.slice("team:".length) : undefined;
  if (!Array.isArray(value)) throw new TypeError("Invalid resource list response");
  const entries = value.map((item): ResourceEntry | null => {
    if (!isRecord(item)) return null;
    const name = reqString(item, "name");
    const rawScope = reqString(item, "scope");
    const scopeId = optString(item, "scopeId");
    const rawKind = reqString(item, "kind");
    const enabled = reqBoolean(item, "enabled");
    if (
      name === null || name === "" || rawScope !== expectedScope || scopeId === null
      || rawKind !== kind || enabled === null
    ) return null;
    if (rawScope === "team") {
      if (scopeId === undefined || scopeId !== expectedScopeId) return null;
      return { name, scope: rawScope, scopeId, kind, enabled };
    }
    if (rawScope === "user" || rawScope === "global") {
      if (scopeId !== undefined) return null;
      return { name, scope: rawScope, kind, enabled };
    }
    return null;
  });
  if (entries.some((entry) => entry === null)) {
    throw new TypeError("Invalid resource list response");
  }
  return entries.filter((entry): entry is ResourceEntry => entry !== null);
}

function resourcePath(scope: ResourceScopePath, kind: ResourceKind, name?: string): string {
  const base = `/api/resources/${encodeURIComponent(scope)}/${kind}`;
  return name === undefined ? base : `${base}/${encodeURIComponent(name)}`;
}

export async function listResources(
  scope: ResourceScopePath,
  kind: ResourceKind,
  signal?: AbortSignal,
): Promise<readonly ResourceEntry[]> {
  const response = await apiJson<unknown>(
    resourcePath(scope, kind),
    signal === undefined ? {} : { signal },
  );
  return parseResourceEntries(response, scope, kind);
}

export async function installResource(
  scope: ResourceScopePath,
  kind: ResourceKind,
  form: FormData,
): Promise<void> {
  await apiRaw(resourcePath(scope, kind), { method: "POST", body: form });
}

export async function setResourceEnabled(
  scope: ResourceScopePath,
  kind: ResourceKind,
  name: string,
  enabled: boolean,
): Promise<void> {
  await apiVoid(resourcePath(scope, kind, name), {
    method: "PATCH",
    body: { enabled },
  });
}

export async function removeResource(
  scope: ResourceScopePath,
  kind: ResourceKind,
  name: string,
): Promise<void> {
  await apiVoid(resourcePath(scope, kind, name), { method: "DELETE" });
}

/** Suggests a resource name from a Git URL or archive file name; "" if none fits. */
export function suggestResourceName(source: string): string {
  const path = source.trim().replace(/[?#].*$/, "").replace(/[/\\]+$/, "");
  const base = path.split(/[/\\:]/).at(-1) ?? "";
  // Server accepts [A-Za-z0-9._-] only; stripping leading dots rules out "." and "..".
  return base
    .replace(/\.(git|zip)$/i, "")
    .replace(/[^A-Za-z0-9._-]+/g, "-")
    .replace(/^[-.]+|-+$/g, "");
}
