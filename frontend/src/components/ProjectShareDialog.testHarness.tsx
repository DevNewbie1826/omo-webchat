import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { vi } from "vitest";
import { I18nContext, translate } from "../i18n";
import type { I18nValue } from "../i18n";
import type { Workspace } from "../features/workspace/workspace";
import { ProjectShareDialog } from "./ProjectShareDialog";

export interface MemberFixture {
  readonly principal: string;
  readonly id: string;
  readonly name: string;
  readonly email?: string;
  readonly role: "owner" | "editor" | "follower";
}

export interface InviteFixture {
  readonly id: string;
  readonly role: "editor" | "follower";
  readonly email?: string;
  readonly expiresAt: string;
}

export interface RequestRecord {
  readonly path: string;
  readonly method: string;
  readonly body: unknown;
}

export const workspace: Workspace = {
  id: "project-1",
  name: "Project One",
  path: "/work/project-one",
  chats: [],
  role: "owner",
  followersCanReadFiles: false,
};

const translations: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export function makeApi(options: {
  readonly members?: readonly MemberFixture[];
  readonly teams?: readonly { readonly id: string; readonly name: string }[];
  readonly invites?: readonly InviteFixture[];
  readonly write?: (request: RequestRecord) => Response | undefined;
} = {}) {
  const requests: RequestRecord[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new URL(String(input), "http://localhost").pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : null;
    const request = { path, method, body };
    requests.push(request);

    if (method === "GET" && path.endsWith("/members")) return jsonResponse(options.members ?? []);
    if (method === "GET" && path === "/api/teams") return jsonResponse(options.teams ?? []);
    if (method === "GET" && path.endsWith("/invites")) return jsonResponse(options.invites ?? []);
    return options.write?.(request) ?? new Response(null, { status: 204 });
  });
  return Object.assign(fetchMock, { requests });
}

export type ApiMock = ReturnType<typeof makeApi>;

export function buttonNamed(name: string): HTMLButtonElement {
  const button = [...document.querySelectorAll<HTMLButtonElement>("button")]
    .find((item) => item.getAttribute("aria-label") === name || item.textContent?.trim() === name);
  if (button === undefined) throw new Error(`Missing button ${name}`);
  return button;
}

export function controlNamed(name: string): HTMLInputElement | HTMLSelectElement {
  const label = [...document.querySelectorAll<HTMLLabelElement>("label")]
    .find((item) => item.querySelector(".th-field-label")?.textContent === name);
  const control = label?.querySelector<HTMLInputElement | HTMLSelectElement>("input, select");
  if (control === null || control === undefined) throw new Error(`Missing control ${name}`);
  return control;
}

export function controlByAriaLabel(name: string): HTMLInputElement | HTMLSelectElement {
  const control = document.querySelector<HTMLInputElement | HTMLSelectElement>(`[aria-label="${name}"]`);
  if (control === null) throw new Error(`Missing control ${name}`);
  return control;
}

export function setControlValue(control: HTMLInputElement | HTMLSelectElement, value: string): void {
  const prototype = control instanceof HTMLSelectElement
    ? HTMLSelectElement.prototype
    : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
  if (setter === undefined) throw new Error("Missing native value setter");
  setter.call(control, value);
  control.dispatchEvent(new Event(control instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
}

export function latestRequest(
  fetchMock: ApiMock,
  matches: (request: RequestRecord) => boolean,
): RequestRecord | undefined {
  for (let index = fetchMock.requests.length - 1; index >= 0; index -= 1) {
    const request = fetchMock.requests[index];
    if (request !== undefined && matches(request)) return request;
  }
  return undefined;
}

export async function settleApi(fetchMock: ApiMock): Promise<void> {
  await act(async () => {
    const responses = fetchMock.mock.results.flatMap((result) =>
      result.type === "return" ? [result.value] : [],
    );
    await Promise.all(responses);
    await Promise.resolve();
  });
}

export interface ProjectShareHarness {
  readonly close: () => Promise<void>;
  readonly mount: () => Promise<void>;
}

export function createProjectShareHarness(fetchMock: ApiMock): ProjectShareHarness {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", fetchMock);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root: Root = createRoot(container);

  return {
    async mount(): Promise<void> {
      await act(async () => {
        root.render(
          <I18nContext.Provider value={translations}>
            <ProjectShareDialog workspace={workspace} onClose={() => undefined} />
          </I18nContext.Provider>,
        );
      });
      await settleApi(fetchMock);
    },
    async close(): Promise<void> {
      await act(async () => root.unmount());
      container.remove();
      document.body.style.overflow = "";
    },
  };
}
