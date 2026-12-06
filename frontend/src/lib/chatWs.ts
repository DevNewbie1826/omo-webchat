import { connectWs } from "./ws";
import type { WsHandlers } from "./ws";
import { notifyUnauthorized } from "./api";
import { sessionExpired } from "../features/auth/auth";
import { parseChatProviderFrame, parseChatServerFrame as parseFrame } from "./chatWsParse";
import { parseAccessChangedFrame } from "./chatWsParseAccess";
import { sanitizeJson } from "./chatWsParseFields";
import type { FallbackApprovalFrame } from "./chatWsParseFallback";
import { frameTypeOf, parseServerFrame } from "./contract/types_gen";
import type * as ct from "./contract/types_gen";

export { sanitizeJson } from "./chatWsParse";

export function parseChatServerFrame(raw: unknown): ChatServerFrame | null {
  const frame = parseFrame(raw);
  if (frame?.type !== "entries") return frame;
  const wire = parseServerFrame(raw) as ct.EntriesFrame | null;
  return wire ? { ...frame, ...(wire.resume ? { resume: wire.resume } : {}), ...(wire.historySessionId ? { historySessionId: wire.historySessionId } : {}) } : frame;
}

/**
 * The features/ import seam, rewritten on the generated contract
 * (lib/contract/types_gen.ts). Shared JSON and UI types are re-exported from
 * the generated source directly; the server/client unions are assembled from
 * the generated members, with a handful of explicitly documented seam
 * adapters where the client-side shape is pinned by unmodifiable features code
 * or by a parse-boundary conversion.
 */

// Shared JSON + UI types (generated contract, single source).
export type JsonValue = ct.JsonValue;
export type JsonObject = ct.JsonObject;
export type AssistantDelta = ct.AssistantDelta;
export type AssistantMessage = AssistantMessageSeam;
export type ContentBlock = ContentBlockSeam;
export type ContextUsage = ct.ContextUsage;
export type ToolPayload = ToolPayloadSeam;
export type ToolPayloadContentItem = ToolPayloadContentItemSeam;
export type ResumeCandidate = ct.ResumeCandidate;
export type CommandSourceInfo = ct.CommandSourceInfo;
export type CommandEntry = ct.CommandEntry;
export type ChatImage = ct.ChatImage;

/**
 * Provider RPC command echoed on an error frame. The backend forwards the
 * provider's raw command string (prompt, steer, follow_up, set_model,
 * set_thinking_level, get_state, get_session_stats, get_commands,
 * get_available_models, get_entries, new_session, switch_session, compact,
 * extension_ui_response), so the parse boundary stays an open string; the
 * frontend only branches on "prompt".
 */
export type FailedRpcCommand = string;

/**
 * Seam adapter: chat.name origin union (auto | user | provider) — the
 * workspace title callbacks in features accept the same union.
 */
type ChatNameFrameSeam = Omit<ct.ChatNameFrame, "origin"> & { readonly origin: "auto" | "user" | "provider" };

/** Recovery reuses chat.create so the bridge can stop the stale in-place route
 * before reopening it from the externally updated original. */
type ChatCreateFrameSeam = ct.ChatCreateFrame & { readonly recovery?: boolean };

/**
 * Seam adapter: notice carries epoch milliseconds at the client boundary (the
 * parse boundary converts the wire's RFC3339Nano `at` string, invariant 14)
 * and a record payload — useChatFrameState sorts notices numerically by `at`
 * and stores the payload as JsonObject.
 */
type NoticeFrameSeam = Omit<ct.NoticeFrame, "at" | "payload"> & {
  readonly at?: number;
  readonly payload?: JsonObject;
};

/**
 * Seam adapter: `final` is REQUIRED on every entries page on the wire
 * (invariant 18) and the parser enforces it, but the seam keeps it optional
 * because features deliver final-less entries literals directly to handlers;
 * `entries` stays `unknown` because features construct page payloads from
 * untyped history records (the parser still emits the generated array type).
 */
type EntriesFrameSeam = Omit<ct.EntriesFrame, "entries" | "final" | "segment"> & {
  readonly entries: unknown;
  readonly final?: boolean;
  readonly segment?: "head" | "preview";
  readonly historyComplete?: boolean;
};

