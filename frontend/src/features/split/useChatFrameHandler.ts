import type { Translate } from "../../i18n";
import type { ChatServerFrame, CommandEntry, ContextUsage, JsonObject, ResumeCandidate } from "../../lib/chatWs";
import { isFallbackApprovalFrame } from "../../lib/chatWsParseFallback";
import type { ApprovalRequest } from "./QuestionWindow";
import type { ApprovalFrame } from "../../lib/contract/types_gen";
import type { HistoryStatus, MissingOriginal } from "./useChatFrameState";
import { applyActivityEvent, applyRunFlight, validatedActivityEvent } from "./activityState";
import type { ActivityState } from "./activityTypes";
import { parseTaskCounts } from "./activityParseTask";
import { parseDagCounts } from "./activityParseDag";
import { applyCountAuthority, type CountAuthority } from "./taskAuthority";
import { applyTodoAuthority, bindTodoAuthority, type TodoAuthority } from "./todoAuthority";
import type { UiMessage } from "./chatEntries";
import { applyEntrySteerMarks, forgetSteerMark } from "./chatSteerMarks";
import type { useConfirmedControls } from "./chatConfirmedControls";
import { reconcileFrameHistory } from "./chatFrameReconciliation";
import * as chatState from "./chatSessionState";
import type { ChatSendStore, ChatSendRequest } from "./chatSendState";
import type { QueueEngineSummary, QueueSlotItem, ToolEntry } from "./chatSessionTypes";
import type { useEntriesPageBuffer } from "./useEntriesPageBuffer";
import type { useStreamingBuffer } from "./useStreamingBuffer";

type StateSetter<T> = (value: T | ((current: T) => T)) => void;
type Current<T> = { current: T };
type ModelsFrame = Extract<ChatServerFrame, { readonly type: "models" }>;

type HistoryPage = Extract<ChatServerFrame, { type: "entries" }>;

