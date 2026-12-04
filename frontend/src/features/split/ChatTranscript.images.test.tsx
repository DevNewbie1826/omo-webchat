import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { I18nContext, translate, type I18nValue } from "../../i18n";
import type { ContentBlock } from "../../lib/chatWs";
import { clearChatMediaCache, type ChatMediaSource } from "../../lib/chatMedia";
import { completeModalExits } from "../../components/modalExitTestSupport";
import { ChatTranscript } from "./ChatTranscript";
import type { ToolEntry } from "./chatSessionTypes";

const PNG_DATA = "iVBORw0KGgo=";

/** Manually-driven IntersectionObserver: tests decide when an element "enters
 * the viewport" by calling intersect(true) on the instance they care about. */
class MockIntersectionObserver {
	static instances: MockIntersectionObserver[] = [];

	readonly observed: Element[] = [];
	private readonly callback: IntersectionObserverCallback;

	constructor(callback: IntersectionObserverCallback) {
		this.callback = callback;
		MockIntersectionObserver.instances.push(this);
	}

	observe(target: Element): void {
		this.observed.push(target);
	}

	unobserve(target: Element): void {
		const index = this.observed.indexOf(target);
		if (index >= 0) this.observed.splice(index, 1);
	}

	disconnect(): void {
		this.observed.splice(0, this.observed.length);
	}

	intersect(isIntersecting: boolean): void {
		this.callback(
			this.observed.map((target) => ({ target, isIntersecting }) as IntersectionObserverEntry),
			this as unknown as IntersectionObserver,
		);
	}
}

function lastObserver(): MockIntersectionObserver {
	const instance = MockIntersectionObserver.instances.at(-1);
	if (instance === undefined) throw new Error("no IntersectionObserver was created");
	return instance;
}

const baseProps = {
	streaming: "",
	thinking: "",
	toolCalls: {} as Readonly<Record<string, ToolEntry>>,
	doneReason: null,
	error: "",
	restoreVersion: 0,
	focused: false,
	historyLoaded: true,
	mediaSource: { wsId: "ws-1", chatId: "chat-1" },
};

const i18n: I18nValue = {
	lang: "en",
	setLang: () => undefined,
	font: "system",
	setFont: () => undefined,
	fontSize: 13,
	setFontSize: () => undefined,
	t: (key, vars) => translate("en", key, vars),
};

function messageItem(blocks: readonly ContentBlock[], id?: string) {
	return { kind: "message" as const, message: { ...(id === undefined ? {} : { id }), role: "assistant", blocks, ts: 0 } };
}

function okImageResponse() {
	return {
		ok: true,
		status: 200,
		statusText: "OK",
		blob: async () => new Blob(["png-bytes"], { type: "image/png" }),
	} as Response;
}

function errorResponse() {
	return {
		ok: false,
		status: 500,
		statusText: "Internal Server Error",
		json: async () => ({ error: "boom" }),
		text: async () => "{\"error\":\"boom\"}",
	} as Response;
}

