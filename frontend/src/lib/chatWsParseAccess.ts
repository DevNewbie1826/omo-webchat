import type { AccessChangedFrame } from "./contract/types_gen";
import { isRecord, reqString } from "./chatWsParseFields";
import { parseServerFrame } from "./contract/types_gen";

export function parseAccessChangedFrame(msg: unknown): AccessChangedFrame | null {
  if (!isRecord(msg) || msg["type"] !== "access.changed" || parseServerFrame(msg) === null) return null;
  const wsId = reqString(msg, "wsId");
  const role = reqString(msg, "role");
  if (wsId === null || wsId.length === 0 || role === null) return null;
  switch (role) {
    case "owner":
    case "editor":
    case "follower":
      return { type: "access.changed", wsId, role };
    default:
      return null;
  }
}
