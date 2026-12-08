import { readFileSync } from "node:fs";
import postcss from "postcss";
import { describe, expect, it } from "vitest";

const globalCss = readFileSync("src/styles/global.css", "utf8");
const modalCss = readFileSync("src/styles/modal-dialog.css", "utf8");
const sidebarCss = readFileSync("src/styles/sidebar.css", "utf8");
const otherMotionStyles = ["app-empty", "chat-transcript", "home-live", "login", "sidebar", "sidebar-live"]
  .map((name) => readFileSync(`src/styles/${name}.css`, "utf8"))
  .join("\n");

function declarations(
  css: string,
  selector: string,
  mediaQuery: string,
): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  postcss.parse(css).walkAtRules("media", (media) => {
    if (media.params !== mediaQuery) return;
    media.walkRules((rule) => {
      if (!rule.selector.split(",").some((item) => item.trim() === selector)) return;
      rule.walkDecls((declaration) => {
        found.set(declaration.prop, declaration.value);
      });
    });
  });
  return found;
}

describe("reduced-motion modal and drawer feedback", () => {
  it("keeps the modal and backdrop fades opacity-only", () => {
    const reducedMotion = declarations(
      globalCss,
      ".th-modal-overlay",
      "(prefers-reduced-motion: reduce)",
    );
    const backdropMotion = declarations(
      globalCss,
      ".th-backdrop",
      "(prefers-reduced-motion: reduce)",
    );
    const panelMotion = declarations(
      globalCss,
      ".th-modal",
      "(prefers-reduced-motion: reduce)",
    );
    const fade = new Map<string, ReadonlyMap<string, string>>();
    postcss.parse(modalCss).walkAtRules("keyframes", (keyframes) => {
      if (keyframes.params !== "th-modal-fade-in") return;
      keyframes.walkRules((rule) => {
        const frame = new Map<string, string>();
        rule.walkDecls((declaration) => {
          frame.set(declaration.prop, declaration.value);
        });
        fade.set(rule.selector, frame);
      });
    });

    expect(reducedMotion.get("animation")).toContain("th-fade-in");
    expect(backdropMotion.get("animation")).toContain("th-fade-in");
    expect(panelMotion.get("animation")).toContain("th-modal-fade-in");
    expect(fade.get("from")?.get("opacity")).toBe("0");
    expect(fade.get("to")?.get("opacity")).toBe("1");
    expect(fade.get("from")?.has("transform")).toBe(false);
    expect(fade.get("to")?.has("transform")).toBe(false);
  });

  it("keeps a mounted modal exit as a reduced-motion opacity crossfade", () => {
    let closingAnimation = "";
    let exitFrames = new Map<string, ReadonlyMap<string, string>>();
    postcss.parse(modalCss).walkRules((rule) => {
      if (rule.selector !== '.th-modal-overlay[data-state="closing"]') return;
      rule.walkDecls("animation", (declaration) => {
        closingAnimation = declaration.value;
      });
    });
    postcss.parse(modalCss).walkAtRules("keyframes", (keyframes) => {
      if (keyframes.params !== "th-modal-fade-out") return;
      exitFrames = new Map();
      keyframes.walkRules((rule) => {
        const frame = new Map<string, string>();
        rule.walkDecls((declaration) => {
          frame.set(declaration.prop, declaration.value);
        });
        exitFrames.set(rule.selector, frame);
      });
    });

    expect(closingAnimation).toContain("th-modal-fade-out");
    expect(exitFrames.get("from")?.get("opacity")).toBe("1");
    expect(exitFrames.get("to")?.get("opacity")).toBe("0");
    expect(exitFrames.get("from")?.has("transform")).toBe(false);
    expect(exitFrames.get("to")?.has("transform")).toBe(false);
    expect(globalCss).toContain('.th-modal-overlay[data-state="closing"]');
    expect(globalCss).toContain("th-modal-fade-out var(--th-dur-fast)");
  });

  it("crossfades the mobile drawer while removing its slide transition", () => {
    const query = "(prefers-reduced-motion: reduce) and (max-width: 768px)";
    const drawer = declarations(sidebarCss, ".th-sidebar", query);
    const collapsed = declarations(sidebarCss, ".th-sidebar--collapsed", query);

    expect(drawer.get("transform")).toBe("translateX(0)");
    expect(drawer.get("transition")).toContain("opacity");
    expect(collapsed.get("opacity")).toBe("0");
    expect(collapsed.get("transition")).toContain("opacity");
    expect(collapsed.get("transition")).toContain("visibility");
  });

  it("preserves opacity and control feedback without positional transitions", () => {
    const motionRule = declarations(
      globalCss,
      "*",
      "(prefers-reduced-motion: reduce)",
    );
    const properties = motionRule.get("transition-property") ?? "";

    expect(properties).toContain("opacity");
    expect(properties).toContain("color");
    expect(properties).toContain("background-color");
    expect(properties).toContain("box-shadow");
    expect(properties).not.toContain("transform");
    expect(motionRule.get("animation")).not.toBe("none");
    expect(motionRule.get("transition")).not.toBe("none");
    expect(otherMotionStyles).not.toContain("th-pulse");
  });
});