describe("ChatTranscript preserved image blocks", () => {
	let root: Root;
	let container: HTMLDivElement;
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
		clearChatMediaCache();
		fetchMock = vi.fn(async () => okImageResponse());
		vi.stubGlobal("fetch", fetchMock);
		URL.createObjectURL = vi.fn(() => "blob:mock-media");
		MockIntersectionObserver.instances.length = 0;
		vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(async () => {
		await act(async () => {
			root.unmount();
		});
		container.remove();
		vi.unstubAllGlobals();
	});

	it("renders an inline data image block as an <img> with a data URI and never fetches", () => {
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript
						{...baseProps}
						items={[messageItem([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }])]}
					/>
				</I18nContext.Provider>,
			);
		});
		const img = container.querySelector<HTMLImageElement>("img.th-chat-image");
		expect(img).not.toBeNull();
		expect(img?.getAttribute("src")).toBe(`data:image/png;base64,${PNG_DATA}`);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("gives the open image zoom dialog an accessible name", () => {
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript
						{...baseProps}
						items={[messageItem([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }])]}
					/>
				</I18nContext.Provider>,
			);
		});
		act(() => {
			container.querySelector<HTMLButtonElement>(".th-chat-image-button")?.click();
		});
		const dialog = document.body.querySelector<HTMLElement>('[role="dialog"]');
		expect(dialog).not.toBeNull();
		const labelledBy = dialog?.getAttribute("aria-labelledby");
		expect(labelledBy).not.toBeNull();
		expect(labelledBy).toEqual(expect.any(String));
		const title = document.getElementById(labelledBy as string);
		expect(title?.textContent).toBe(translate("en", "chat.imageZoomTitle"));
	});

	it("fetches a collapsed card's image_ref on viewport entry and caches it across collapse, expand, and remount", async () => {
		const block: ContentBlock = {
			kind: "tool",
			id: "t1",
			name: "screenshot",
			text: "captured",
			mimeType: "image/png",
			byteLength: 12595,
			ref: { toolCallId: "t1", contentIndex: 0 },
		};
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem([block], "entry-image")]} />
				</I18nContext.Provider>,
			);
		});
		// Collapsed card: the image element mounts (pending frame) and observes
		// the viewport, but an unentered element requests nothing.
		expect(fetchMock).not.toHaveBeenCalled();
		expect(container.querySelector("img.th-chat-image")).toBeNull();
		expect(MockIntersectionObserver.instances).toHaveLength(1);

		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t1&contentIndex=0",
		);
		const img = container.querySelector<HTMLImageElement>("img.th-chat-image");
		expect(img?.getAttribute("src")).toBe("blob:mock-media");
		const originalRow = img?.closest(".th-chat-row");
		expect(originalRow?.getAttribute("data-entry-key")).toBe("message:entry-image");

		// Reconstructed entries with the same id retain the row and image DOM.
		// The media cache remains keyed per (toolCallId, contentIndex).
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem([block], "entry-image")]} restoreVersion={1} />
				</I18nContext.Provider>,
			);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(container.querySelector("img.th-chat-image")).not.toBeNull();
		expect(container.querySelector("img.th-chat-image")).toBe(img);
		expect(container.querySelector("img.th-chat-image")?.closest(".th-chat-row")).toBe(originalRow);

		// A committed collapse keeps the image visible; re-expanding never
		// refetches — the disclosure no longer gates the media DOM.
		const collapsedHead = container.querySelector<HTMLButtonElement>(".th-tool-head");
		await act(async () => {
			collapsedHead?.click();
		});
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
		const reopenedHead = container.querySelector<HTMLButtonElement>(".th-tool-head");
		await act(async () => {
			reopenedHead?.click();
		});
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// A full unmount/remount into a fresh root is also served from the
		// page-lifetime cache once the remounted image enters the viewport.
		await act(async () => {
			root.unmount();
		});
		root = createRoot(container);
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem([block], "entry-image")]} />
				</I18nContext.Provider>,
			);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
	});

	it("fetches each distinct workspace, chat, or ref coordinate independently", async () => {
		const block: ContentBlock = {
			kind: "tool",
			id: "t-coord",
			name: "screenshot",
			text: "captured",
			ref: { toolCallId: "t-coord", contentIndex: 0 },
		};
		const renderWith = (mediaSource: ChatMediaSource) => {
			act(() => {
				root.render(
					<I18nContext.Provider value={i18n}>
						<ChatTranscript {...baseProps} mediaSource={mediaSource} items={[messageItem([block])]} />
					</I18nContext.Provider>,
				);
			});
		};
		renderWith({ wsId: "ws-1", chatId: "chat-1" });
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-coord&contentIndex=0",
		);

		// The same ref under another workspace or chat is a different cache
		// coordinate: each fetches independently of the cached promise.
		renderWith({ wsId: "ws-2", chatId: "chat-1" });
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(fetchMock.mock.calls[1]?.[0]).toBe(
			"/api/workspaces/ws-2/chats/chat-1/media?toolCallId=t-coord&contentIndex=0",
		);
		renderWith({ wsId: "ws-2", chatId: "chat-2" });
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(3);
		expect(fetchMock.mock.calls[2]?.[0]).toBe(
			"/api/workspaces/ws-2/chats/chat-2/media?toolCallId=t-coord&contentIndex=0",
		);

		// A second result image of the same call — a different ref coordinate
		// (contentIndex) — fetches on its own when it becomes visible too.
		const nextBlock: ContentBlock = {
			kind: "image_ref",
			mimeType: "image/png",
			ref: { toolCallId: "t-coord", contentIndex: 1 },
		};
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript
						{...baseProps}
						mediaSource={{ wsId: "ws-2", chatId: "chat-2" }}
						items={[messageItem([block, nextBlock])]}
					/>
				</I18nContext.Provider>,
			);
		});
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(4);
		expect(fetchMock.mock.calls[3]?.[0]).toBe(
			"/api/workspaces/ws-2/chats/chat-2/media?toolCallId=t-coord&contentIndex=1",
		);
	});

	it("shows the mimeType + byteLength fallback when the media fetch fails", async () => {
		fetchMock.mockImplementation(async () => errorResponse());
		const block: ContentBlock = {
			kind: "tool",
			id: "t2",
			name: "screenshot",
			text: "captured",
			mimeType: "image/png",
			byteLength: 12595,
			ref: { toolCallId: "t2", contentIndex: 1 },
		};
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem([block])]} />
				</I18nContext.Provider>,
			);
		});
		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const fallback = container.querySelector(".th-chat-image-unavailable");
		expect(fallback).not.toBeNull();
		expect(fallback?.textContent).toContain("image/png");
		expect(fallback?.textContent).toContain("12.3 KB");
		expect(fallback?.textContent).toContain(translate("en", "chat.imageUnavailable"));
		expect(container.querySelector("img.th-chat-image")).toBeNull();
	});

	it("fetches a standalone image_ref block when it enters the viewport (it is the visible content)", async () => {
		const block: ContentBlock = {
			kind: "image_ref",
			mimeType: "image/jpeg",
			byteLength: 2048,
			ref: { toolCallId: "t9", contentIndex: 0 },
		};
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem([block])]} />
				</I18nContext.Provider>,
			);
		});
		expect(fetchMock).not.toHaveBeenCalled();
		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t9&contentIndex=0",
		);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe(
			"blob:mock-media",
		);
	});

	it("renders live media inside the existing disclosure of a transcript-anchored invocation", async () => {
		// The engine can anchor the invocation first: the assistant toolCall
		// block lands in the transcript before the tool/result frames. The
		// live entry then carries the result media; the anchored card's own
		// disclosure must surface it (the live region excludes anchored ids),
		// or expanding the single card issues zero media requests.
		const block: ContentBlock = {
			kind: "toolCall",
			id: "t-anchored",
			name: "screenshot",
			arguments: { target: "viewport" },
		};
		const liveEntry: ToolEntry = {
			toolName: "screenshot",
			phase: "end",
			text: "captured",
			isError: false,
			media: [{ ref: { toolCallId: "t-anchored", contentIndex: 0 } }],
		};
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript
						{...baseProps}
						toolCalls={{ "t-anchored": liveEntry }}
						items={[messageItem([block])]}
					/>
				</I18nContext.Provider>,
			);
		});
		// Exactly one card for the logical call; untouched and completed it
		// stays collapsed and fetches nothing until the image is visible.
		expect(container.querySelectorAll(".th-tool[data-tool-call-id='t-anchored']")).toHaveLength(1);
		expect(container.querySelector<HTMLButtonElement>(".th-tool-head")?.getAttribute("aria-expanded")).toBe("false");
		expect(fetchMock).not.toHaveBeenCalled();

		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-anchored&contentIndex=0",
		);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");

		// Expanding the card adds no second card and no refetch.
		const head = container.querySelector<HTMLButtonElement>(".th-tool-head");
		await act(async () => {
			head?.click();
		});
		expect(container.querySelectorAll(".th-tool[data-tool-call-id='t-anchored']")).toHaveLength(1);
		expect(container.querySelectorAll("img.th-chat-image")).toHaveLength(1);
		expect(fetchMock).toHaveBeenCalledTimes(1);
	});

	it("keeps additional result images inside their tool disclosure, visible while collapsed", async () => {
		// The restored form of a multi-image result: the first image folds onto
		// the tool block, additional images are stored as standalone blocks
		// after it. All render while the disclosure is collapsed; only the ref
		// image waits for the viewport to request its bytes.
		const blocks: readonly ContentBlock[] = [
			{
				kind: "tool",
				id: "t-multi",
				name: "gallery",
				text: "two images",
				data: PNG_DATA,
				mimeType: "image/png",
			},
			{
				kind: "image_ref",
				mimeType: "image/jpeg",
				byteLength: 2048,
				ref: { toolCallId: "t-multi", contentIndex: 1 },
			},
		];
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem(blocks)]} />
				</I18nContext.Provider>,
			);
		});
		const collapsedImages = container.querySelectorAll<HTMLImageElement>("img.th-chat-image");
		expect(collapsedImages).toHaveLength(1);
		expect(collapsedImages[0]?.getAttribute("src")).toBe(`data:image/png;base64,${PNG_DATA}`);
		expect(fetchMock).not.toHaveBeenCalled();

		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		const images = container.querySelectorAll<HTMLImageElement>("img.th-chat-image");
		expect(images).toHaveLength(2);
		expect(images[0]?.getAttribute("src")).toBe(`data:image/png;base64,${PNG_DATA}`);
		expect(images[1]?.getAttribute("src")).toBe("blob:mock-media");
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-multi&contentIndex=1",
		);
	});
});