interface ChatFrameHandlerBindings {
  readonly acceptHistoryPage?: (frame: HistoryPage) => { frame: HistoryPage; resumed: boolean } | null;
  readonly showHistoryPreview: (frame: HistoryPage) => void;
  readonly t: Translate;
  readonly controls: ReturnType<typeof useConfirmedControls>;
  readonly streaming: ReturnType<typeof useStreamingBuffer>;
  readonly pageBuffer: ReturnType<typeof useEntriesPageBuffer>;
  readonly messagesRef: Current<readonly UiMessage[]>;
  readonly runningRef: Current<boolean>;
  readonly submitLatchRef: Current<boolean>;
  readonly sends: ChatSendStore;
  readonly offerFailedDraft: (request: ChatSendRequest) => void;
  /** Bind a live user message to a retained steer occurrence as its echo and
   *  retire that steer's pending summary: the echo is the engine consuming it. */
  readonly bindPendingSteerEcho: (sessionId: string, message: UiMessage) => UiMessage;
  readonly bindSteerEntry: (message: UiMessage, bound: UiMessage) => void;
  /** Retire retained steer occurrences whose run ended without an echo. */
  readonly retireUnmaterializedPendingSteers: () => void;
  /** Drop a retained steer occurrence whose send was rejected. */
  readonly dropPendingSteer: (requestId: string) => void;
  /** Retire every pending steer summary for this pane. */
  readonly dropAllPendingSteers: () => void;
  readonly cancelQueuedRecovery: (requestIds: ReadonlySet<string>) => void;
  readonly messageVersionRef: Current<number>;
  readonly snapshotVersionRef: Current<number>;
  readonly snapshotMessagesRef: Current<readonly UiMessage[]>;
  readonly resyncGenerationRef: Current<number | null>;
  readonly claimReadyGeneration: (connectionGeneration: number) => number;
  readonly claimHistoryGeneration: (connectionGeneration: number, terminal: boolean) => number;
  readonly toolCallsRef: Current<Readonly<Record<string, ToolEntry>>>;
  readonly historyLoadedRef: Current<boolean>;
  readonly activitiesRef: Current<ActivityState>;
  readonly todoAuthorityRef: Current<TodoAuthority>;
  readonly bufferActivityEvent: (event: NonNullable<ReturnType<typeof validatedActivityEvent>>) => void;
  /** Record a live count delivery's admission in the pane's own ordering. */
  readonly admitLiveCountAuthority: (counts: CountAuthority) => void;
  readonly externalRecoveryPendingRef: Current<boolean>;
  readonly externalRecoveryReadyRef: Current<boolean>;
  readonly externalRecoveryHistoryRef: Current<boolean>;
  readonly endResync: (generation: number, terminal?: boolean) => void;
  readonly replaceMessages: (next: readonly UiMessage[]) => void;
  readonly replaceToolCalls: (next: Readonly<Record<string, ToolEntry>>) => void;
  readonly applyActivities: (next: ActivityState) => void;
  readonly clearLiveSurfaces: () => void;
  readonly armHistoryStall: (refresh: boolean) => void;
  readonly setThinking: StateSetter<string>;
  readonly setRunning: StateSetter<boolean>;
  readonly setDoneReason: StateSetter<string | null>;
  readonly setError: StateSetter<string>;
  readonly setMissingOriginal: StateSetter<MissingOriginal | null>;
  readonly setExternalWriteDetected: StateSetter<boolean>;
  readonly setSessionActive: StateSetter<boolean>;
  readonly setContextUsage: StateSetter<ContextUsage | null>;
  readonly setCacheHitRate: StateSetter<number | null>;
  readonly setIsCompacting: StateSetter<boolean>;
  readonly setHistoryStatus: StateSetter<HistoryStatus>;
  readonly setHistoryWarming: StateSetter<boolean>;
  readonly setCommands: StateSetter<readonly CommandEntry[]>;
  readonly setModels: StateSetter<ModelsFrame["models"]>;
  readonly setPendingApproval: StateSetter<ApprovalRequest | null>;
  readonly setPendingQuestions: (value: readonly ApprovalFrame[] | ((current: readonly ApprovalFrame[]) => readonly ApprovalFrame[]), outcome?: string) => void;
  readonly setRestoreVersion: StateSetter<number>;
  readonly setSendError: StateSetter<JsonObject | null>;
  readonly pushNotice: (kind: string, payload: JsonObject | null, at?: number, nid?: string) => void;
  readonly setQueueItems: StateSetter<readonly QueueSlotItem[]>;
  readonly setQueueEngine: StateSetter<QueueEngineSummary>;
}

/**
 * Error-frame codes that make unavailable conversation history visible as a
 * failed load. Other error codes leave the existing transcript visible.
 */
const CREATE_TERMINAL_ERROR_CODES: readonly string[] = [
  "no_chat", "unsupported_provider", "adoption_required", "bad_create", "start_failed", "session-active",
];

const HISTORY_TERMINAL_ERROR_CODES: ReadonlySet<string> = new Set([
  "resume_failed", "initialize_failed", ...CREATE_TERMINAL_ERROR_CODES,
  "no_workspace", "bad_provider", "decode_failed", "incomplete_history",
  "provider_overflow", "provider_timeout", "pi_eof",
]);

function isHistoryTerminalError(frame: Extract<ChatServerFrame, { readonly type: "error" }>): boolean {
  // A provider_error frame marks history failed only when its command field
  // identifies the history request.
  if (frame.code === "provider_error") return frame.command === "get_entries";
  return frame.code !== undefined && HISTORY_TERMINAL_ERROR_CODES.has(frame.code);
}

// Error frames matching these observed command or code values use the
// persistent send-error banner; all other errors use the transient surface.
const SEND_ERROR_COMMANDS: ReadonlySet<string> = new Set([
  "chat.send", "chat.compact", "chat.abort",
  "prompt", "steer", "follow_up", "compact", "abort",
]);
const SEND_ERROR_CODES: ReadonlySet<string> = new Set([
  "prompt_in_flight", "compaction_in_flight", "bad_send", "send_failed", "compact_failed", "send_backpressure",
]);

const OPEN_FAILED_PREFIX = "open_failed:";

