import { readFileSync } from "node:fs";
import postcss from "postcss";
import { describe, expect, it } from "vitest";

const readStyles = (name: string) => postcss.parse(readFileSync(`src/styles/${name}.css`, "utf8"));

type DeclarationOptions = {
  readonly selector: string;
  readonly property: string;
  readonly media?: string;
};

const declaration = (stylesheet: postcss.Root, options: DeclarationOptions): string => {
  const { selector, property, media } = options;
  let value = "";
  const expectedSelectors = selector.split(",").map((part) => part.trim());
  const readRule = (rule: postcss.Rule): void => {
    const actualSelectors = rule.selector.split(",").map((part) => part.trim());
    if (!expectedSelectors.every((part) => actualSelectors.includes(part))) return;
    rule.walkDecls(property, (decl) => {
      value = decl.value;
    });
  };
  const search = (container: postcss.Container): void => {
    container.walkRules(readRule);
  };
  if (media === undefined) {
    stylesheet.nodes.forEach((node) => {
      if (node.type === "rule") readRule(node);
    });
  } else {
    stylesheet.walkAtRules("media", (rule) => {
      if (rule.params === media) search(rule);
    });
  }
  return value;
};

describe("user-menu interaction styles", () => {
  const menu = readStyles("sidebar-user-menu");
  const iconButtons = readStyles("icon-button");
  const login = readStyles("login");
  const controls = readStyles("form-controls");
  const sidebarFooter = readStyles("sidebar-footer");
  const mobileType = readStyles("mobile-type");
  const tokens = readStyles("tokens");

  it("provides a token-sized coarse-pointer toggle and continuous sidebar header actions", () => {
    expect(declaration(menu, {
      selector: ".th-user-menu-toggle",
      property: "min-height",
      media: "(pointer: coarse)",
    }))
      .toBe("var(--th-space-11)");
    expect(declaration(iconButtons, {
      selector: ".th-sidebar-nav-actions",
      property: "gap",
      media: "(pointer: coarse)",
    }))
      .toBe("var(--th-space-0)");
    for (const property of ["min-width", "min-height"]) {
      expect(declaration(iconButtons, {
        selector: ".th-sidebar-nav-actions .th-btn-icon",
        property,
        media: "(pointer: coarse)",
      })).toBe("var(--th-space-11)");
    }
  });

  it("gives authentication and menu controls visible pressed feedback", () => {
    expect(declaration(menu, { selector: ".th-user-menu-toggle:active", property: "background" }))
      .toBe("var(--th-active)");
    expect(declaration(menu, { selector: ".th-user-menu-item:active", property: "background" }))
      .toBe("var(--th-active)");
    expect(declaration(controls, {
      selector: ".th-btn--primary:active:not(:disabled)",
      property: "background",
    }))
      .toBe("var(--th-accent-solid-hover)");
    expect(declaration(login, { selector: ".th-login-lang:active", property: "background-color" }))
      .toBe("var(--th-active)");
    expect(declaration(login, {
      selector: ".th-login .th-login-sso:active",
      property: "transform",
    })).toBe("translateY(var(--th-space-0-5))");
  });

  it("clips the compact menu sheet to the modal's rounded surface", () => {
    expect(declaration(menu, {
      selector: ".th-user-menu-sheet",
      property: "border-radius",
    })).toBe("inherit");
    expect(declaration(menu, {
      selector: ".th-user-menu-sheet",
      property: "overflow",
    })).toBe("hidden");
  });

  it("keeps affected narrow-screen copy above the review type floors", () => {
    expect(declaration(mobileType, {
      selector: ".th-sidebar",
      property: "--sidebar-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(mobileType, {
      selector: ".th-sidebar",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--sidebar-mobile-secondary-size)");
    expect(declaration(mobileType, {
      selector: ".th-tree-label",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--sidebar-mobile-secondary-size)");
    for (const selector of [".th-tree-count", ".th-tree-running"]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--sidebar-mobile-secondary-size)");
    }
    for (const selector of [
      ".th-tree-more",
      ".th-tree-overflow-item",
      ".th-user-menu-item",
    ]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--sidebar-mobile-secondary-size)");
    }
    for (const selector of [
      ".th-tree-source",
      ".th-tree-session-active",
      ".th-tree-force-open",
    ]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--sidebar-mobile-label-size)");
    }
    expect(declaration(mobileType, {
      selector: ".th-empty-hero .th-empty-cta",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--empty-mobile-secondary-size)");
    expect(declaration(mobileType, {
      selector: ".th-empty-hero",
      property: "--empty-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(mobileType, {
      selector: ".th-login-brand",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--login-mobile-secondary-size)");
    expect(declaration(mobileType, {
      selector: ".th-sidebar",
      property: "--sidebar-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(mobileType, {
      selector: ".th-sidebar",
      property: "--sidebar-mobile-label-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-label-size))");
    expect(declaration(mobileType, {
      selector: ".th-user-menu-name",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--user-menu-mobile-secondary-size)");
    expect(declaration(mobileType, {
      selector: ".th-user-menu-name",
      property: "--user-menu-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(mobileType, {
      selector: ".th-sidebar-section-label",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--sidebar-mobile-label-size)");
    for (const selector of [".th-sidebar-empty-title", ".th-sidebar-empty-hint"]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--sidebar-mobile-secondary-size)");
    }
    expect(declaration(mobileType, {
      selector: ".th-empty-hero",
      property: "--empty-mobile-body-size",
      media: "(max-width: 480px)",
    })).toBe("max(17px, var(--th-type-body-size))");
    expect(declaration(mobileType, {
      selector: ".th-empty-hint",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--empty-mobile-body-size)");
  });

  it("gives the SSO link a distinct pressed fill while retaining hover", () => {
    const baseFill = declaration(controls, {
      selector: ".th-btn--primary",
      property: "background",
    });
    const pressedFill = declaration(login, {
      selector: ".th-login .th-login-sso:active",
      property: "background",
    });

    expect(pressedFill).toBe("var(--th-accent-solid-hover)");
    expect(declaration(tokens, { selector: ":root", property: "--th-accent-solid" }))
      .not.toBe(declaration(tokens, { selector: ":root", property: "--th-accent-solid-hover" }));
    expect(declaration(controls, {
      selector: ".th-btn--primary:hover:not(:disabled)",
      property: "background",
    })).toBe("var(--th-accent-solid-hover)");
    expect(baseFill).toBe("var(--th-accent-solid)");
  });

  it("keeps coarse footer targets separated by the spacing token", () => {
    expect(declaration(sidebarFooter, {
      selector: ".th-sidebar-footer",
      property: "gap",
      media: "(pointer: coarse)",
    })).toBe("var(--th-space-2)");
  });

  it("keeps the reduced-motion menu transition as an opacity-only fade", () => {
    expect(declaration(menu, { selector: ".th-user-menu-panel", property: "transition" }))
      .toMatch(/opacity[\s\S]*transform/);
    expect(declaration(menu, {
      selector: '.th-user-menu-panel[data-state="closing"]',
      property: "opacity",
    })).toBe("0");
    expect(declaration(menu, {
      selector: ".th-user-menu-panel",
      property: "transform",
      media: "(prefers-reduced-motion: reduce)",
    }))
      .toBe("none");
    expect(declaration(menu, {
      selector: ".th-user-menu-panel",
      property: "transition",
      media: "(prefers-reduced-motion: reduce)",
    }))
      .toMatch(/^opacity/);
    expect(menu.toString()).toContain("@starting-style");
  });
});
