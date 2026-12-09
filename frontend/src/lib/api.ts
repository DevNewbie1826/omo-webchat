import { isRecord } from "./chatWsParseFields";

export class ApiError extends Error {
  readonly status: number;
  readonly body: unknown;

  constructor(status: number, message: string, body?: unknown) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

/** The machine-readable `code` field of an API error body, when the server sent one. */
export function apiErrorCode(error: unknown): string | null {
  if (!(error instanceof ApiError) || !isRecord(error.body)) return null;
  const code = error.body["code"];
  return typeof code === "string" ? code : null;
}

async function parseError(res: Response): Promise<ApiError> {
  let message = `${res.status} ${res.statusText}`;
  let body: unknown;
  try {
    body = await res.json();
    if (
      typeof body === "object" &&
      body !== null &&
      "error" in body &&
      typeof body.error === "string" &&
      body.error.length > 0
    ) {
      message = body.error;
    }
  } catch {
    /* non-JSON error body — keep status line */
  }
  return new ApiError(res.status, message, body);
}

// Fired whenever any API call is answered with 401 (expired session). App.tsx
// registers the redirect-to-login callback at mount.
let onUnauthorized: (() => void) | undefined;

/** Register the callback invoked on any 401 REST response; undefined clears it. */
export function setUnauthorizedHandler(fn: (() => void) | undefined): void {
  onUnauthorized = fn;
}

/** Fire the registered handler directly (e.g. a confirmed-expired websocket probe). */
export function notifyUnauthorized(): void {
  onUnauthorized?.();
}

export interface RequestOptions {
  readonly method?: string;
  readonly body?: unknown;
  readonly signal?: AbortSignal;
}

function buildInit(options: RequestOptions): RequestInit {
  const init: RequestInit = { method: options.method ?? "GET", credentials: "same-origin" };
  if (options.body !== undefined) {
    init.headers = { "Content-Type": "application/json" };
    init.body = JSON.stringify(options.body);
  }
  if (options.signal) init.signal = options.signal;
  return init;
}

/** Turn a failed response into a thrown ApiError, dispatching 401 first. */
async function throwRequestError(res: Response): Promise<never> {
  if (res.status === 401) onUnauthorized?.();
  throw await parseError(res);
}

export async function apiResponse(path: string, options: RequestOptions = {}): Promise<Response> {
  const res = await fetch(path, buildInit(options));
  if (!res.ok) await throwRequestError(res);
  return res;
}

export async function apiJson<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const res = await apiResponse(path, options);
  return JSON.parse(await res.text());
}

export async function apiVoid(path: string, options: RequestOptions = {}): Promise<void> {
  await apiResponse(path, options);
}

export async function apiDownload(path: string, filename: string): Promise<void> {
  const res = await apiResponse(path);
  const objectUrl = URL.createObjectURL(await res.blob());
  const link = document.createElement("a");
  link.href = objectUrl;
  link.download = filename;
  link.hidden = true;
  document.body.appendChild(link);
  try {
    link.click();
  } finally {
    link.remove();
    URL.revokeObjectURL(objectUrl);
  }
}

export async function apiRaw(
  path: string,
  options: RequestOptions & { readonly body: BodyInit },
): Promise<Response> {
  const init: RequestInit = {
    method: options.method ?? "POST",
    body: options.body,
    credentials: "same-origin",
  };
  if (options.signal) init.signal = options.signal;
  const res = await fetch(path, init);
  if (!res.ok) await throwRequestError(res);
  return res;
}

export function qs(params: Readonly<Record<string, string | undefined>>): string {
  const usp = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) usp.set(key, value);
  }
  const s = usp.toString();
  return s.length > 0 ? `?${s}` : "";
}

export type OlderHistoryResult =
  | { readonly kind: "page"; readonly sessionId: string; readonly entries: unknown[]; readonly historyComplete: boolean }
  | { readonly kind: "stale" }
  | { readonly kind: "gone" }
  | { readonly kind: "busy" }
  | { readonly kind: "error"; readonly status?: number }
  | { readonly kind: "aborted" };

export async function fetchOlderHistory(
  wsId: string,
  chatId: string,
  params: { readonly session: string; readonly before: string; readonly limit?: number },
  signal?: AbortSignal,
): Promise<OlderHistoryResult> {
  const query = new URLSearchParams({ session: params.session, before: params.before });
  if (params.limit !== undefined) query.set("limit", String(params.limit));
  if (signal?.aborted) return { kind: "aborted" };
  try {
    const response = await fetch(
      `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(chatId)}/history?${query}`,
      buildInit(signal ? { signal } : {}),
    );
    if (response.status === 401) {
      onUnauthorized?.();
      return { kind: "error", status: 401 };
    }
    if (response.status === 409) return { kind: "stale" };
    if (response.status === 404) return { kind: "gone" };
    if (response.status === 503) return { kind: "busy" };
    if (!response.ok) return { kind: "error", status: response.status };
    let body: unknown;
    try {
      body = await response.json();
    } catch {
      return { kind: "error", status: response.status };
    }
    if (
      typeof body !== "object" || body === null
      || !("sessionId" in body) || typeof body.sessionId !== "string"
      || !("entries" in body) || !Array.isArray(body.entries)
      || !("historyComplete" in body) || typeof body.historyComplete !== "boolean"
    ) return { kind: "error", status: response.status };
    return { kind: "page", sessionId: body.sessionId, entries: body.entries, historyComplete: body.historyComplete };
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") return { kind: "aborted" };
    return { kind: "error" };
  }
}
