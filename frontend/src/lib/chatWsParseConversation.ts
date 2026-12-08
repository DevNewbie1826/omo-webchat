import type { ChatServerFrame } from "./chatWs";
import { parseAttributionText } from "./chatWsParseAttribution";
import {
  isRecord,
  optBoolean,
  optString,
  parseAssistantDelta,
  parseAssistantMessage,
  parseToolPayload,
  reqBoolean,
  reqString,
  sanitizeJson,
} from "./chatWsParseFields";

type ConversationFrameType = "ready" | "chat.name" | "messageDelta" | "message" | "tool";

/**
 * Conversation-lifecycle frames, built field-by-field into the generated
 * contract members. chat.name keeps the v1 client origin union ("auto" |
 * "provider"): the workspace title callback in features/ is typed to exactly
 * that pair, and any other origin never reached the UI in v1 either.
 */
export function parseConversationFrame(
  type: ConversationFrameType,
  msg: Record<string, unknown>,
  sessionId: string | null,
): ChatServerFrame | null {
  switch (type) {
    case "ready": {
      if (sessionId === null) return null;
      const piSessionId = msg["piSessionId"];
      if (typeof piSessionId !== "string" && piSessionId !== null) return null;
      const resumed = reqBoolean(msg, "resumed");
      const bindingId = optString(msg, "bindingId");
      if (resumed === null || bindingId === null) return null;
      return { type: "ready", sessionId, piSessionId, resumed, ...(bindingId === undefined ? {} : { bindingId }) };
    }
    case "chat.name": {
      if (sessionId === null) return null;
      const name = reqString(msg, "name");
      if (name === null) return null;
      const origin = optString(msg, "origin");
      if (origin === null) return null;
      if (origin !== undefined && origin !== "auto" && origin !== "user" && origin !== "provider") return null;
      return {
        type: "chat.name",
        sessionId,
        name,
        origin: origin ?? "auto",
      };
    }
    case "messageDelta": {
      if (sessionId === null) return null;
      const delta = isRecord(msg["delta"]) ? parseAssistantDelta(msg["delta"]) : null;
      if (delta === null) return null;
      const messageId = optString(msg, "messageId");
      if (messageId === null) return null;
      return { type: "messageDelta", sessionId, ...(messageId !== undefined ? { messageId } : {}), delta };
    }
    case "message": {
      if (sessionId === null) return null;
      const message = isRecord(msg["message"]) ? parseAssistantMessage(msg["message"]) : null;
      if (message === null) return null;
      if (message.role === "user" && message.blocks !== undefined) {
        const blocks = [...message.blocks];
        for (const [index, block] of blocks.entries()) {
          if (block.kind !== "text" || block.text === undefined) continue;
          const attribution = parseAttributionText(block.text);
          if (attribution === null) continue;
          blocks[index] = { ...block, text: attribution.text };
          return {
            type: "message",
            sessionId,
            message: {
              ...message,
              authorId: attribution.authorId,
              authorName: attribution.authorName,
              blocks,
            },
          };
        }
      }
      return { type: "message", sessionId, message };
    }
    case "tool": {
      if (sessionId === null) return null;
      const toolCallId = reqString(msg, "toolCallId");
      const toolName = reqString(msg, "toolName");
      const phase = msg["phase"];
      if (toolCallId === null || toolName === null) return null;
      if (phase !== "start" && phase !== "update" && phase !== "end") return null;
      const partial = parseToolPayload(msg["partial"]);
      const result = parseToolPayload(msg["result"]);
      const isError = optBoolean(msg, "isError");
      const args = msg["args"];
      if (partial === null || result === null || isError === null) return null;
      return {
        type: "tool",
        sessionId,
        toolCallId,
        toolName,
        phase,
        ...(args !== undefined ? { args: sanitizeJson(args) } : {}),
        ...(partial !== undefined ? { partial } : {}),
        ...(result !== undefined ? { result } : {}),
        ...(isError !== undefined ? { isError } : {}),
      };
    }
  }
}
