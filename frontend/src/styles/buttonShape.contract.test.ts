import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const css = (file: string): string =>
  readFileSync(`src/styles/${file}`, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

// Returns the top-level rule body; media-query copies are indented and skipped.
function ruleBody(source: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return source.match(new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? "";
}

function declaration(body: string, property: string): string {
  return body.match(new RegExp(`(?:^|;)\\s*${property}:\\s*([^;]+);`))?.[1]?.trim() ?? "";
}

describe("text button shape", () => {
  // Pills read as status chips; text buttons use the input radius.
  it.each([
    ["form-controls.css", ".th-btn"],
    ["file-editor.css", ".th-editor-save"],
    ["workspace-add-button.css", ".th-btn-add"],
    ["session-tree.css", ".th-tree-more"],
  ])("%s %s uses --th-radius-sm, not a pill", (file, selector) => {
    expect(declaration(ruleBody(css(file), selector), "border-radius")).toBe("var(--th-radius-sm)");
  });

  it("gives every .th-btn variant a border so heights match", () => {
    const controls = css("form-controls.css");
    expect(declaration(ruleBody(controls, ".th-btn"), "border")).toBe("1px solid transparent");
    expect(declaration(ruleBody(controls, ".th-btn--ghost:not(.th-btn-icon)"), "border"))
      .toBe("1px solid var(--th-border-visible)");
  });

  it("keeps the outlined destructive variant on error ink", () => {
    const body = ruleBody(css("form-controls.css"), ".th-btn--danger-outline");
    expect(declaration(body, "color")).toBe("var(--th-error)");
    expect(declaration(body, "background")).toBe("transparent");
  });

  it("changes the filled danger fill on hover", () => {
    const hover = ruleBody(css("form-controls.css"), ".th-btn--danger:hover:not(:disabled),\n.th-btn--danger:active:not(:disabled)");
    expect(declaration(hover, "background")).not.toBe("var(--th-error)");
  });
});
