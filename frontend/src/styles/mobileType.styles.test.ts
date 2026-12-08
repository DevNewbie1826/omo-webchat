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
  let value = "";
  const search = (container: postcss.Container): void => {
    container.walkRules((rule) => {
      if (!rule.selector.split(",").map((part) => part.trim()).includes(options.selector)) return;
      rule.walkDecls(options.property, (decl) => {
        value = decl.value;
      });
    });
  };
  if (options.media === undefined) {
    search(stylesheet);
  } else {
    stylesheet.walkAtRules("media", (rule) => {
      if (rule.params === options.media) search(rule);
    });
  }
  return value;
};

describe("narrow-screen visual contracts", () => {
  const mobileType = readStyles("mobile-type");
  const login = readStyles("login");
  const userMenu = readStyles("sidebar-user-menu");

  it("keeps visible sidebar and picker copy above mobile type floors", () => {
    for (const selector of [
      ".th-sidebar .th-sidebar-logo",
      ".th-sidebar .th-btn-add",
      ".th-sidebar .th-tree-count",
      ".th-sidebar .th-user-menu-item",
      ".th-user-menu-sheet .th-user-menu-item",
    ]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--sidebar-mobile-secondary-size)");
    }
    expect(declaration(mobileType, {
      selector: ".th-user-menu-sheet",
      property: "--sidebar-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    for (const selector of [
      ".th-picker-pane .th-picker-pane-title",
      ".th-picker-pane > select",
      ".th-picker-pane-create .th-btn--primary",
    ]) {
      expect(declaration(mobileType, {
        selector,
        property: "font-size",
        media: "(max-width: 480px)",
      })).toBe("var(--picker-mobile-secondary-size)");
    }
    expect(declaration(mobileType, {
      selector: ".th-picker-pane",
      property: "--picker-mobile-secondary-size",
      media: "(max-width: 480px)",
    })).toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(mobileType, {
      selector: ".th-picker-pane .th-picker-pane-empty",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--picker-mobile-body-size)");
    expect(declaration(mobileType, {
      selector: ".th-picker-pane",
      property: "--picker-mobile-body-size",
      media: "(max-width: 480px)",
    })).toBe("max(17px, var(--th-type-body-size))");
  });

  it("keeps the login retry label together inside the card", () => {
    expect(declaration(login, {
      selector: ".th-login-methods-retry",
      property: "flex",
    })).toBe("none");
    expect(declaration(login, {
      selector: ".th-login-methods-retry",
      property: "white-space",
    })).toBe("nowrap");
    expect(declaration(login, {
      selector: ".th-login-methods-retry",
      property: "max-width",
    })).toBe("100%");
  });

  it("shows a neutral press treatment while preserving the open wash", () => {
    expect(declaration(userMenu, {
      selector: ".th-user-menu-toggle--on",
      property: "background",
    })).toBe("var(--th-hover)");
    expect(declaration(userMenu, {
      selector: ".th-user-menu-toggle:active",
      property: "background",
    })).toBe("var(--th-active)");
    expect(declaration(userMenu, {
      selector: ".th-user-menu-toggle:active",
      property: "box-shadow",
    })).toBe("inset 0 0 0 1px var(--th-border-strong)");
  });
});
