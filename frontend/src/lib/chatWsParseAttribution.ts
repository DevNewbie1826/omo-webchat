import type { JsonValue } from "./contract/types_gen";
import { isRecord, sanitizeJson } from "./chatWsParseFields";

const attributionLine = /^⟦from:([^|⟦⟧\r\n]*)\|([^|⟦⟧\r\n]+)⟧\n/;

export function parseAttributionText(
  text: string,
): { readonly authorId: string; readonly authorName: string; readonly text: string } | null {
  const match = attributionLine.exec(text);
  if (match === null) return null;
  const authorName = match[1];
  const authorId = match[2];
  if (authorName === undefined || authorId === undefined) return null;
  return { authorId, authorName, text: text.slice(match[0].length) };
}

export function parseUserEntryAttribution(value: unknown): JsonValue {
  const entry = sanitizeJson(value);
  if (!isRecord(entry)) return entry;
  const unattributed: Record<string, unknown> = { ...entry };
  delete unattributed["authorId"];
  delete unattributed["authorName"];
  const message = entry["message"];
  if (!isRecord(message) || message["role"] !== "user") return sanitizeJson(unattributed);
  const content = message["content"];
  if (typeof content === "string") {
    const parsed = parseAttributionText(content);
    if (parsed === null) return sanitizeJson(unattributed);
    return sanitizeJson({
      ...unattributed,
      authorId: parsed.authorId,
      authorName: parsed.authorName,
      message: { ...message, content: parsed.text },
    });
  }
  if (!Array.isArray(content)) return sanitizeJson(unattributed);
  let author: { readonly authorId: string; readonly authorName: string } | null = null;
  const stripped: unknown[] = [];
  for (const block of content) {
    if (author === null && isRecord(block) && block["type"] === "text" && typeof block["text"] === "string") {
      const parsed = parseAttributionText(block["text"]);
      if (parsed !== null) {
        author = { authorId: parsed.authorId, authorName: parsed.authorName };
        stripped.push({ ...block, text: parsed.text });
        continue;
      }
    }
    stripped.push(block);
  }
  if (author === null) return sanitizeJson(unattributed);
  return sanitizeJson({
    ...unattributed,
    authorId: author.authorId,
    authorName: author.authorName,
    message: { ...message, content: stripped },
  });
}
