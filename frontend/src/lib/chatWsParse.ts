import type { ChatServerFrame } from "./chatWs";
import { parseFallbackApprovalFrame } from "./chatWsParseFallback";
import type { EntryAppendedFrame } from "./chatWs";
import { parseConversationFrame } from "./chatWsParseConversation";
import { parseAttributionText } from "./chatWsParseAttribution";
import { isRecord, optString, optStringArray, reqBoolean, reqString, sanitizeJson } from "./chatWsParseFields";
import { parseLifecycleFrame } from "./chatWsParseLifecycle";
import { parseSessionFrame } from "./chatWsParseSession";
import { parseTodoFrame } from "./chatWsParseTodo";
import { parseServerFrame, SERVER_FRAME_TYPES } from "./contract/types_gen";
import type { ProviderLoginFrame, ProviderPromptFrame } from "./contract/types_gen";

export { sanitizeJson } from "./chatWsParseFields";

/**
 * Type-specific parse boundary for inbound server frames, driven by the
 * generated contract's closed server type set. Rejects unknown types and any
 * frame whose UI-dereferenced fields are missing or malformed, returning null
 * so a stale or hostile frame is dropped instead of mutating chat state (R1:
 * unknown frames are forward-compatible and dropped silently, never an error).
 * One exception, the safety net: a request frame (an approval carrying an id)
 * whose method or shape is not recognised is returned as the minimal
 * FallbackApprovalFrame instead of dropped — a request the user must answer
 * never vanishes (chatWsParseFallback).
 * Each frame is rebuilt field-by-field rather than cast; nested structures are
 * validated by the parsers in chatWsParseFields.
 *
 * `hello` is intentionally NOT parseable here: it is the connector's version
 * handshake frame, consumed by chatWs before the session stream starts.
 */

const SESSION_FRAME_TYPES: ReadonlySet<string> = new Set(
  SERVER_FRAME_TYPES.filter((type) =>
    type !== "hello" && type !== "access.changed"
    && type !== "provider.login" && type !== "provider.prompt"),
);

export function parseChatProviderFrame(msg: unknown): ProviderLoginFrame | ProviderPromptFrame | null {
  const validated = parseServerFrame(msg);
  if (!isRecord(validated)) return null;
  const type = validated["type"];
  if (type !== "provider.login" && type !== "provider.prompt") return null;
  return parseProviderFrame(type, validated);
}

export function parseChatServerFrame(msg: unknown): ChatServerFrame | null {
  // Server-classified announcements must bypass both strict and fallback asks.
  // Only explicit false suppresses a frame; legacy and unknown requests survive.
  if (isRecord(msg) && msg["type"] === "approval" && msg["awaitsAnswer"] === false) return null;
  const generated = parseServerFrame(msg);
  // Established notice producers may omit `at`. Preserve that compatibility
  // by passing the original object to the notice seam; never fabricate a
  // schema-valid replacement and mistake rewritten input for validation.
  const validated = generated ?? (isRecord(msg) && msg["type"] === "notice" ? msg : null);
  // The checked-in generated schema can lag the v4 additive frame. Validate
  // its complete wire shape directly until the generated contract is updated.
  if (isRecord(msg) && msg["type"] === "entry.appended") {
    const safe = sanitizeJson(msg);
    if (!isRecord(safe) || Object.keys(safe).length !== Object.keys(msg).length) return null;
    const sessionId = reqString(msg, "sessionId");
    const id = reqString(msg, "id");
    const role = reqString(msg, "role");
    const rawTextPrefix = reqString(msg, "textPrefix");
    const parentId = msg["parentId"];
    const bindingId = optString(msg, "bindingId");
    if (
      sessionId === null || id === null || role === null || rawTextPrefix === null
      || (parentId !== null && typeof parentId !== "string")
      || bindingId === null
    ) return null;
    return {
      type: "entry.appended",
      sessionId,
      id,
      parentId,
      role,
      textPrefix: parseAttributionText(rawTextPrefix)?.text ?? rawTextPrefix,
      ...(bindingId === undefined ? {} : { bindingId }),
    } satisfies EntryAppendedFrame;
  }
  if (validated === null || !isRecord(validated)) {
    // Safety net: a request frame the schema rejected (e.g. a method this
    // contract does not know) must not vanish — surface the minimal fallback.
    return parseFallbackApprovalFrame(msg);
  }
  const type = validated["type"];
  if (typeof type !== "string" || !SESSION_FRAME_TYPES.has(type)) {
    return parseFallbackApprovalFrame(msg);
  }
  // ack/error may omit sessionId; every other frame is session-scoped.
  const sessionOptional = type === "ack" || type === "error";
  const sessionId = reqString(validated, "sessionId");
  if (!sessionOptional && sessionId === null) return null;
  switch (type) {
    case "chat.todo":
      return parseTodoFrame(validated);
    case "ready":
    case "chat.name":
    case "messageDelta":
    case "message":
    case "tool":
      return parseConversationFrame(type, validated, sessionId);
    case "state":
    case "stats":
    case "chat.goal":
    case "extensionEvent":
    case "sessions.activity":
    case "commands":
    case "models":
    case "entries":
    case "queue":
      return parseSessionFrame(type, validated, sessionId);
    case "approval":
      // Safety net: a request whose shape the strict approval parser rejects
      // still lands in the dock as the minimal fallback, never dropped.
      return parseSessionFrame(type, validated, sessionId) ?? parseFallbackApprovalFrame(msg);
    case "questions.snapshot":
      return parseSessionFrame(type, validated, sessionId);
    case "approval.resolved":
    case "compaction.started":
    case "compaction.done":
    case "run.started":
    case "run.done":
    case "ack":
    case "control.result":
    case "error":
    case "notice":
      return parseLifecycleFrame(type, validated, sessionId);
    default:
      return null;
  }
}

function parseProviderFrame(
  type: string,
  record: Record<string, unknown>,
): ProviderLoginFrame | ProviderPromptFrame | null {
  switch (type) {
    case "provider.login": {
      const provider = reqString(record, "provider");
      const success = reqBoolean(record, "success");
      if (provider === null || provider === "" || success === null) return null;
      return { type, provider, success };
    }
    case "provider.prompt": {
      const provider = reqString(record, "provider");
      const requestId = reqString(record, "requestId");
      const kind = parseProviderPromptKind(reqString(record, "kind"));
      const message = reqString(record, "message");
      const options = optStringArray(record, "options");
      if (
        provider === null || provider === "" || requestId === null || requestId === ""
        || kind === null || message === null || options === null
      ) return null;
      return {
        type,
        provider,
        requestId,
        kind,
        message,
        ...(options === undefined ? {} : { options }),
      };
    }
    default:
      return null;
  }
}

function parseProviderPromptKind(value: string | null): ProviderPromptFrame["kind"] | null {
  switch (value) {
    case "text":
    case "secret":
    case "manual_code":
    case "select":
      return value;
    default:
      return null;
  }
}
