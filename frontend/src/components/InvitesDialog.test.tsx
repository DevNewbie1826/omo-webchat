import { act, useState } from "react";
import type { ReactElement } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { I18nContext, translate } from "../i18n";
import type { I18nValue } from "../i18n";
import { useInviteInbox } from "../features/invites/useInviteInbox";
import { InvitesDialog } from "./InvitesDialog";

const i18n: I18nValue = {
  lang: "en",
  setLang: () => undefined,
  font: "system",
  setFont: () => undefined,
  fontSize: 14,
  setFontSize: () => undefined,
  t: (key, vars) => translate("en", key, vars),
};

const invite = {
  id: "invite-1",
  targetKind: "project" as const,
  targetId: "project-1",
  role: "editor" as const,
  email: "ada@example.com",
  invitedBy: "Grace Hopper",
  createdAt: "2026-12-04T10:00:00Z",
  expiresAt: "2026-12-10T10:00:00Z",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function InboxHarness(): ReactElement {
  const [open] = useState(true);
  const inbox = useInviteInbox(true, i18n.t);
  return <InvitesDialog open={open} onClose={() => undefined} inbox={inbox} />;
}

describe("InvitesDialog actions", () => {
  let root: Root | undefined;
  let container: HTMLDivElement | undefined;
  let pending = [invite];
  let fetchMock: ReturnType<typeof vi.fn>;

  afterEach(() => {
    if (root !== undefined) act(() => root?.unmount());
    container?.remove();
    document.body.style.overflow = "";
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  async function mount(): Promise<void> {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    pending = [invite];
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    await act(async () => {
      root?.render(
        <I18nContext.Provider value={i18n}>
          <InboxHarness />
        </I18nContext.Provider>,
      );
    });
    await settle();
  }

  async function settle(): Promise<void> {
    await act(async () => {
      const requests = fetchMock.mock.results.flatMap((result) =>
        result.type === "return" ? [result.value] : [],
      );
      await Promise.all(requests);
      await Promise.resolve();
      await Promise.resolve();
    });
  }

  function button(name: string): HTMLButtonElement {
    const found = [...document.querySelectorAll<HTMLButtonElement>("button")]
      .find((element) => element.textContent?.trim() === name);
    if (found === undefined) throw new Error(`Missing ${name} action`);
    return found;
  }

  it("accepts a pending invite and removes it from the inbox", async () => {
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      if (init?.method === "POST" && url.pathname.endsWith("/accept")) {
        pending = [];
        return jsonResponse({ projectId: "project-1", role: "editor" });
      }
      return jsonResponse(pending);
    });
    vi.stubGlobal("fetch", fetchMock);
    await mount();

    await act(async () => button("Accept").click());
    await settle();

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/invites/invite-1/accept",
      expect.objectContaining({ method: "POST" }),
    );
    expect(document.body.textContent).not.toContain("Project invitation");
    expect(document.body.textContent).toContain("Invitation accepted.");
  });

  it("declines a pending invite and removes it from the inbox", async () => {
    fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), window.location.origin);
      if (init?.method === "POST" && url.pathname.endsWith("/decline")) {
        pending = [];
        return new Response(null, { status: 204 });
      }
      return jsonResponse(pending);
    });
    vi.stubGlobal("fetch", fetchMock);
    await mount();

    await act(async () => button("Decline").click());
    await settle();

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/invites/invite-1/decline",
      expect.objectContaining({ method: "POST" }),
    );
    expect(document.body.textContent).not.toContain("Project invitation");
    expect(document.body.textContent).toContain("Invitation declined.");
  });
});
