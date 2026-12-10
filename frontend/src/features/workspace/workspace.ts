import { ApiError, apiJson, apiResponse, apiVoid, qs } from "../../lib/api";
import { isRecord } from "../../lib/chatWsParseFields";
import { parseDagDigest, parseTaskDigest, type DagDigest, type TaskDigest } from "./activityDigest";

export type ChatProvider = "omo";
export type WorkspaceRole = "owner" | "editor" | "follower";

export interface ProviderStatus {
  readonly id: ChatProvider;
  readonly label: string;
  readonly binary: string;
  readonly available: boolean;
}

export type ProviderDiscoveryState =
  | { readonly status: "loading" }
  | { readonly status: "error" }
  | { readonly status: "loaded"; readonly providers: readonly ProviderStatus[] };

export interface Terminal {
  readonly id: string;
  readonly name: string;
  readonly provider: ChatProvider;
  readonly canDelete?: boolean;
  /** Effective user account that runs messages for this chat. */
  readonly engineOwner?: string;
  readonly engineOwnerName?: string;
}

export interface ChatSessionRef {
  readonly id: string;
  readonly name: string;
  readonly wsId: string;
  readonly cwd: string;
  readonly provider: ChatProvider;
  readonly engineOwner?: string;
  readonly engineOwnerName?: string;
  readonly role?: WorkspaceRole;
  readonly onAccessRemoved?: () => void;
  readonly followersCanReadFiles?: boolean;
  readonly onRoleChange?: (role: WorkspaceRole) => void;
}

export interface Workspace {
  readonly id: string;
  readonly name: string;
  readonly path: string;
  readonly chats: readonly Terminal[];
  /** Enabled users with effective access to this project. */
  readonly participants?: readonly WorkspaceParticipant[];
  readonly role?: WorkspaceRole;
  readonly accessRemoved?: boolean;
  readonly followersCanReadFiles?: boolean;
}

export interface WorkspaceParticipant {
  readonly id: string;
  readonly name: string;
}

/** One entry of GET /api/sessions/live: a live session plus its latest raw
 * activity payloads (`omo.task.updated` / `omo.dag.updated`, or null when the
 * session carries none). Payloads stay raw here; activityParse turns them into
 * UI state. */
export interface LiveSessionInfo {
  readonly id: string;
  readonly title: string;
  /** Main-session work, independent of process liveness and child counts. */
  readonly active?: boolean;
  readonly task: unknown;
  readonly dag: unknown;
  readonly taskOversized?: boolean;
  readonly dagOversized?: boolean;
  readonly taskDigest?: TaskDigest;
  readonly dagDigest?: DagDigest;
}

interface LiveSessionsResponse {
  readonly sessions: readonly unknown[];
}

// Tolerant of both the enriched contract and the pre-enrichment id-only
// response, so an older backend keeps the live indicator working.
function parseLiveSession(value: unknown): LiveSessionInfo | null {
  if (typeof value === "string") {
    return value.length > 0 ? { id: value, title: "", task: null, dag: null } : null;
  }
  if (!isRecord(value)) return null;
  const record = value;
  const id = record["id"];
  if (typeof id !== "string" || id.length === 0) return null;
  const title = record["title"];
  const taskDigest = parseTaskDigest(record["task_digest"]);
  const dagDigest = parseDagDigest(record["dag_digest"]);
  return {
    id,
    title: typeof title === "string" ? title : "",
    ...(typeof record["active"] === "boolean" ? { active: record["active"] } : {}),
    task: record["task"] ?? null,
    dag: record["dag"] ?? null,
    ...(record["task_oversized"] === true ? { taskOversized: true } : {}),
    ...(record["dag_oversized"] === true ? { dagOversized: true } : {}),
    ...(taskDigest !== null ? { taskDigest } : {}),
    ...(dagDigest !== null ? { dagDigest } : {}),
  };
}

/** One entry of GET /api/workspaces/{wsId}/sessions (newest first): a
 * stored chat row. Disk-scan provenance is backend metadata, never a UI row. */
export interface WorkspaceSession {
  readonly id: string;
  readonly name: string;
  readonly source: "stored";
  readonly recencyMs: number;
  readonly resumeIdentity?: string;
  /** Stored rows only: the session's stored identity file no longer exists. */
  readonly dangling?: boolean;
  /** Live rows only: the row's stored session file has not been written yet. */
  readonly preparing?: boolean;
  /** Server-side rpc-watch flag: the daemon session this chat is bound to is
   * running right now, independent of the webchat live-sessions feed (which
   * only covers sessions webchat itself subscribed to). Absent on older
   * backends; treated as not live. */
  readonly live?: boolean;
  /** Durable id of the daemon session this row is bound to, when known. */
  readonly durableSessionID?: string;
}

export interface WorkspaceSessionPage {
  readonly items: readonly WorkspaceSession[];
  readonly nextCursor: string;
}

const WORKSPACE_SESSION_PAGE_SIZE = 5;

