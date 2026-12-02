import { apiJson, apiRaw, apiVoid, qs } from "../../lib/api";
import { currentUserIsAdmin, isAdmin } from "../auth/auth";
import type { ChatProvider, Terminal } from "../workspace/workspace";

type FsRoute = "browse" | "list" | "download" | "read" | "search" | "write" | "mkdir";

function fsUrl(route: FsRoute, path: string, wsId?: string, admin = currentUserIsAdmin()): string {
  const prefix = wsId && !admin
    ? `/api/workspaces/${encodeURIComponent(wsId)}/fs`
    : "/api/fs";
  return `${prefix}/${route}${route === "mkdir" ? "" : qs({ path })}`;
}

async function projectFsUrl(route: FsRoute, path: string, wsId?: string): Promise<string> {
  const admin = wsId === undefined ? true : await isAdmin();
  return fsUrl(route, path, wsId, admin);
}

export async function createTerminal(
  wsId: string,
  name: string,
  provider: ChatProvider,
): Promise<Terminal> {
  return apiJson<Terminal>(`/api/workspaces/${encodeURIComponent(wsId)}/chats`, {
    method: "POST",
    body: { name, provider },
  });
}

export async function deleteTerminal(wsId: string, tmId: string): Promise<void> {
  await apiVoid(
    `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(tmId)}`,
    { method: "DELETE" },
  );
}

export async function renameTerminal(wsId: string, tmId: string, name: string): Promise<Terminal> {
  return apiJson<Terminal>(
    `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(tmId)}`,
    { method: "PATCH", body: { name } },
  );
}

export async function uploadFiles(wsId: string, tmId: string, files: readonly File[]): Promise<void> {
  const form = new FormData();
  for (const file of files) form.append("files", file, file.name);
  await apiRaw(
    `/api/workspaces/${encodeURIComponent(wsId)}/chats/${encodeURIComponent(tmId)}/upload`,
    { method: "POST", body: form },
  );
}

export interface FsEntry {
  readonly name: string;
  readonly isDir: boolean;
  readonly size: number;
  readonly modTime: string;
}

export interface FsList {
  readonly path: string;
  readonly parent: string | null;
  readonly entries: readonly FsEntry[];
}

export async function fsList(path: string, wsId?: string): Promise<FsList> {
  return apiJson<FsList>(await projectFsUrl("list", path, wsId));
}

export interface FsBrowse {
  readonly path: string;
  readonly parent: string | null;
  readonly dirs: readonly string[];
}

export async function fsBrowse(path: string, wsId?: string): Promise<FsBrowse> {
  return apiJson<FsBrowse>(await projectFsUrl("browse", path, wsId));
}

export interface FsCreatedFolder {
  readonly path: string;
}

export async function fsCreateFolder(parent: string, name: string, wsId?: string): Promise<FsCreatedFolder> {
  return apiJson<FsCreatedFolder>(await projectFsUrl("mkdir", parent, wsId), {
    method: "POST",
    body: { path: parent, name },
  });
}

export function downloadUrl(path: string, wsId?: string): string {
  return fsUrl("download", path, wsId);
}

export interface FsFile {
  readonly content: string;
  readonly size: number;
}

export async function fsRead(path: string, wsId?: string): Promise<FsFile> {
  return apiJson<FsFile>(await projectFsUrl("read", path, wsId));
}

export async function fsWrite(path: string, content: string, wsId?: string): Promise<void> {
  await apiVoid(await projectFsUrl("write", path, wsId), {
    method: "POST",
    body: { content },
  });
}
