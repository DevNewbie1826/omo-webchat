import { readFileSync } from "node:fs";
import postcss from "postcss";
import { describe, expect, it } from "vitest";

const readStyles = (name: string) => postcss.parse(readFileSync(`src/styles/${name}.css`, "utf8"));

const declaration = (stylesheet: postcss.Root, selector: string, property: string): string => {
  let value = "";
  stylesheet.walkRules((rule) => {
    if (rule.selector !== selector) return;
    rule.walkDecls(property, (decl) => {
      value = decl.value;
    });
  });
  return value;
};

describe("ModalDialog visual styles", () => {
  const modal = readStyles("modal-dialog");
  const menu = readStyles("sidebar-user-menu");
  const tokens = readStyles("tokens");

  it("uses the foreground token for the Close glyph in both themes", () => {
    expect(declaration(modal, ".th-modal-close", "color")).toBe("var(--th-text)");
    for (const selector of [":root", '[data-theme="light"]']) {
      expect(declaration(tokens, selector, "--th-text")).not.toBe("");
    }
  });

  it("draws the Close glyph at the twenty-four pixel spacing-token size", () => {
    expect(declaration(modal, ".th-modal-close > svg", "width")).toBe("var(--th-space-6)");
    expect(declaration(modal, ".th-modal-close > svg", "height")).toBe("var(--th-space-6)");
  });

  it("keeps the compact sheet unfiltered while the desktop popover uses glass", () => {
    expect(declaration(menu, ".th-user-menu-panel", "backdrop-filter"))
      .toBe("var(--th-glass-filter)");
    expect(declaration(menu, ".th-user-menu-sheet", "backdrop-filter")).toBe("none");
  });
});
