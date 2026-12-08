import { readFileSync } from "node:fs";
import postcss from "postcss";
import { describe, expect, it } from "vitest";

const readStyle = (name: string): string => readFileSync(`src/styles/${name}.css`, "utf8");

const empty = readStyle("app-empty");
const sidebar = readStyle("sidebar");
const sidebarLive = readStyle("sidebar-live");
const homeLive = readStyle("home-live");
const workspaceAdd = readStyle("workspace-add-button");
const sessionTree = readStyle("session-tree");
const wizard = readStyle("wizard");
const workspaceWizard = readStyle("workspace-wizard-steps");
const chatPane = readStyle("chat-pane");
const projectAccess = readStyle("project-access");
const userMenu = readStyle("sidebar-user-menu");
const mobileType = readStyle("mobile-type");
const global = readStyle("global");
const modal = readStyle("modal-dialog");
const composer = readStyle("chat-composer");

const pickerPathRules = new Map<string, Map<string, string>>();
postcss.parse(workspaceWizard).walkRules((rule) => {
  if (
    ![
      ".th-picker-path",
      ".th-picker-path-text",
      ".th-picker-select",
      ".th-picker-select-path",
    ].includes(rule.selector)
  ) {
    return;
  }
  const declarations = new Map<string, string>();
  rule.walkDecls((declaration) => {
    declarations.set(declaration.prop, declaration.value);
  });
  pickerPathRules.set(rule.selector, declarations);
});

const pickerTypeTokens = new Map<string, string>();
postcss.parse(readStyle("tokens")).walkDecls((declaration) => {
  if (declaration.prop.startsWith("--th-type-") || declaration.prop === "--th-font-size") {
    pickerTypeTokens.set(declaration.prop, declaration.value);
  }
});

const ruleBody = (css: string, selector: string): string => {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? "";
};