/** v4 identity hint for a newly persisted message entry. */
export interface EntryAppendedFrame {
  readonly type: "entry.appended";
  readonly sessionId: string;
  readonly id: string;
  readonly parentId: string | null;
  readonly role: string;
  readonly textPrefix: string;
  readonly bindingId?: string;
}

/**
 * Seam adapter: block arguments stay `unknown` at the client boundary —
 * features rebuild toolResult blocks from untyped history content and assign
 * structured-argument records the generated JsonValue cannot type.
 */
type ContentBlockSeam = Omit<ct.ContentBlock, "arguments"> & { readonly arguments?: unknown };

/**
 * Seam adapter: tool payload content items keep the image fields the contract
 * added to ContentBlock (data/mimeType/byteLength/ref) so tool-frame
 * partial/result content can carry images through the parse boundary; the
 * generated ToolPayload still models text-only items. `type` is the native
 * provider discriminator the server forwards unchanged ("image"/"image_ref");
 * `kind` stays for synthetic items.
 */
interface ToolPayloadContentItemSeam {
  readonly type?: string;
  readonly kind?: string;
  readonly text?: string;
  readonly data?: string;
  readonly mimeType?: string;
  readonly byteLength?: number;
  readonly ref?: ct.ContentBlock["ref"];
}

type ToolPayloadSeam = Omit<ct.ToolPayload, "content"> & {
  readonly content?: readonly ToolPayloadContentItemSeam[];
};

/** Seam adapter: the tool frame carries the seam payloads. */
type ToolFrameSeam = Omit<ct.ToolFrame, "partial" | "result"> & {
  readonly partial?: ToolPayloadSeam;
  readonly result?: ToolPayloadSeam;
};

/** Seam adapter: AssistantMessage carries the seam ContentBlock in blocks, so
 * features' UiMessage (extends AssistantMessage) keeps one block type. */
type AssistantMessageSeam = Omit<ct.AssistantMessage, "blocks"> & {
  readonly blocks?: readonly ContentBlockSeam[]; readonly authorId?: string; readonly authorName?: string;
};

/** Seam adapter: completed message frames carry the seam AssistantMessage. */
type MessageFrameSeam = Omit<ct.MessageFrame, "message"> & { readonly message: AssistantMessageSeam };

/**
 * Seam adapter: error.code stays an open string at the client boundary. The
 * Feature code treats errors as an open string even though every currently
 * established backend code is represented by the closed wire enum.
 * FailedRpcCommand stays open for provider command compatibility.
 */
interface ErrorFrameSeam {
  readonly type: "error";
  readonly sessionId?: string;
  readonly code?: string;
  readonly command?: FailedRpcCommand;
  readonly requestId?: string;
  /** resume_failed only: stored identity path no longer exists */
  readonly dangling?: boolean;
  /** resume_failed only: scanned sibling branch candidates */
  readonly candidates?: readonly ResumeCandidate[];
  /** external-write-detected only: provider and disk leaves */
  readonly knownLeaf?: string;
  readonly observedLeaf?: string;
  readonly message: string;
}

/** Additive binding incarnation supplied by current servers. */
export type SessionsActivityFrame = ct.SessionsActivityFrame & { readonly bindingId?: string };
type ExtensionEventFrame = ct.ExtensionEventFrame & { readonly bindingId?: string; readonly revision?: number };

export type ChatServerFrame =
  | ct.ReadyFrame
  | ChatNameFrameSeam
  | ct.MessageDeltaFrame
  | MessageFrameSeam
  | ToolFrameSeam
  | ct.StateFrame
  | ct.StatsFrame
  | ExtensionEventFrame
  | SessionsActivityFrame
  | ct.ChatGoalFrame
  | ct.ChatTodoFrame
  | ct.ApprovalFrame
  | ct.ApprovalResolvedFrame
  | ct.QuestionsSnapshotFrame
  | FallbackApprovalFrame
  | ct.CommandsFrame
  | ct.ModelsFrame
  | ct.QueueFrame
  | EntriesFrameSeam
  | EntryAppendedFrame
  | ct.CompactionStartedFrame
  | ct.CompactionDoneFrame
  | ct.RunStartedFrame
  | ct.RunDoneFrame
  | ct.AckFrame
  | ct.ControlResultFrame
  | ErrorFrameSeam
  | NoticeFrameSeam;

export type ProviderServerFrame = ct.ProviderLoginFrame | ct.ProviderPromptFrame;

