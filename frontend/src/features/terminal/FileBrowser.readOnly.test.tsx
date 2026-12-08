import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext } from "../../i18n";
import { FileBrowser } from "./FileBrowser";
import { fsList, fsRead, fsWrite, uploadFiles } from "./terminal";
import type { FsList } from "./terminal";
import { i18n } from "./fileBrowserTestSupport";

vi.mock("./terminal", () => ({
  downloadUrl: (path: string) => `/download?path=${path}`,
  fsList: vi.fn(),
  fsRead: vi.fn(),
  fsWrite: vi.fn(),
  uploadFiles: vi.fn(),
}));

describe("FileBrowser follower read-only mode", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    vi.mocked(fsList).mockResolvedValue({
      path: "/work",
      parent: null,
      entries: [{ name: "notes.txt", isDir: false, size: 8, modTime: "2026-12-02T12:00:00Z" }],
    } satisfies FsList);
    vi.mocked(fsRead).mockResolvedValue({ content: "read only", size: 9 });
    vi.mocked(fsWrite).mockResolvedValue(undefined);
    vi.mocked(uploadFiles).mockResolvedValue(undefined);
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);

    await act(async () => {
      root.render(
        <I18nContext.Provider value={i18n}>
          <FileBrowser
            path="/work"
            wsId="workspace-1"
            tmId="chat-1"
            readOnly
            onClose={() => undefined}
            notify={() => undefined}
            width={320}
            onWidthChange={() => undefined}
          />
        </I18nContext.Provider>,
      );
    });
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("allows reading and opening files without exposing write controls", async () => {
    await act(async () => {
      await Promise.resolve();
    });

    expect(container.querySelector(".th-files-choose")).toBeNull();
    expect(container.querySelector('input[type="file"]')).toBeNull();

    const file = container.querySelector<HTMLButtonElement>('[data-file-path="/work/notes.txt"]');
    if (!file) throw new Error("expected readable file row");
    act(() => file.click());
    await act(async () => {
      await Promise.resolve();
    });

    const editor = container.querySelector<HTMLTextAreaElement>(".th-editor-area");
    expect(editor?.value).toBe("read only");
    expect(editor?.readOnly).toBe(true);
    expect(container.querySelector(".th-editor-save")).toBeNull();
  });

  it("never writes file contents or uploads through the read-only surface", async () => {
    const panel = container.querySelector<HTMLElement>(".th-files");
    if (!panel) throw new Error("expected file browser");
    const drop = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(drop, "dataTransfer", {
      value: { files: [new File(["blocked"], "blocked.txt", { type: "text/plain" })] },
    });
    act(() => panel.dispatchEvent(drop));
    await act(async () => {
      await Promise.resolve();
    });

    expect(fsWrite).not.toHaveBeenCalled();
    expect(uploadFiles).not.toHaveBeenCalled();
  });
});
