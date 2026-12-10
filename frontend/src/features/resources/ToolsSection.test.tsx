import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAppConfig } from "../../app-config";
import { I18nContext } from "../../i18n";
import { ToolsSection } from "./ToolsSection";

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("ToolsSection", () => {
  let root: Root;
  let container: HTMLDivElement;
  let fetchMock: ReturnType<typeof vi.fn>;
  let tools: { name: string; size: number; symlink?: boolean }[];
  let fetchResponse: () => Response;
  let dirty: boolean[];

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    tools = [{ name: "rg", size: 2048 }, { name: "node", size: 40, symlink: true }];
    dirty = [];
    fetchResponse = () => {
      tools = [...tools, { name: "jq", size: 10 }];
      return jsonResponse({ name: "jq", size: 10 }, 201);
    };
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), window.location.origin).pathname;
      const method = init?.method ?? "GET";
      if (path === "/api/me/tools" && method === "GET") return jsonResponse({ tools });
      if (path === "/api/me/tools" && method === "POST") {
        const form = init?.body;
        if (!(form instanceof FormData)) throw new Error("upload must be multipart");
        const name = String(form.get("name") ?? (form.get("file") as File).name);
        tools = [...tools, { name, size: 3 }];
        return jsonResponse({ name, size: 3 }, 201);
      }
      if (path === "/api/me/tools/fetch") return fetchResponse();
      if (path === "/api/me/tools/rg" && method === "DELETE") {
        tools = tools.filter((tool) => tool.name !== "rg");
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
        <ToolsSection active onDirtyChange={(value) => dirty.push(value)} />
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

  async function render(): Promise<void> {
    await act(async () => root.render(<Harness />));
    await settle();
  }

  function input(label: string): HTMLInputElement {
    const found = document.querySelector<HTMLInputElement>(`input[aria-label="${label}"]`);
    if (found === null) throw new Error(`Missing input ${label}`);
    return found;
  }

  function button(text: string): HTMLButtonElement {
    const found = [...document.querySelectorAll<HTMLButtonElement>("button")].find((item) => item.textContent === text);
    if (found === undefined) throw new Error(`Missing button ${text}`);
    return found;
  }

  function type(element: HTMLInputElement, value: string): void {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    if (setter === undefined) throw new Error("value setter unavailable");
    act(() => {
      setter.call(element, value);
      element.dispatchEvent(new Event("input", { bubbles: true }));
    });
  }

  function chooseFile(file: File): void {
    const fileInput = input("Program file");
    Object.defineProperty(fileInput, "files", { configurable: true, value: [file] });
    act(() => {
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    });
  }

  function rows(): string[] {
    return [...document.querySelectorAll(".th-resource-tools .th-resource-row")].map((row) =>
      `${row.querySelector("strong")?.textContent ?? ""} ${row.querySelector(".th-admin-resource-status")?.textContent ?? ""}`);
  }

  function alertText(): string | null {
    return document.querySelector(".th-resource-tools .th-alert--error")?.textContent ?? null;
  }

  it("lists tools with size or link, uploads with the name sent before the file", async () => {
    await render();
    expect(rows()).toEqual(["rg 2.0 KB", "node Link"]);

    chooseFile(new File(["ELF"], "jq-linux-amd64"));
    type(input("Name for the uploaded program"), "jq");
    expect(dirty.at(-1)).toBe(true);
    await act(async () => button("Upload program").click());
    await settle();

    const upload = fetchMock.mock.calls.find((call) => String(call[0]) === "/api/me/tools" && call[1]?.method === "POST");
    const form = upload?.[1]?.body as FormData;
    expect([...form.keys()]).toEqual(["name", "file"]);
    expect(form.get("name")).toBe("jq");
    expect(rows()).toContain("jq 3 B");
    expect(document.querySelector(".th-resource-tools [role=status]")?.textContent).toBe("Installed jq.");
    expect(input("Name for the uploaded program").value).toBe("");
    expect(dirty.at(-1)).toBe(false);
  });

  it("downloads from a URL, then explains a server-side failure", async () => {
    await render();
    type(input("Download URL"), "https://example.com/jq");
    await act(async () => button("Download program").click());
    await settle();

    const download = fetchMock.mock.calls.find((call) => String(call[0]) === "/api/me/tools/fetch");
    expect(download?.[1]).toMatchObject({ method: "POST", body: JSON.stringify({ url: "https://example.com/jq" }) });
    expect(rows()).toContain("jq 10 B");
    expect(input("Download URL").value).toBe("");

    fetchResponse = () => jsonResponse({ error: "tool_too_large", code: "tool_too_large" }, 413);
    type(input("Download URL"), "https://example.com/huge");
    await act(async () => button("Download program").click());
    await settle();
    expect(alertText()).toBe("The program is larger than 256 MB.");
    expect(input("Download URL").value).toBe("https://example.com/huge");
  });

  it("rejects an unsafe name locally and removes a tool after confirmation", async () => {
    await render();
    type(input("Download URL"), "https://example.com/x");
    type(input("Name for the downloaded program"), "../evil");
    await act(async () => button("Download program").click());
    await settle();
    expect(alertText()).toContain("starts with a letter or digit");
    expect(fetchMock.mock.calls.some((call) => String(call[0]) === "/api/me/tools/fetch")).toBe(false);

    await act(async () => button("Remove rg").click());
    await act(async () => button("Remove program").click());
    await settle();
    const removal = fetchMock.mock.calls.find((call) => String(call[0]) === "/api/me/tools/rg");
    expect(removal?.[1]).toMatchObject({ method: "DELETE" });
    expect(rows()).toEqual(["node Link"]);
  });
});