export type ChatClientFrame =
  | ct.PingFrame
  | ChatCreateFrameSeam
  | ct.ChatSendFrame
  | ct.ChatAbortFrame
  | ct.ChatCloseFrame
  | ct.ChatDisconnectFrame
  | ct.ChatSetFrame
  | ct.ApprovalRespondFrame
  | ct.ApprovalProgressFrame
  | ct.ChatCommandsFrame
  | ct.ChatCompactFrame
  | ct.ChatModelsFrame
  | ct.ChatStatsFrame
  | ct.ActivityRefreshFrame
  | ct.SessionsSubscribeFrame
  | ct.ChatResumeFrame
  | ct.ChatQueueRemoveFrame
  | ct.ChatQueueMoveFrame
  | ct.ChatQueueClearFrame
  | ct.ProviderAnswerFrame
  | ct.ClientHelloFrame;

/**
 * Builders for the queue-management client frames (contract: the server acks
 * each command and answers with a fresh queue frame; requestId stays optional
 * because the queue panel issues fire-and-forget edits).
 */
export function queueRemoveFrame(sessionId: string, itemId: string): ct.ChatQueueRemoveFrame {
  return { type: "chat.queue.remove", sessionId, itemId };
}

export function queueMoveFrame(sessionId: string, itemId: string, toIndex: number): ct.ChatQueueMoveFrame {
  return { type: "chat.queue.move", sessionId, itemId, toIndex };
}

export function queueClearFrame(sessionId: string, scope: ct.ChatQueueClearFrame["scope"]): ct.ChatQueueClearFrame {
  return { type: "chat.queue.clear", sessionId, scope };
}

export interface ChatClient {
  readonly send: (msg: ChatClientFrame) => boolean;
  readonly close: () => void;
}

export interface ChatHandlers {
  readonly getHistoryResume?: () => ct.HistoryResumeCursor | undefined;
  readonly onAccessChanged?: (frame: ct.AccessChangedFrame, connection?: number) => void;
  /** Monotonic socket number, allocated when the socket starts CONNECTING. */
  readonly onAttempt?: (connection: number) => void;
  readonly onOpen?: (connection?: number) => void;
  readonly onHello?: (instanceId: string | undefined, connection?: number) => void;
  readonly onFrame: (frame: ChatServerFrame, connection?: number) => void;
  readonly onProviderFrame?: (frame: ProviderServerFrame, connection?: number) => void;
  readonly onParseError?: (raw: string) => void;
  readonly onClose?: (code: number, connection?: number) => void;
}

export type ChatConnector = (handlers: ChatHandlers) => ChatClient;

/**
 * Wire contract version this client speaks. The server's hello must match;
 * a mismatch warns and proceeds (contract: version skew is never fatal).
 */
export const CHAT_WIRE_VERSION = 4;
export const CHAT_WS_ENDPOINT = "/api/v2/ws";

/** Validate the connector's handshake frame against the generated HelloFrame. */
function parseHello(msg: unknown): ct.HelloFrame | null {
  const parsed = parseServerFrame(msg);
  // The generated union includes UnknownFrame, so its open `type` prevents
  // control-flow narrowing even though the generated parser chose HelloFrame.
  return parsed?.type === "hello" ? parsed as ct.HelloFrame : null;
}