describe("ChatTranscript image zoom modal", () => {
	let root: Root;
	let container: HTMLDivElement;
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
		clearChatMediaCache();
		fetchMock = vi.fn(async () => okImageResponse());
		vi.stubGlobal("fetch", fetchMock);
		URL.createObjectURL = vi.fn(() => "blob:mock-media");
		MockIntersectionObserver.instances.length = 0;
		vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(async () => {
		await act(async () => {
			root.unmount();
		});
		container.remove();
		vi.unstubAllGlobals();
	});

	function renderBlocks(blocks: readonly ContentBlock[]): void {
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem(blocks)]} />
				</I18nContext.Provider>,
			);
		});
	}

	const dialog = () => document.body.querySelector<HTMLElement>("[role='dialog']");
	const dialogImage = () => dialog()?.querySelector<HTMLImageElement>("img") ?? null;
	const zoomTrigger = () => container.querySelector<HTMLButtonElement>(".th-chat-image-button");

	async function clickTrigger(): Promise<HTMLButtonElement> {
		const trigger = zoomTrigger();
		expect(trigger).not.toBeNull();
		trigger!.focus();
		await act(async () => {
			trigger!.click();
		});
		return trigger!;
	}

	it("opens a dialog with the same src when an inline image is activated", async () => {
		renderBlocks([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }]);
		const expected = `data:image/png;base64,${PNG_DATA}`;
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe(expected);
		expect(dialog()).toBeNull();

		await clickTrigger();
		expect(dialog()).not.toBeNull();
		expect(dialog()?.getAttribute("aria-modal")).toBe("true");
		expect(dialogImage()?.getAttribute("src")).toBe(expected);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("opens a dialog with the same cached object URL from a collapsed card's referenced image", async () => {
		renderBlocks([
			{
				kind: "tool",
				id: "t-zoom-ref",
				name: "screenshot",
				text: "captured",
				mimeType: "image/png",
				ref: { toolCallId: "t-zoom-ref", contentIndex: 0 },
			},
		]);
		// The card stays collapsed the whole time.
		expect(container.querySelector<HTMLButtonElement>(".th-tool-head")?.getAttribute("aria-expanded")).toBe("false");
		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");

		await clickTrigger();
		expect(dialog()).not.toBeNull();
		expect(dialogImage()?.getAttribute("src")).toBe("blob:mock-media");
		// Collapsed state untouched by opening the zoom.
		expect(container.querySelector<HTMLButtonElement>(".th-tool-head")?.getAttribute("aria-expanded")).toBe("false");
	});

	it("closes via Escape, backdrop click, and the close button, returning focus to the trigger", async () => {
		renderBlocks([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }]);

		// Escape
		let trigger = await clickTrigger();
		expect(dialog()).not.toBeNull();
		await act(async () => {
			document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
		});
		completeModalExits();
		expect(dialog()).toBeNull();
		expect(document.activeElement).toBe(trigger);

		// Backdrop click
		trigger = await clickTrigger();
		const backdrop = document.body.querySelector<HTMLButtonElement>(".th-modal-backdrop");
		expect(backdrop).not.toBeNull();
		await act(async () => {
			backdrop!.click();
		});
		completeModalExits();
		expect(dialog()).toBeNull();
		expect(document.activeElement).toBe(trigger);

		// Close button
		trigger = await clickTrigger();
		const close = document.body.querySelector<HTMLButtonElement>(".th-modal-close");
		expect(close).not.toBeNull();
		await act(async () => {
			close!.click();
		});
		completeModalExits();
		expect(dialog()).toBeNull();
		expect(document.activeElement).toBe(trigger);
	});

	it("returns focus to the SECOND of two identical inline images when its zoom closes", async () => {
		// Two messages carrying byte-identical inline images: the triggers share
		// their <img> src, so any close-time re-resolution keyed on the raw src
		// picks the FIRST match. The originating trigger is still connected
		// here, so the modal's own focus restoration must win and land on the
		// SECOND trigger.
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript
						{...baseProps}
						items={[
							messageItem([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }]),
							messageItem([{ kind: "image", data: PNG_DATA, mimeType: "image/png" }]),
						]}
					/>
				</I18nContext.Provider>,
			);
		});
		const triggers = container.querySelectorAll<HTMLButtonElement>(".th-chat-image-button");
		expect(triggers).toHaveLength(2);
		expect(triggers[0]?.querySelector("img")?.getAttribute("src")).toBe(
			triggers[1]?.querySelector("img")?.getAttribute("src"),
		);
		const second = triggers[1]!;
		second.focus();
		await act(async () => {
			second.click();
		});
		expect(dialog()).not.toBeNull();
		await act(async () => {
			document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
		});
		completeModalExits();
		expect(dialog()).toBeNull();
		expect(document.activeElement).toBe(second);
	});

	it("issues no additional media request across repeated open/close of the zoom", async () => {
		renderBlocks([
			{
				kind: "tool",
				id: "t-zoom-cache",
				name: "screenshot",
				text: "captured",
				ref: { toolCallId: "t-zoom-cache", contentIndex: 0 },
			},
		]);
		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);

		await clickTrigger();
		expect(dialogImage()?.getAttribute("src")).toBe("blob:mock-media");
		await act(async () => {
			document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
		});
		completeModalExits();
		expect(dialog()).toBeNull();

		await clickTrigger();
		expect(dialogImage()?.getAttribute("src")).toBe("blob:mock-media");
		// The modal shows the SAME cached object URL: open → close → open stays
		// at exactly one request for this (wsId, chatId, toolCallId, contentIndex).
		expect(fetchMock).toHaveBeenCalledTimes(1);
	});
});