function isOpenFailedDetail(message: string): boolean {
  if (!message.startsWith(OPEN_FAILED_PREFIX)) return false;
  return message.slice(OPEN_FAILED_PREFIX.length).trim() !== "";
}

function errorSurfaceMessage(
  frame: Extract<ChatServerFrame, { readonly type: "error" }>,
  t: Translate,
): string {
  if (frame.code !== "start_failed") return frame.message;
  if (isOpenFailedDetail(frame.message)) {
    return `${t("chat.startFailedHeading")}\n${frame.message}`;
  }
  return t("chat.startFailed");
}

/**
 * Select error frames that appear in the persistent, manually dismissed
 * banner. Other error frames appear in the transient error surface.
 */
export function sendCommandFailureOf(frame: Extract<ChatServerFrame, { readonly type: "error" }>): JsonObject | null {
  if (frame.code !== undefined && SEND_ERROR_CODES.has(frame.code)) return { message: frame.message };
  if (frame.code === "provider_error"
    && frame.command !== undefined
    && SEND_ERROR_COMMANDS.has(frame.command)) return { message: frame.message };
  return null;
}

/** The raw failure text of a send-error banner payload. */
export function sendErrorDetail(payload: JsonObject | null): string {
  const message = payload?.["message"];
  return typeof message === "string" ? message : "";
}

function cacheHitRateOf(tokens: unknown): number | null {
  if (typeof tokens !== "object" || tokens === null || Array.isArray(tokens)) return null;
  const input = "input" in tokens ? tokens.input : undefined;
  const cacheRead = "cacheRead" in tokens ? tokens.cacheRead : undefined;
  if (typeof input !== "number" || typeof cacheRead !== "number") return null;
  const denominator = input + cacheRead;
  return denominator > 0 ? cacheRead / denominator : null;
}

function messagesSinceSnapshot(
  current: readonly UiMessage[],
  snapshot: readonly UiMessage[],
): readonly UiMessage[] {
  const baseline = new Map<UiMessage, number>();
  for (const message of snapshot) baseline.set(message, (baseline.get(message) ?? 0) + 1);
  return current.filter((message) => {
    const remaining = baseline.get(message) ?? 0;
    if (remaining === 0) return true;
    baseline.set(message, remaining - 1);
    return false;
  });
}