/** Reconcile loaded snapshots without rolling back recency; ties match Go's ordinal IDs. */
export function mergeWorkspaceSessions(items: readonly WorkspaceSession[]): readonly WorkspaceSession[] {
  const rows = new Map<string, WorkspaceSession>();
  for (const item of items) {
    const previous = rows.get(item.id);
    rows.set(item.id, { ...item, recencyMs: Math.max(item.recencyMs, previous?.recencyMs ?? 0) });
  }
  return [...rows.values()].sort((a, b) => b.recencyMs - a.recencyMs || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

/** Explicit App activation only; not a transport bind or preparation request. */
export async function touchWorkspaceSession(wsId: string, chatId: string): Promise<number> {
  const response = await apiResponse(
    `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(chatId)}/touch`,
    { method: "POST" },
  );
  if (response.status === 204) return 0;
  const body: unknown = await response.json();
  if (typeof body !== "object" || body === null || !("recencyMs" in body)
    || typeof body.recencyMs !== "number" || !Number.isSafeInteger(body.recencyMs) || body.recencyMs < 0) {
    throw new ApiError(response.status, "Invalid session recency response", body);
  }
  return body.recencyMs;
}

/**
 * Fetch one recency-sorted page of a workspace's session history (stored
 * chats). Pass the previous page's nextCursor to continue; an empty
 * nextCursor means no further pages.
 */
export async function listWorkspaceSessions(
  wsId: string,
  cursor = "",
  signal?: AbortSignal,
): Promise<WorkspaceSessionPage> {
  const query = qs({ limit: String(WORKSPACE_SESSION_PAGE_SIZE), cursor: cursor || undefined });
  const page = await apiJson<{ readonly items: readonly (Omit<WorkspaceSession, "source"> & { readonly source: string })[]; readonly nextCursor: string }>(
    `/api/workspaces/${encodeURIComponent(wsId)}/sessions${query}`,
    signal ? { signal } : {},
  );
  return {
    ...page,
    // Only stored chat rows are UI rows; any other source value (legacy
    // fork-adoption provenance, disk-scan rows) is dropped at the boundary.
    items: page.items.filter((item): item is WorkspaceSession => item.source === "stored"),
  };
}

/** Resolve otherwise-unknown live IDs through the complete union independently
 * of the sidebar's expansion state and visible pagination. */
export interface WorkspaceSessionMembership {
  memberships: ReadonlyMap<string, ReadonlySet<string>>;
  /** Last-activity ms per matched session id, from the same catalog rows that
   * established membership (max of last-used and transcript mtime). */
  recency: ReadonlyMap<string, number>;
  hadFailures: boolean;
}

export async function resolveWorkspaceSessionMembership(
  workspaces: readonly Workspace[],
  sessionIds: ReadonlySet<string>,
  signal?: AbortSignal,
): Promise<WorkspaceSessionMembership> {
  const results = await Promise.allSettled(workspaces.map(async (workspace) => {
    const matches = new Set<string>();
    const recency = new Map<string, number>();
    const seenCursors = new Set<string>();
    let cursor = "";
    do {
      const page = await listWorkspaceSessions(workspace.id, cursor, signal);
      for (const item of page.items) {
        if (sessionIds.has(item.id)) {
          matches.add(item.id);
          recency.set(item.id, Math.max(recency.get(item.id) ?? 0, item.recencyMs));
        }
      }
      if (page.nextCursor === "" || seenCursors.has(page.nextCursor)) break;
      seenCursors.add(page.nextCursor);
      cursor = page.nextCursor;
    } while (matches.size < sessionIds.size);
    return [workspace.id, matches, recency] as const;
  }));
  if (signal?.aborted) throw new DOMException("Membership resolution aborted", "AbortError");
  const memberships = new Map(results.flatMap((result) =>
    result.status === "fulfilled" ? [[result.value[0], result.value[1]] as const] : []));
  const recency = new Map<string, number>();
  for (const result of results) {
    if (result.status !== "fulfilled") continue;
    for (const [id, recencyMs] of result.value[2]) {
      recency.set(id, Math.max(recency.get(id) ?? 0, recencyMs));
    }
  }
  const hadFailures = results.some((result) => result.status === "rejected");
  return { memberships, recency, hadFailures };
}

export async function listWorkspaces(): Promise<readonly Workspace[]> {
  return apiJson<readonly Workspace[]>("/api/workspaces");
}

export async function listLiveSessions(signal?: AbortSignal): Promise<readonly LiveSessionInfo[]> {
  const response = await apiJson<LiveSessionsResponse>("/api/sessions/live", signal ? { signal } : {});
  const sessions: LiveSessionInfo[] = [];
  for (const entry of response.sessions) {
    const parsed = parseLiveSession(entry);
    if (parsed !== null) sessions.push(parsed);
  }
  return sessions;
}

export async function createWorkspace(name: string, path: string, cloneUrl?: string): Promise<Workspace> {
  const body = cloneUrl ? { name, path, cloneUrl } : { name, path };
  return apiJson<Workspace>("/api/workspaces", { method: "POST", body });
}

export async function deleteWorkspace(id: string): Promise<void> {
  await apiVoid(`/api/workspaces/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function renameWorkspace(id: string, name: string): Promise<Workspace> {
  return apiJson<Workspace>(`/api/workspaces/${encodeURIComponent(id)}`, {
    method: "PATCH",
    body: { name },
  });
}

export interface ChatTakeoverResult {
  readonly id: string;
  readonly engineOwner: string;
}

export async function takeOverChat(wsId: string, chatId: string): Promise<ChatTakeoverResult> {
  const path = `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(chatId)}/takeover`;
  const result: unknown = await apiJson<unknown>(path, { method: "POST" });
  if (!isRecord(result)
    || typeof result["id"] !== "string" || result["id"].length === 0
    || typeof result["engineOwner"] !== "string" || result["engineOwner"].length === 0) {
    throw new ApiError(200, "Invalid chat takeover response", result);
  }
  return { id: result["id"], engineOwner: result["engineOwner"] };
}