describe("ChatTranscript collapsed-card result images", () => {
	let root: Root;
	let container: HTMLDivElement;
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
		clearChatMediaCache();
		fetchMock = vi.fn(async () => okImageResponse());
		vi.stubGlobal("fetch", fetchMock);
		URL.createObjectURL = vi.fn(() => "blob:mock-media");
		MockIntersectionObserver.instances.length = 0;
		vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(async () => {
		await act(async () => {
			root.unmount();
		});
		container.remove();
		vi.unstubAllGlobals();
	});

	function renderBlocks(blocks: readonly ContentBlock[]): void {
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem(blocks)]} />
				</I18nContext.Provider>,
			);
		});
	}

	it("renders an inline result image while its tool card is collapsed", () => {
		renderBlocks([
			{
				kind: "tool",
				id: "t-collapsed-inline",
				name: "read",
				text: "read 완료 · Read image file [image/png]",
				data: PNG_DATA,
				mimeType: "image/png",
			},
		]);
		// Default state is collapsed; the image must still be in the DOM.
		expect(container.querySelector<HTMLButtonElement>(".th-tool-head")?.getAttribute("aria-expanded")).toBe("false");
		const img = container.querySelector<HTMLImageElement>("img.th-chat-image");
		expect(img).not.toBeNull();
		expect(img?.getAttribute("src")).toBe(`data:image/png;base64,${PNG_DATA}`);
		// Inline bytes need no fetch.
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it("fetches a collapsed card's image_ref zero times until the image enters the viewport, then exactly once", async () => {
		renderBlocks([
			{
				kind: "tool",
				id: "t-collapsed-ref",
				name: "read",
				text: "Read image file",
				mimeType: "image/png",
				byteLength: 12595,
				ref: { toolCallId: "t-collapsed-ref", contentIndex: 0 },
			},
		]);
		// The collapsed card mounts the image element and it observes the
		// viewport, but an unentered element must never issue a request.
		expect(MockIntersectionObserver.instances).toHaveLength(1);
		expect(lastObserver().observed).toHaveLength(1);
		expect(fetchMock).not.toHaveBeenCalled();

		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-collapsed-ref&contentIndex=0",
		);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
	});

	it("keeps a collapsed-fetched image_ref cached across re-expand and remount", async () => {
		const block: ContentBlock = {
			kind: "tool",
			id: "t-collapsed-cache",
			name: "read",
			text: "Read image file",
			ref: { toolCallId: "t-collapsed-cache", contentIndex: 0 },
		};
		renderBlocks([block]);
		await act(async () => {
			lastObserver().intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// Re-expanding and re-collapsing the card never duplicates the image or
		// refetches: the card's disclosure no longer gates the media DOM.
		const head = () => container.querySelector<HTMLButtonElement>(".th-tool-head");
		await act(async () => {
			head()?.click();
		});
		await act(async () => {
			head()?.click();
		});
		expect(container.querySelectorAll(".th-tool")).toHaveLength(1);
		expect(container.querySelectorAll("img.th-chat-image")).toHaveLength(1);
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// A full unmount/remount into a fresh root is served from the cache once
		// the remounted image enters the viewport: still exactly one request.
		await act(async () => {
			root.unmount();
		});
		root = createRoot(container);
		renderBlocks([block]);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(true));
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
	});
});