export function createChatFrameHandler(bindings: ChatFrameHandlerBindings): (frame: ChatServerFrame, connectionGeneration?: number) => "refresh_stats" | void {
  const clearLiveSurfaces = (): void => {
    bindings.clearLiveSurfaces();
    bindings.applyActivities(applyRunFlight(bindings.activitiesRef.current, false));
  };
  /**
   * Reconcile this binding's ordered entry list into the transcript, keeping
   * the live messages received since the last committed snapshot after it.
   * Entry identities keep steer marks meaningful even on a bounded tail.
   */
  const reconcileEntries = (entries: unknown, sessionId: string): void => {
    const preserveCurrent = bindings.messageVersionRef.current > bindings.snapshotVersionRef.current;
    const suffix = preserveCurrent
      ? messagesSinceSnapshot(bindings.messagesRef.current, bindings.snapshotMessagesRef.current)
      : [];
    const rootKnown = bindings.pageBuffer.historyRootKnown();
    const reconciliation = reconcileFrameHistory({
      entries,
      current: suffix,
      preserveCurrent,
    });
    const messages = applyEntrySteerMarks(sessionId, reconciliation.history.messages, rootKnown);
    bindings.replaceMessages(messages);
    // A committed snapshot is not another live receipt on a repeated terminal.
    bindings.snapshotMessagesRef.current = messages.filter(message => !suffix.includes(message));
  };
  const completeExternalRecovery = (): void => {
    if (!bindings.externalRecoveryPendingRef.current
      || !bindings.externalRecoveryReadyRef.current
      || !bindings.externalRecoveryHistoryRef.current) return;
    bindings.externalRecoveryPendingRef.current = false;
    bindings.setExternalWriteDetected(false);
  };
  const handleFrame = (frame: ChatServerFrame, connectionGeneration = 0): "refresh_stats" | void => {
    switch (frame.type) {
      case "ready": {
        bindings.todoAuthorityRef.current = bindTodoAuthority(bindings.todoAuthorityRef.current, frame);
        const generation = bindings.claimReadyGeneration(connectionGeneration);
        // A successful attach supersedes any earlier session-active rejection
        // on this socket (e.g. a force-open retry).
        bindings.setSessionActive(false);
        if (bindings.externalRecoveryPendingRef.current) {
          bindings.externalRecoveryReadyRef.current = true;
        }
        if (!frame.resumed && frame.piSessionId !== null) {
          // A fresh provider route has no entries stream. Route an authoritative
          // empty terminal through normal reconciliation so this generation
          // closes and cannot consume a later replay's terminal frame. A null
          // provider identity is not proof that initialization finished.
          handleFrame({
            type: "entries",
            sessionId: frame.sessionId,
            entries: [],
            final: true,
          }, connectionGeneration);
          return;
        }
        bindings.armHistoryStall(false);
        completeExternalRecovery();
        // A manual re-sync ends at ready only for the binding created by that
        // action. Older attach/reconnect acknowledgements cannot release it.
        bindings.endResync(generation);
        return;
      }
      case "messageDelta":
        if (frame.delta.kind === "text_delta" && frame.delta.delta) {
          bindings.setError("");
          bindings.streaming.push(frame.delta.delta);
        } else if (frame.delta.kind === "thinking_delta" && frame.delta.delta) {
          bindings.setThinking((value) => value + frame.delta.delta);
        }
        return;
      case "tool": {
        bindings.setError("");
        bindings.replaceToolCalls(chatState.nextToolEntry(bindings.toolCallsRef.current, frame));
        return;
      }
      case "chat.todo": {
        const previous = bindings.todoAuthorityRef.current;
        const next = applyTodoAuthority(previous, frame);
        bindings.todoAuthorityRef.current = next;
        if (next.todo !== previous.todo) {
          bindings.applyActivities({ ...bindings.activitiesRef.current, todo: next.todo });
        }
        return;
      }
      case "extensionEvent": {
        const activityEvent = validatedActivityEvent(frame.name, frame.data);
        const before = bindings.activitiesRef.current;
        let next = applyActivityEvent(before, frame.name, frame.data);
        // Count-only authority rides on accepted snapshot frames beside the
        // rows: the scalars must reach the shelf live while tabs stay closed,
        // with no roster fetch to repair them. A DAG frame's node running sum
        // is not a task scalar; its aggregate maps onto the shared fields.
        const counts = frame.name === "omo.task.updated" ? parseTaskCounts(frame.data)
          : frame.name === "omo.dag.updated" ? parseDagCounts(frame.data) : null;
        if (counts !== null) {
          next = applyCountAuthority(next, counts);
          bindings.admitLiveCountAuthority(counts);
        }
        if (next !== before) bindings.applyActivities(next);
        if (activityEvent !== null) {
          // Record which domains the reducer actually mutated so hydration
          // overflow fencing reflects real changes, not mere event presence.
          // Compare the domain maps directly: a dag.activity without a
          // usable taskId changes only dags, and a heartbeat changes neither.
          bindings.bufferActivityEvent({
            ...activityEvent,
            mutatedTask: next.tasks !== before.tasks,
            mutatedDag: next.dags !== before.dags,
          });
        }
        return;
      }
      case "message": {
        // Every non-toolResult completion is appended unconditionally
        // (observed engine contract): an empty assistant completion still
        // anchors current-turn tool results when run.done materializes them,
        // and it must complete the streaming/thinking cleanup. Zero-block
        // assistant messages render no transcript row — that filtering is
        // owned by the presentation seam (ChatPane), not transcript state.
        if (frame.message.role === "toolResult") {
          // The engine repeats each invocation's result as a role
          // "toolResult" message whose blocks carry the result images (the
          // tool end frame's own content is often text-only). Fold the media
          // into the matching live invocation; the message itself never
          // becomes a transcript row.
          const merged = chatState.mergeToolResultMedia(bindings.toolCallsRef.current, frame.message);
          if (merged !== null) bindings.replaceToolCalls(merged);
          return;
        }
        // A user message that arrives while a steer is pending may be that
        // steer's echo: bind the occurrence identity so settlement resolves
        // the message that was actually sent, and retire its summary.
        const message = frame.message.role === "user"
          ? bindings.bindPendingSteerEcho(frame.sessionId, frame.message) : frame.message;
        bindings.messageVersionRef.current += 1;
        bindings.replaceMessages([...bindings.messagesRef.current, message]);
        bindings.streaming.clear();
        bindings.setThinking("");
        return;
      }
      case "entry.appended": {
        const messages = bindings.messagesRef.current;
        const index = frame.textPrefix.length === 0 ? -1 : messages.findIndex(message => message.id === undefined && message.role === frame.role
          && Array.from((message.blocks ?? []).filter(block => block.kind === "text")
            .map(block => block.text ?? "").join("")).slice(0, Array.from(frame.textPrefix).length).join("") === frame.textPrefix);
        const message = messages[index];
        if (!message) return;
        const canonical = messages.find(row => row.id === frame.id);
        const bound = canonical === undefined ? { ...message, id: frame.id }
          : message.customType === "steer" && canonical.customType !== "steer"
            ? { ...canonical, customType: "steer" } : canonical;
        bindings.bindSteerEntry(message, bound);
        // Binding changes identity, not receipt ownership. Keep the snapshot
        // references in step for both occurrences, so the merged canonical
        // row cannot become a new live suffix on the next replacement.
        bindings.snapshotMessagesRef.current = [...new Set(bindings.snapshotMessagesRef.current
          .map(row => row === message || row === canonical ? bound : row))];
        bindings.replaceMessages(messages.flatMap(row => row === message
          ? canonical === undefined ? [bound] : []
          : [row === canonical ? bound : row]));
        return;
      }
      case "run.started":
        bindings.runningRef.current = true;
        bindings.setRunning(true);
        bindings.setError("");
        bindings.setDoneReason(null);
        bindings.replaceToolCalls({});
        // The shelf judges staleness only while a run is in flight.
        bindings.applyActivities(applyRunFlight(bindings.activitiesRef.current, true));
        return;
      case "run.done": {
        bindings.setDoneReason(frame.reason);
        const finalized = bindings.toolCallsRef.current;
        // Unbound occurrences must not decorate a later same-text turn.
        bindings.retireUnmaterializedPendingSteers();
        clearLiveSurfaces();
        const next = chatState.finalizeRunMessages(bindings.messagesRef.current, finalized);
        if (next) {
          bindings.messageVersionRef.current += 1;
          bindings.replaceMessages(next);
        }
        return;
      }
      case "approval.resolved":
        // Terminal, not retryable: do not let a correlated error restore the
        // expired request through the optimistic-control rollback ledger.
        if (frame.requestId) {
          bindings.controls.ledger.commit(frame.requestId);
          bindings.controls.ledger.dropRestoreRequest(frame.requestId);
        }
        bindings.setPendingApproval(current => current?.id === frame.id ? null : current);
        bindings.setPendingQuestions(current => current.filter(question => question.id !== frame.id), frame.outcome);
        if (frame.message) bindings.setError(frame.message);
        return;
      case "ack":
        if (frame.command === "chat.send" && frame.requestId) {
          if (frame.phase === "completed") bindings.sends.complete(frame.requestId);
          else bindings.sends.admit(frame.requestId);
        } else {
          // IS-6: the response ACK is only a write receipt; question_resolved
          // confirms the answer reached omo. Ordinary approvals still close.
          if (frame.command === "extension_ui_response" && frame.id) {
            bindings.setPendingApproval((current) => current !== null && current.id === frame.id ? null : current);
          }
          if (frame.requestId) {
            bindings.controls.ledger.commit(frame.requestId);
          }
        }
        return;
      case "control.result":
        if (frame.success) {
          if (frame.requestId && bindings.controls.ledger.dropRestoreRequest(frame.requestId, frame.command) === "set_model") {
            return "refresh_stats";
          }
          return;
        }
        if (frame.requestId && bindings.controls.ledger.reject(frame.requestId)) bindings.setError(frame.message ?? "");
        return;
      case "error": {
        // Local control ids restart when a pane is replaced, so settle an owned
        // control before consulting the process-wide send replay registry.
        if (frame.requestId && bindings.controls.ledger.reject(frame.requestId)) {
          bindings.setError(frame.message);
          return;
        }
        // Ownership is looked up before replay handling or request-specific UI.
        // Another pane observes this same logical-chat store, never a global ledger.
        const receipt = frame.requestId ? bindings.sends.terminal(frame.requestId) : undefined;
        if (receipt && receipt !== "queued") {
          // Another pane already recorded this rejection. A completed ACK only
          // parks the steer; failed/queueFailed means it will never echo.
          if (frame.requestId && (receipt === "failed" || receipt === "queueFailed")) {
            bindings.dropPendingSteer(frame.requestId);
          }
          return;
        }
        const owned = frame.requestId ? bindings.sends.get(frame.requestId) : undefined;
        if (frame.requestId && (owned || receipt === "queued")) {
          const failed = bindings.sends.fail(frame.requestId);
          if (failed) {
            if (failed.kind === "steer") {
              forgetSteerMark(frame.sessionId ?? "", failed.requestId);
              bindings.dropPendingSteer(failed.requestId);
            }
            bindings.offerFailedDraft(failed);
          }
        } else if (frame.requestId && frame.command === "chat.send") {
          return;
        }
        if (frame.code === "external-write-detected") {
          const generation = bindings.claimHistoryGeneration(connectionGeneration, true);
          if (bindings.resyncGenerationRef.current !== null
            && bindings.resyncGenerationRef.current !== generation) return;
          // Rejection is not authoritative empty history. Drop only this
          // attempt's uncommitted pages, retaining the completed transcript
          // and pending input without running success reconciliation.
          bindings.setHistoryWarming(false);
          bindings.externalRecoveryPendingRef.current = false;
          bindings.pageBuffer.reset();
          bindings.setHistoryStatus((current) => current === "loading" ? "failed" : current);
          bindings.endResync(generation, true);
          bindings.setExternalWriteDetected(true);
          bindings.setError("");
          return;
        }
        if (frame.code === "session-active") {
          const generation = bindings.claimHistoryGeneration(connectionGeneration, true);
          if (bindings.resyncGenerationRef.current !== null
            && bindings.resyncGenerationRef.current !== generation) return;
          bindings.externalRecoveryPendingRef.current = false;
          bindings.pageBuffer.reset();
          bindings.setHistoryStatus((current) => current === "loading" ? "failed" : current);
          bindings.endResync(generation, true);
          bindings.setHistoryWarming(false);
          // The pane-level banner owns the user-facing retry: the sidebar's
          // open-attempt UI never sees this rejection for stored chats.
          bindings.setSessionActive(true);
          bindings.setError("");
          return;
        }
        if (frame.code === "session_unloaded") {
          // A correlated operation has already settled above. It is not a
          // terminal for the current provider run (which may belong to B).
          if (frame.requestId) return;
          // Only a session-wide unload quietly clears all live surfaces.
          bindings.setHistoryWarming(false);
          bindings.submitLatchRef.current = false;
          bindings.setDoneReason(null);
          clearLiveSurfaces();
          bindings.setIsCompacting(false);
          bindings.setPendingApproval(null);
          // Questions remain authoritative until resolved or pruned by the
          // attach snapshot; provider loss can re-deliver them.
          bindings.setError("");
          return;
        }
        if (isHistoryTerminalError(frame)) {
          const generation = bindings.claimHistoryGeneration(connectionGeneration, true);
          if (bindings.resyncGenerationRef.current !== null
            && bindings.resyncGenerationRef.current !== generation) return;
          bindings.externalRecoveryPendingRef.current = false;
          bindings.setHistoryWarming(false);
          // This replay terminally failed: retire only its uncommitted pages
          // so a later same-socket query cannot commit the rejected prefix.
          // Reached only when no other resync owns the fence (checked above),
          // and the queue item is already retired by the terminal claim.
          bindings.pageBuffer.reset();
          bindings.setHistoryStatus((current) => current === "loading" ? "failed" : current);
          bindings.endResync(generation, true);
        }
        // A dangling stored identity surfaces its branch candidates instead
        // of the raw failure. The state is never cleared by live frames.
        if (frame.code === "resume_failed" && frame.dangling === true) {
          const candidates: readonly ResumeCandidate[] = frame.candidates ?? [];
          bindings.setMissingOriginal({ candidates });
          bindings.setError("");
          return;
        }
        if (frame.code === "decode_failed" || frame.code === "incomplete_history" || frame.code === "adoption_required") bindings.pageBuffer.reset();
        // A server-observed transport loss is surfaced by the recovery status
        // item, not the transient error text: the text would otherwise stay
        // red after the automatic recovery it announced has already completed.
        if (frame.code === "provider_disconnected") {
          bindings.setHistoryWarming(false);
          bindings.dropAllPendingSteers();
          return;
        }
        // Send-path command failures persist in a dedicated banner slot instead
        // of the transient error surface or capped transcript notices.
        const sendFailure = sendCommandFailureOf(frame);
        if (sendFailure === null) bindings.setError(errorSurfaceMessage(frame, bindings.t));
        else bindings.setSendError(sendFailure);

        return;
      }
      case "notice":
        bindings.pushNotice(frame.kind, frame.payload ?? null, frame.at, frame.nid);
        return;
      case "queue": {
        // Authoritative snapshot: on attach right after ready and on every
        // change. Placeholders whose requestId the server confirmed graduate
        // into listed items; the rest keep waiting for their frame.
        bindings.setQueueItems(frame.items);
        bindings.setQueueEngine(frame.engine);
        const confirmed = new Set(
          frame.items.map((item) => item.requestId).filter((requestId): requestId is string => requestId !== undefined),
        );
        bindings.sends.handoff(confirmed);
        bindings.cancelQueuedRecovery(confirmed);
        return;
      }
      case "approval":
        // A new shape replaces the same identity across both surfaces. Distinct
        // identities remain independent; React batches these frame updates.
        bindings.setPendingApproval((current) => current?.id === frame.id ? null : current);
        if (isFallbackApprovalFrame(frame) || frame.method !== "question") {
          bindings.setPendingQuestions(current => current.filter(question => question.id !== frame.id));
        }
        // Safety net: an unrecognised method or shape lands in the dock as a
        // minimal fallback entry (method "fallback") instead of vanishing.
        if (isFallbackApprovalFrame(frame)) {
          bindings.setPendingApproval({
            id: frame.id,
            method: "fallback",
            ...(frame.title !== undefined ? { title: frame.title } : {}),
            ...(frame.message !== undefined ? { message: frame.message } : {}),
            ...(frame.prefill !== undefined ? { prefill: frame.prefill } : {}),
            ...(frame.placeholder !== undefined ? { placeholder: frame.placeholder } : {}),
            ...(frame.deadlineAtMs !== undefined ? { deadlineAtMs: frame.deadlineAtMs } : {}),
            ...(frame.remainingMs !== undefined ? { remainingMs: frame.remainingMs } : {}),
          });
          return;
        }
        switch (frame.method) {
          case "question":
            bindings.setPendingQuestions(current => {
              const key = frame.requestId ?? frame.id;
              const index = current.findIndex(question => (question.requestId ?? question.id) === key || question.id === frame.id);
              if (index < 0) return [...current, frame];
              return current.map((question, position) => position === index ? frame : question);
            });
            return;
          case "select":
          case "confirm":
          case "input":
          case "editor":
            break;
          default:
            return frame satisfies never;
        }
        bindings.setPendingApproval(chatState.approvalRequestOf({ ...frame, method: frame.method }));
        return;
      case "questions.snapshot":
        bindings.setPendingQuestions(current => current.filter(question => frame.ids.includes(question.requestId ?? question.id)));
        return;
      case "commands":
        bindings.setCommands(frame.commands);
        return;
      case "compaction.started":
        bindings.setIsCompacting(true);
        bindings.setError("");
        return;
      case "compaction.done":
        bindings.setIsCompacting(false);
        if (frame.error) bindings.setSendError({ message: frame.error });
        else if (!bindings.runningRef.current) return "refresh_stats";
        return;
      case "state":
        // ready precedes provider initialization; state proves get_state
        // completed and the reopened provider route is live.
        bindings.controls.absorbState(frame);
        if (frame.isStreaming && !bindings.runningRef.current) {
          bindings.setDoneReason(null);
          bindings.replaceToolCalls({});
        }
        if (!frame.isStreaming) {
          bindings.streaming.clear();
          bindings.setThinking("");
          bindings.replaceToolCalls({});
        }
        bindings.runningRef.current = frame.isStreaming;
        bindings.setRunning(frame.isStreaming);
        bindings.applyActivities(applyRunFlight(bindings.activitiesRef.current, frame.isStreaming));
        bindings.setIsCompacting(frame.isCompacting);
        return;
      case "stats":
        if (frame.contextUsage) bindings.setContextUsage(frame.contextUsage);
        bindings.setCacheHitRate(cacheHitRateOf(frame.tokens));
        return;
      case "models":
        bindings.setModels(frame.models);
        return;
      case "entries": {
        // Disk-tail preview is display-only: it cannot claim a terminal or
        // contribute pages/anchors to the authoritative hydration stream.
        if (frame.segment === "preview") {
          const generation = bindings.claimHistoryGeneration(connectionGeneration, false);
          if (bindings.resyncGenerationRef.current !== null
            && bindings.resyncGenerationRef.current !== generation) return;
          bindings.showHistoryPreview(frame);
          return;
        }
        // A backward warm chunk of earlier history: it never opens the pane,
        // never ends a replay, and never re-pins the viewport. Its entries
        // join the front of this binding's ordered list, which reconciles as
        // a whole so the rendered branch stays [head..., tail...].
        if (frame.segment === "head") {
          const generation = bindings.claimHistoryGeneration(connectionGeneration, false);
          if (bindings.resyncGenerationRef.current !== null
            && bindings.resyncGenerationRef.current !== generation) return;
          const accepted = bindings.acceptHistoryPage?.(frame);
          if (accepted === null) return;
          const page = accepted?.frame ?? frame;
          const warmed = accepted
            ? bindings.pageBuffer.consume(page.entries, page.historyComplete === true)
            : bindings.pageBuffer.prepend(page.entries, page.historyComplete);
          if (warmed === null) return;
          reconcileEntries(warmed, page.sessionId);
          return;
        }
        const terminal = frame.final !== false;
        const generation = bindings.claimHistoryGeneration(connectionGeneration, terminal);
        if (bindings.resyncGenerationRef.current !== null
          && bindings.resyncGenerationRef.current !== generation) return;
        const accepted = bindings.acceptHistoryPage?.(frame);
        const page = accepted?.frame ?? frame;
        if (!terminal) {
          bindings.setHistoryWarming(!accepted?.resumed);
          bindings.pageBuffer.push(page.entries);
          bindings.armHistoryStall(true);
          return;
        }
        bindings.historyLoadedRef.current = true;
        bindings.setHistoryStatus("loaded");
        if (bindings.externalRecoveryPendingRef.current) {
          bindings.externalRecoveryHistoryRef.current = true;
          completeExternalRecovery();
        }
        // Fallback for the re-sync busy marker: ready normally ends it, but
        // the matching terminal page also proves the replay landed and closes
        // its page-buffer fence.
        bindings.endResync(generation, true);
        reconcileEntries(bindings.pageBuffer.consume(page.entries, page.historyComplete), page.sessionId);
        bindings.setHistoryWarming(false);
        if (!accepted?.resumed) bindings.setRestoreVersion((version) => version + 1);
        return;
      }
      default:
        return;
    }
  };
  return handleFrame;
}
