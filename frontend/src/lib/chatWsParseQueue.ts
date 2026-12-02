import type { ChatServerFrame } from "./chatWs";
import type { QueueEngine, QueueEngineOrderedItem, QueueItem } from "./contract/types_gen";
import { parseAttributionText } from "./chatWsParseAttribution";
import {
  isRecord,
  mapRecords,
  optString,
  reqBoolean,
  reqNumber,
  reqString,
} from "./chatWsParseFields";

type ParsedQueueEngineOrderedItem = QueueEngineOrderedItem & {
  readonly authorId?: string;
  readonly authorName?: string;
};

function parseQueueItem(record: Record<string, unknown>): QueueItem | null {
  const id = reqString(record, "id");
  const text = reqString(record, "text");
  const hasImage = reqBoolean(record, "hasImage");
  const createdAt = reqNumber(record, "createdAt");
  const requestId = optString(record, "requestId");
  const authorId = optString(record, "authorId");
  if (id === null || text === null || hasImage === null || createdAt === null || requestId === null || authorId === null) return null;
  const attribution = parseAttributionText(text);
  return {
    id,
    text: attribution?.text ?? text,
    hasImage,
    createdAt,
    ...(requestId !== undefined ? { requestId } : {}),
    ...(authorId !== undefined ? { authorId } : {}),
  };
}

function parseQueueEngine(value: unknown): QueueEngine | null {
  if (!isRecord(value)) return null;
  const pendingMessageCount = reqNumber(value, "pendingMessageCount");
  const ordered = mapRecords(value["ordered"], (record): ParsedQueueEngineOrderedItem | null => {
    const text = reqString(record, "text");
    const mode = record["mode"];
    if (text === null) return null;
    if (mode !== "followUp" && mode !== "steer") return null;
    const attribution = parseAttributionText(text);
    return attribution === null
      ? { text, mode }
      : {
        text: attribution.text,
        mode,
        authorId: attribution.authorId,
        authorName: attribution.authorName,
      };
  });
  if (pendingMessageCount === null || ordered === null) return null;
  return { pendingMessageCount, ordered };
}

export function parseQueueFrame(msg: Record<string, unknown>, sessionId: string | null): ChatServerFrame | null {
  if (sessionId === null) return null;
  const revision = reqNumber(msg, "revision");
  const items = mapRecords(msg["items"], parseQueueItem);
  const engine = parseQueueEngine(msg["engine"]);
  if (revision === null || items === null || engine === null) return null;
  return { type: "queue", sessionId, revision, items, engine };
}