// The viewport gate in RefImage is load-bearing: a real IntersectionObserver
// delivers a non-intersecting notification for every offscreen element it
// watches, so these tests hand the stub explicit isIntersecting=false
// notifications and require the request count to stay at ZERO — collapsed and
// expanded — before intersecting exactly one image and requiring exactly one
// request scoped to that image's own coordinates. Removing the
// isIntersecting guard in ChatTranscript.tsx RefImage must fail these tests.
describe("ChatTranscript viewport-gated image_ref requests", () => {
	let root: Root;
	let container: HTMLDivElement;
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
		clearChatMediaCache();
		fetchMock = vi.fn(async () => okImageResponse());
		vi.stubGlobal("fetch", fetchMock);
		URL.createObjectURL = vi.fn(() => "blob:mock-media");
		MockIntersectionObserver.instances.length = 0;
		vi.stubGlobal("IntersectionObserver", MockIntersectionObserver);
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(async () => {
		await act(async () => {
			root.unmount();
		});
		container.remove();
		vi.unstubAllGlobals();
	});

	function renderBlocks(blocks: readonly ContentBlock[]): void {
		act(() => {
			root.render(
				<I18nContext.Provider value={i18n}>
					<ChatTranscript {...baseProps} items={[messageItem(blocks)]} />
				</I18nContext.Provider>,
			);
		});
	}

	async function toggleCard(): Promise<void> {
		await act(async () => {
			container.querySelector<HTMLButtonElement>(".th-tool-head")?.click();
		});
	}

	function cardExpanded(): string | null {
		return container.querySelector<HTMLButtonElement>(".th-tool-head")?.getAttribute("aria-expanded") ?? null;
	}

	/** The observer instance currently watching a given element. */
	function observerWatching(element: Element): MockIntersectionObserver {
		const instance = MockIntersectionObserver.instances.find((observer) => observer.observed.includes(element));
		if (instance === undefined) throw new Error("no IntersectionObserver observes this element");
		return instance;
	}

	it("issues zero media requests for an image_ref that only ever receives non-intersecting notifications, collapsed and expanded", async () => {
		renderBlocks([
			{
				kind: "tool",
				id: "t-quiet",
				name: "screenshot",
				text: "captured",
				mimeType: "image/png",
				byteLength: 12595,
				ref: { toolCallId: "t-quiet", contentIndex: 0 },
			},
		]);
		const pending = () => container.querySelector(".th-chat-image-pending");
		expect(pending()).not.toBeNull();

		// Offscreen while collapsed: the observer holds the pending frame and is
		// told, explicitly, that it does NOT intersect — no request may follow.
		await act(async () => {
			observerWatching(pending()!).intersect(false);
		});
		expect(fetchMock).not.toHaveBeenCalled();
		expect(container.querySelector("img.th-chat-image")).toBeNull();

		// Expanding the card must not sneak a request past the gate either:
		// deliver another non-intersecting notification in the expanded state.
		await toggleCard();
		expect(cardExpanded()).toBe("true");
		expect(pending()).not.toBeNull();
		await act(async () => {
			observerWatching(pending()!).intersect(false);
		});
		expect(fetchMock).not.toHaveBeenCalled();

		// Collapsed again: still zero requests, still only a pending frame.
		await toggleCard();
		expect(cardExpanded()).toBe("false");
		await act(async () => {
			observerWatching(pending()!).intersect(false);
		});
		expect(fetchMock).not.toHaveBeenCalled();
		expect(container.querySelector("img.th-chat-image")).toBeNull();
		expect(pending()).not.toBeNull();
	});

	it("intersects exactly one of two same-page images into exactly one scoped request while the other stays at zero", async () => {
		// One invocation whose folded first image (contentIndex 0) and extra
		// second image (contentIndex 1) share the page: same toolCallId, so only
		// the URL's contentIndex distinguishes the two coordinates.
		const blocks: readonly ContentBlock[] = [
			{
				kind: "tool",
				id: "t-scope",
				name: "screenshot",
				text: "two shots",
				mimeType: "image/png",
				byteLength: 12595,
				ref: { toolCallId: "t-scope", contentIndex: 0 },
			},
			{
				kind: "image_ref",
				mimeType: "image/jpeg",
				byteLength: 2048,
				ref: { toolCallId: "t-scope", contentIndex: 1 },
			},
		];
		renderBlocks(blocks);
		const pendings = () => container.querySelectorAll(".th-chat-image-pending");
		expect(pendings()).toHaveLength(2);

		// Both images are told they do NOT intersect: zero requests while the
		// card is collapsed…
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(false));
		});
		expect(fetchMock).not.toHaveBeenCalled();

		// …and while it is expanded.
		await toggleCard();
		expect(cardExpanded()).toBe("true");
		await act(async () => {
			MockIntersectionObserver.instances.forEach((observer) => observer.intersect(false));
		});
		expect(fetchMock).not.toHaveBeenCalled();
		expect(container.querySelectorAll("img.th-chat-image")).toHaveLength(0);

		// Exactly one image enters the viewport: exactly ONE request, and its
		// URL carries that image's own (wsId, chatId, toolCallId, contentIndex)
		// — contentIndex 0, not its neighbour's 1.
		await act(async () => {
			observerWatching(pendings()[0]!).intersect(true);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-scope&contentIndex=0",
		);
		expect(container.querySelector<HTMLImageElement>("img.th-chat-image")?.getAttribute("src")).toBe("blob:mock-media");
		expect(pendings()).toHaveLength(1);

		// The second image never intersects — collapsed again, it keeps
		// receiving non-intersecting notifications and stays at zero requests.
		await toggleCard();
		expect(cardExpanded()).toBe("false");
		const second = observerWatching(pendings()[0]!);
		await act(async () => {
			second.intersect(false);
		});
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/workspaces/ws-1/chats/chat-1/media?toolCallId=t-scope&contentIndex=0",
		);
		expect(pendings()).toHaveLength(1);
	});
});