describe("task 31 responsive visual contracts", () => {
  it("keeps empty-state copy visible while its entrance motion runs", () => {
    const entrance = empty.match(/@keyframes th-empty-rise\s*\{([^}]*)\}/)?.[1] ?? "";

    expect(entrance).toContain("transform:");
    expect(entrance).not.toContain("opacity:");
  });

  it("uses readable sidebar headings and a flat live-session row", () => {
    expect(ruleBody(sidebar, ".th-sidebar-section-label")).toContain(
      "font-size: var(--th-type-secondary-size)",
    );
    expect(ruleBody(sidebar, ".th-sidebar-section-label")).toContain("white-space: normal");
    expect(ruleBody(sidebarLive, ".th-sidebar-live-label")).toContain(
      "font-size: var(--th-type-secondary-size)",
    );

    const row = ruleBody(sidebarLive, ".th-sidebar-live-list .th-overview-card");
    expect(row).toContain("background: transparent");
    expect(row).toContain("border: 0");
    expect(row).toContain("box-shadow: none");
  });

  it("wraps unbroken project names and keeps role labels in the row", () => {
    expect(ruleBody(sessionTree, ".th-tree-label-text")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(sessionTree, ".th-tree-label-head")).toContain("white-space: nowrap");
    expect(ruleBody(sessionTree, ".th-tree-label-head")).toContain("text-overflow: ellipsis");
    expect(ruleBody(sessionTree, ".th-project-role")).toContain("overflow-wrap: anywhere");
  });

  it("keeps overflow actions visibly pressed", () => {
    expect(ruleBody(sessionTree, ".th-tree-overflow-item:active")).toContain(
      "background: var(--th-active)",
    );
  });

  it("wraps sidebar actions and status copy without clipping real labels", () => {
    expect(ruleBody(sidebar, ".th-sidebar-section-label")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(workspaceAdd, ".th-btn-add")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(homeLive, ".th-home-live-label")).toContain(
      "font-size: var(--th-type-secondary-size)",
    );
    expect(ruleBody(homeLive, ".th-empty .th-home-live-label")).toContain(
      "font-size: var(--th-type-secondary-size)",
    );
    expect(ruleBody(homeLive, ".th-empty .th-home-live-label")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(projectAccess, ".th-project-access-notice")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(chatPane, ".th-chat-loading")).toContain("overflow-wrap: anywhere");
    expect(ruleBody(userMenu, ".th-user-menu-avatar")).toContain(
      "grid-template-columns: minmax(0, 1fr)",
    );
    expect(ruleBody(userMenu, ".th-user-menu-avatar")).toContain("overflow-wrap: anywhere");
  });

  it("lets the mobile sidebar brand wrap under text-spacing overrides", () => {
    expect(ruleBody(mobileType, ".th-sidebar-brand")).toContain("white-space: normal");
    expect(ruleBody(mobileType, ".th-sidebar-brand")).toContain("overflow-wrap: anywhere");
  });

  it("keeps long live-session names inside the sidebar row", () => {
    const name = ruleBody(sidebarLive, ".th-sidebar-live-list .th-overview-card-name");
    expect(name).toContain("min-width: 0");
    expect(name).toContain("white-space: normal");
    expect(name).toContain("overflow-wrap: anywhere");
    const running = ruleBody(mobileType, ".th-sidebar .th-tree-running");
    expect(running).toContain("flex-wrap: wrap");
    expect(running).toContain("overflow-wrap: anywhere");
  });

  it("lets the sidebar body own scrolling for live rows and workspaces", () => {
    const live = ruleBody(sidebarLive, ".th-sidebar-live");
    const liveList = ruleBody(sidebarLive, ".th-sidebar-live-list");
    const body = ruleBody(sidebar, ".th-sidebar-body");
    expect(live).not.toContain("max-height:");
    expect(live).not.toContain("overflow-y:");
    expect(liveList).not.toContain("max-height:");
    expect(liveList).not.toContain("overflow-y:");
    expect(body).toContain("overflow-y: auto");
  });

  it("allows the removed-role badge to shrink and wrap on mobile", () => {
    const role = ruleBody(sessionTree, ".th-project-role");
    expect(role).toContain("flex: 0 1 auto");
    expect(role).toContain("white-space: normal");
    expect(role).toContain("overflow-wrap: anywhere");
    expect(role).toContain("max-width: 100%");
    const workspaceButton = ruleBody(mobileType, ".th-sidebar .th-tree-workspace-activation");
    expect(workspaceButton).toContain("align-self: center");
    expect(workspaceButton).toContain("flex-wrap: wrap");
    expect(ruleBody(mobileType, ".th-sidebar .th-tree-workspace-activation > .th-project-role"))
      .toContain("flex: 1 1 100%");
  });

  it("keeps compact-sheet Delete destructive in every pointer state", () => {
    expect(ruleBody(mobileType, ".th-tree-overflow-item--danger")).toContain("color: var(--th-error)");
    for (const selector of [".th-tree-overflow-item--danger:hover", ".th-tree-overflow-item--danger:active"]) {
      const state = ruleBody(sessionTree, selector);
      expect(state).toContain("color: var(--th-error)");
      expect(state).toContain("background: var(--th-error-bg)");
    }
  });

  it("retains opacity fades while reduced motion removes movement", () => {
    expect(global).toContain(".th-modal-overlay");
    expect(global).toContain(".th-backdrop");
    expect(global).toContain("animation: th-fade-in");
    expect(global).toContain("animation: th-modal-fade-in");
    expect(global).toContain("animation-duration: var(--th-dur-fast) !important");
    const fadeFrames = modal.match(/@keyframes th-modal-fade-in\s*\{([\s\S]*?)\n\}/)?.[1] ?? "";
    expect(fadeFrames).toContain("opacity:");
    expect(fadeFrames).not.toContain("transform:");
    expect(sidebar).toContain("transition: opacity var(--th-dur-fast)");
    expect(sidebar).toContain("transform: translateX(0) !important");
  });

  it("wraps the composer placeholder without consuming send-mode targets", () => {
    const input = ruleBody(composer, ".th-chat-input textarea");
    const replyLabel = ruleBody(composer, ".th-chat-reply-label");
    const mobileInput = ruleBody(mobileType, ".th-chat-input textarea");
    const replyToggle = ruleBody(mobileType, ".th-chat-input .th-chat-reply-toggle");
    expect(input).toContain("min-width: 0");
    expect(replyLabel).toContain("flex: 1 1 100%");
    expect(replyLabel).toContain("min-width: 0");
    expect(mobileInput).toContain("overflow-wrap: anywhere");
    expect(replyToggle).toContain("flex: 0 1 auto");
    expect(replyToggle).toContain("min-width: 0");
    expect(replyToggle).toContain("max-width: 100%");
    expect(replyToggle).toContain("min-height: 44px");
  });

  it("keeps overlap-dialog step and field labels at body size", () => {
    expect(ruleBody(wizard, ".th-wizard-kicker")).toContain("font-size: var(--th-type-body-size)");
    expect(ruleBody(wizard, ".th-wizard-body .th-field-label")).toContain(
      "font-size: var(--th-type-body-size)",
    );
    expect(ruleBody(wizard, ".th-wizard-desc")).toContain("text-wrap: pretty");
    expect(ruleBody(workspaceWizard, ".th-summary-key")).toContain(
      "font-size: var(--th-type-body-size)",
    );
    expect(ruleBody(workspaceWizard, ".th-summary-val")).toContain("overflow-wrap: anywhere");
  });

  it("keeps folder-picker path values at a 14px minimum", () => {
    for (const selector of [".th-picker-path", ".th-picker-select-path"]) {
      const path = pickerPathRules.get(selector);
      expect(path?.get("font-family")).toBe("var(--th-font-mono)");
      const fontSize = path?.get("font-size") ?? "";
      const minimumSize = /^max\(\s*([\d.]+)px,\s*var\(--th-type-body-size\)\s*\)$/.exec(
        fontSize,
      )?.[1];
      expect(Number(minimumSize ?? "")).toBeGreaterThanOrEqual(14);
      expect(path?.get("font-weight")).toBe("var(--th-weight-read)");
      expect(path?.get("line-height")).toBe("var(--th-type-body-line)");
      expect(path?.get("letter-spacing")).toBe("var(--th-type-body-tracking)");
    }
    expect(pickerPathRules.get(".th-picker-path-text")?.has("font-size")).toBe(false);
    expect(pickerTypeTokens.get("--th-type-body-size")).toBe("var(--th-font-size)");
  });

  it("preserves folder-picker path truncation, selection, and alignment", () => {
    expect(pickerPathRules.get(".th-picker-path")?.get("display")).toBe("flex");
    expect(pickerPathRules.get(".th-picker-path")?.get("align-items")).toBe("center");
    expect(pickerPathRules.get(".th-picker-select")?.get("align-items")).toBe("center");

    for (const selector of [".th-picker-path-text", ".th-picker-select-path"]) {
      const path = pickerPathRules.get(selector);
      expect(path?.get("white-space")).toBe("nowrap");
      expect(path?.get("overflow")).toBe("hidden");
      expect(path?.get("text-overflow")).toBe("ellipsis");
      expect(path?.get("user-select")).not.toBe("none");
    }
    expect(pickerPathRules.get(".th-picker-path-text")?.get("direction")).toBe("rtl");
    expect(pickerPathRules.get(".th-picker-path-text")?.get("text-align")).toBe("left");
  });

});
