import { apiJson, apiRaw, apiVoid } from "../../lib/api";
import { isRecord, optBoolean, reqNumber, reqString } from "../../lib/chatWsParseFields";

export interface Tool {
  readonly name: string;
  readonly size: number;
  readonly symlink: boolean;
}

/** Mirrors accounts.ValidToolName: no dot-files, separators or spaces. */
export const TOOL_NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$/;

function parseTool(value: unknown): Tool {
  if (!isRecord(value)) throw new TypeError("Invalid tool response");
  const name = reqString(value, "name");
  const size = reqNumber(value, "size");
  const symlink = optBoolean(value, "symlink");
  if (name === null || size === null || symlink === null) throw new TypeError("Invalid tool response");
  return { name, size, symlink: symlink ?? false };
}

export async function listTools(signal?: AbortSignal): Promise<readonly Tool[]> {
  const response = await apiJson<unknown>("/api/me/tools", signal === undefined ? {} : { signal });
  if (!isRecord(response) || !Array.isArray(response["tools"])) {
    throw new TypeError("Invalid tool list response");
  }
  return response["tools"].map(parseTool);
}

export async function uploadTool(name: string, file: File): Promise<Tool> {
  const form = new FormData();
  // The server streams the file part, so the name must come first.
  if (name !== "") form.append("name", name);
  form.append("file", file);
  const response = await apiRaw("/api/me/tools", { method: "POST", body: form });
  return parseTool(await response.json());
}

export async function fetchTool(url: string, name: string): Promise<Tool> {
  return parseTool(await apiJson<unknown>("/api/me/tools/fetch", {
    method: "POST",
    body: name === "" ? { url } : { url, name },
  }));
}

export async function removeTool(name: string): Promise<void> {
  await apiVoid(`/api/me/tools/${encodeURIComponent(name)}`, { method: "DELETE" });
}
