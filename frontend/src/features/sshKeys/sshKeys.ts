import { apiJson, apiVoid } from "../../lib/api";
import { isRecord, reqString } from "../../lib/chatWsParseFields";

export interface SshKey {
  readonly name: string;
  readonly type: string;
  readonly fingerprint: string;
  readonly publicKey: string;
}

export interface SshKeyImport {
  readonly name: string;
  readonly privateKey: string;
  readonly passphrase: string;
}

function parseSshKey(value: unknown): SshKey {
  if (!isRecord(value)) throw new TypeError("Invalid SSH key response");
  const name = reqString(value, "name");
  const type = reqString(value, "type");
  const fingerprint = reqString(value, "fingerprint");
  const publicKey = reqString(value, "publicKey");
  if (name === null || type === null || fingerprint === null || publicKey === null) {
    throw new TypeError("Invalid SSH key response");
  }
  return { name, type, fingerprint, publicKey };
}

export async function listSshKeys(signal?: AbortSignal): Promise<readonly SshKey[]> {
  const response = await apiJson<unknown>("/api/me/ssh-keys", signal === undefined ? {} : { signal });
  if (!isRecord(response) || !Array.isArray(response["keys"])) {
    throw new TypeError("Invalid SSH key list response");
  }
  return response["keys"].map(parseSshKey);
}

export async function generateSshKey(name: string): Promise<SshKey> {
  return parseSshKey(await apiJson<unknown>("/api/me/ssh-keys/generate", {
    method: "POST",
    body: name === "" ? {} : { name },
  }));
}

export async function importSshKey(request: SshKeyImport): Promise<SshKey> {
  return parseSshKey(await apiJson<unknown>("/api/me/ssh-keys/import", {
    method: "POST",
    body: {
      privateKey: request.privateKey,
      ...(request.name === "" ? {} : { name: request.name }),
      ...(request.passphrase === "" ? {} : { passphrase: request.passphrase }),
    },
  }));
}

export async function deleteSshKey(name: string): Promise<void> {
  await apiVoid(`/api/me/ssh-keys/${encodeURIComponent(name)}`, { method: "DELETE" });
}