export const connectChat: ChatConnector = (handlers) => {
  // --- v2 hello handshake state -------------------------------------------
  // helloSeen settles on the FIRST server frame whatever it is: a real hello
  // is swallowed (after a version check); any other first frame means the
  // server never sends hello (v1 continuity) — warn once and treat the
  // stream as live. Late hello frames are dropped, never delivered.
  let helloSeen = false;
  let helloWarned = false;
  let connection = 0;
  let attemptPending = false;
  // --- reconnect re-bind state ---------------------------------------------
  // The chat binding is rebuilt on reconnect (snapshot-then-live ordering on
  // the server makes the replay self-settling). The connector remembers the
  // last chat.create and replays it after the handshake if the consumer has
  // not already sent one on this connection.
  let openedOnce = false;
  let rebindPending = false;
  let createSentSinceOpen = false;
  let lastCreate: ct.ChatCreateFrame | null = null;
  // Assigned right after connectWs() returns; ws.ts only dispatches onOpen/
  // onMessage from socket callbacks, so it is set before either can fire.
  let sendClient: ((msg: ChatClientFrame) => boolean) | null = null;

  const replayCreateIfNeeded = (): void => {
    if (!rebindPending || createSentSinceOpen || lastCreate === null) return;
    rebindPending = false;
    const resume = handlers.getHistoryResume?.();
    sendClient?.({ ...lastCreate, ...(resume ? { resume } : {}) });
  };

  const wsHandlers: WsHandlers = {
    onAttempt: () => {
      connection += 1;
      attemptPending = true;
      handlers.onAttempt?.(connection);
    },
    onOpen: () => {
      // Preserve numbering with transports that have not exposed attempts.
      if (!attemptPending) connection += 1;
      attemptPending = false;
      helloSeen = false;
      createSentSinceOpen = false;
      rebindPending = openedOnce;
      openedOnce = true;
      // Contract: the client announces its wire version first.
      sendClient?.({ type: "hello", version: CHAT_WIRE_VERSION });
      handlers.onOpen?.(connection);
    },
    onMessage: (msg) => {
      if (!helloSeen) {
        helloSeen = true;
        const hello = parseHello(msg);
        if (hello) {
          handlers.onHello?.(typeof msg === "object" && msg !== null && "instanceId" in msg
            && typeof msg.instanceId === "string" && msg.instanceId.length > 0 ? msg.instanceId : undefined, connection);
          if (hello.version !== CHAT_WIRE_VERSION) {
            console.warn(
              `[chatWs] wire contract version mismatch: client v${CHAT_WIRE_VERSION}, server v${hello.version} (${hello.serverVersion}) — proceeding`,
            );
          }
          // Reconnect re-bind: the consumer may already have sent chat.create
          // from its onOpen (which fires before the hello arrives); otherwise
          // the connector replays the remembered binding here.
          replayCreateIfNeeded();
          return;
        }
        if (!helloWarned) {
          helloWarned = true;
          console.warn("[chatWs] server opened the stream without a hello frame — proceeding");
        }
        replayCreateIfNeeded();
        // Fall through: the first frame is a session frame and must be
        // delivered below.
      } else if (frameTypeOf(msg) === "hello") {
        return; // late or replayed hello: not a session frame
      }
      if (frameTypeOf(msg) === "access.changed") {
        const frame = parseAccessChangedFrame(msg);
        if (frame) handlers.onAccessChanged?.(frame, connection);
        return;
      }
      if (frameTypeOf(msg) === "provider.login" || frameTypeOf(msg) === "provider.prompt") {
        const frame = parseChatProviderFrame(msg);
        if (frame) handlers.onProviderFrame?.(frame, connection);
        return;
      }
      const frame = parseChatServerFrame(msg);
      if (frame) handlers.onFrame(frame, connection); // null drops unknown/malformed silently (R1)
    },
    ...(handlers.onParseError ? { onParseError: handlers.onParseError } : {}),
    ...(handlers.onClose ? { onClose: (code: number) => handlers.onClose?.(code, connection) } : {}),
  };

  const conn = connectWs(CHAT_WS_ENDPOINT, wsHandlers, {
    // The websocket never sees the HTTP status of a refused upgrade: a socket
    // that closes without ever opening is the likely expired-session signal.
    // Confirm with a REST auth probe — on 401 send the SPA to the login page
    // and stop reconnecting; any other verdict keeps the normal backoff.
    onUpgradeFailure: async () => {
      const expired = await sessionExpired();
      if (expired) notifyUnauthorized();
      return !expired;
    },
  });
  const client: ChatClient = {
    send: (m) => {
      if (m.type === "chat.create") {
        if (rebindPending && !createSentSinceOpen) {
          const resume = handlers.getHistoryResume?.();
          if (resume) m = { ...m, resume };
        }
        // Empty anchors opt into cursor bootstrap without claiming coverage.
        if (handlers.getHistoryResume && !m.resume) {
          m = { ...m, resume: { sessionId: "", firstEntryId: "", lastEntryId: "", historyComplete: false } };
        }
        const { resume: _resume, ...freshCreate } = m;
        lastCreate = freshCreate;
        createSentSinceOpen = true;
        rebindPending = false;
      }
      return conn.send(m);
    },
    close: () => conn.close(),
  };
  sendClient = client.send;
  return client;
};
