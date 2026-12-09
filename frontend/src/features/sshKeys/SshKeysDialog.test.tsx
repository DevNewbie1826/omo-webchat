import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAppConfig } from "../../app-config";
import { I18nContext } from "../../i18n";
import { SshKeysDialog } from "./SshKeysDialog";

const existingKey = {
  name: "id_ed25519",
  type: "ssh-ed25519",
  fingerprint: "SHA256:existing",
  publicKey: "ssh-ed25519 AAAAexisting omo-webchat",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("SshKeysDialog", () => {
  let root: Root;
  let container: HTMLDivElement;
  let fetchMock: ReturnType<typeof vi.fn>;
  let keys: unknown[];
  let importResponse: Response;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    keys = [existingKey];
    importResponse = jsonResponse({ error: "passphrase_required", code: "passphrase_required" }, 400);
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), window.location.origin).pathname;
      if (path === "/api/me/ssh-keys") return jsonResponse({ keys });
      if (path === "/api/me/ssh-keys/generate") {
        const created = { name: "work", type: "ssh-ed25519", fingerprint: "SHA256:work", publicKey: "ssh-ed25519 AAAAwork omo-webchat" };
        keys = [existingKey, created];
        return jsonResponse(created, 201);
      }
      if (path === "/api/me/ssh-keys/import") return importResponse;
      if (path === "/api/me/ssh-keys/id_ed25519" && init?.method === "DELETE") {
        keys = [];
        return new Response(null, { status: 204 });
      }
      return new Response(null, { status: 404 });
    });
    vi.stubGlobal("fetch", fetchMock);
    window.localStorage.setItem("th-lang", "en");
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    window.localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function Harness() {
    const config = useAppConfig();
    return (
      <I18nContext.Provider value={config}>
        <SshKeysDialog open onClose={() => undefined} />
      </I18nContext.Provider>
    );
  }

  async function settle(): Promise<void> {
    await act(async () => {
      for (let pass = 0; pass < 4; pass += 1) {
        await Promise.all(fetchMock.mock.results.flatMap((result) => (result.type === "return" ? [result.value] : [])));
        await Promise.resolve();
      }
    });
  }

  function button(selector: string): HTMLButtonElement {
    const found = document.querySelector<HTMLButtonElement>(selector);
    if (found === null) throw new Error(`Missing ${selector}`);
    return found;
  }

  function type(element: HTMLInputElement | HTMLTextAreaElement, value: string): void {
    const prototype = element instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
    if (setter === undefined) throw new Error("value setter unavailable");
    act(() => {
      setter.call(element, value);
      element.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  function keyRows(): string[] {
    return [...document.querySelectorAll(".th-ssh-key-row h3")].map((heading) => heading.textContent ?? "");
  }

  it("lists keys, generates a named key, and shows its public key", async () => {
    await act(async () => root.render(<Harness />));
    await settle();
    expect(keyRows()).toEqual(["id_ed25519"]);
    expect(document.querySelector<HTMLTextAreaElement>(".th-ssh-key-public")?.value).toBe(existingKey.publicKey);

    await act(async () => button(".th-provider-actions button[aria-expanded]").click());
    const nameInput = document.querySelector<HTMLInputElement>(".th-ssh-key-form input[type=text]");
    if (nameInput === null) throw new Error("Missing key name input");
    type(nameInput, "work");
    await act(async () => button(".th-ssh-key-form button[type=submit]").click());
    await settle();

    const generate = fetchMock.mock.calls.find((call) => String(call[0]) === "/api/me/ssh-keys/generate");
    expect(generate?.[1]).toMatchObject({ method: "POST", body: JSON.stringify({ name: "work" }) });
    expect(keyRows()).toEqual(["id_ed25519", "work"]);
    expect(document.querySelector(".th-provider-notice[role=status]")).not.toBeNull();
    expect(document.querySelector(".th-ssh-key-form")).toBeNull();
  });

  it("explains a passphrase-protected import, then deletes a key after confirmation", async () => {
    await act(async () => root.render(<Harness />));
    await settle();

    const toggles = document.querySelectorAll<HTMLButtonElement>(".th-provider-actions button[aria-expanded]");
    await act(async () => toggles[1]?.click());
    const privateKey = document.querySelector<HTMLTextAreaElement>(".th-ssh-key-private");
    if (privateKey === null) throw new Error("Missing private key field");
    type(privateKey, "-----BEGIN OPENSSH PRIVATE KEY-----\nencrypted\n-----END OPENSSH PRIVATE KEY-----");
    await act(async () => button(".th-ssh-key-form button[type=submit]").click());
    await settle();

    expect(document.querySelector(".th-alert--error[role=alert]")).not.toBeNull();
    expect(document.querySelector<HTMLTextAreaElement>(".th-ssh-key-private")?.value).toContain("encrypted");

    await act(async () => button(".th-ssh-key-row .th-btn--danger").click());
    await act(async () => button(".th-confirm-actions .th-btn--danger").click());
    await settle();

    const removal = fetchMock.mock.calls.find((call) => String(call[0]) === "/api/me/ssh-keys/id_ed25519");
    expect(removal?.[1]).toMatchObject({ method: "DELETE" });
    expect(keyRows()).toEqual([]);
  });
});
