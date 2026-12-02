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
  const find = (container: postcss.Container): void => {
    container.walkRules((rule) => {
      const actualSelectors = rule.selector.split(",").map((part) => part.trim());
      if (!expectedSelectors.every((part) => actualSelectors.includes(part))) return;
      rule.walkDecls(property, (decl) => {
        value = decl.value;
      });
    });
  };
  if (media === undefined) {
    stylesheet.nodes.forEach((node) => {
      if (node.type === "rule") {
        const actualSelectors = node.selector.split(",").map((part) => part.trim());
        if (!expectedSelectors.every((part) => actualSelectors.includes(part))) return;
        node.walkDecls(property, (decl) => {
          value = decl.value;
        });
      }
    });
  } else {
    stylesheet.walkAtRules("media", (rule) => {
      if (rule.params === media) find(rule);
    });
  }
  return value;
};

describe("login layout and type contracts", () => {
  const login = readStyles("login");
  const global = readStyles("global");
  const controls = readStyles("form-controls");

  it("lets the login document scroll while preserving a centered short-page card", () => {
    expect(declaration(global, {
      selector: "html:has(.th-login), body:has(.th-login)",
      property: "overflow-y",
    })).toBe("auto");
    expect(declaration(global, { selector: "#root:has(.th-login)", property: "position" })).toBe("static");
    expect(declaration(global, { selector: "#root:has(.th-login)", property: "overflow" })).toBe("visible");
    expect(declaration(login, { selector: ".th-login", property: "min-height" })).toBe("100dvh");
    expect(declaration(login, { selector: ".th-login", property: "justify-content" })).toBe("center");
    expect(declaration(login, { selector: ".th-login-card", property: "min-height" })).not.toBe("");
  });

  it("keeps login copy above the mobile primary and secondary type floors", () => {
    expect(declaration(login, { selector: ".th-login", property: "--login-mobile-body-size" }))
      .toBe("max(17px, var(--th-type-body-size))");
    expect(declaration(login, { selector: ".th-login", property: "--login-mobile-secondary-size" }))
      .toBe("max(15px, var(--th-type-secondary-size))");
    expect(declaration(login, { selector: ".th-login", property: "--login-mobile-input-size" }))
      .toBe("max(17px, var(--th-type-input-size))");
    expect(declaration(login, {
      selector: ".th-login-sub",
      property: "font-size",
      media: "(max-width: 480px)",
    }))
      .toBe("var(--login-mobile-body-size)");
    expect(declaration(login, {
      selector: ".th-login-alternative",
      property: "font-size",
      media: "(max-width: 480px)",
    }))
      .toBe("var(--login-mobile-secondary-size)");
    expect(declaration(login, {
      selector: ".th-login .th-input",
      property: "font-size",
      media: "(max-width: 480px)",
    }))
      .toBe("var(--login-mobile-input-size)");
  });

  it("keeps desktop login body and secondary copy at fourteen pixels", () => {
    expect(declaration(login, { selector: ".th-login", property: "--login-desktop-body-size" }))
      .toBe("max(14px, var(--th-type-body-size))");
    expect(declaration(login, { selector: ".th-login", property: "--login-desktop-secondary-size" }))
      .toBe("max(14px, var(--th-type-secondary-size))");
    expect(declaration(login, { selector: ".th-login-sub", property: "font-size" }))
      .toBe("var(--login-desktop-body-size)");
    expect(declaration(login, { selector: ".th-login-methods-status", property: "font-size" }))
      .toBe("var(--login-desktop-secondary-size)");
    expect(declaration(login, { selector: ".th-login-alternative", property: "font-size" }))
      .toBe("var(--login-desktop-secondary-size)");
  });

  it("keeps desktop SSO and password labels at fourteen pixels", () => {
    expect(declaration(login, { selector: ".th-login .th-login-sso", property: "font-size" }))
      .toBe("var(--login-desktop-secondary-size)");
    expect(declaration(login, { selector: ".th-login .th-field-label", property: "font-size" }))
      .toBe("var(--login-desktop-secondary-size)");
  });

  it("balances Korean login alerts and keeps English wrapping unchanged", () => {
    const koreanSelector = 'html[lang="ko"] .th-login .th-alert > span';
    expect(declaration(login, { selector: koreanSelector, property: "word-break" })).toBe("keep-all");
    expect(declaration(login, { selector: koreanSelector, property: "overflow-wrap" })).toBe("anywhere");
    expect(declaration(login, { selector: koreanSelector, property: "text-wrap" })).toBe("balance");
    expect(declaration(controls, { selector: ".th-alert", property: "word-break" })).toBe("keep-all");
    expect(declaration(controls, { selector: ".th-alert", property: "overflow-wrap" })).toBe("anywhere");

    let englishSelectorFound = false;
    login.walkRules((rule) => {
      if (rule.selector.includes('html[lang="en"] .th-login .th-alert > span')) {
        englishSelectorFound = true;
      }
    });
    expect(englishSelectorFound).toBe(false);
  });

  it("cross-fades the login card with opacity only under reduced motion", () => {
    let reducedMotionAnimation = "";
    global.walkAtRules("media", (media) => {
      if (media.params !== "(prefers-reduced-motion: reduce)") return;
      media.walkRules((rule) => {
        if (rule.selector !== ".th-login-card") return;
        rule.walkDecls("animation", (decl) => {
          reducedMotionAnimation = decl.value;
        });
      });
    });
    expect(reducedMotionAnimation).toContain("th-login-fade-in");

    let opacityStops: string[] = [];
    let transformStops: string[] = [];
    login.walkAtRules("keyframes", (frames) => {
      if (frames.params !== "th-login-fade-in") return;
      opacityStops = [];
      transformStops = [];
      frames.walkDecls((decl) => {
        if (decl.prop === "opacity") opacityStops.push(decl.value);
        if (decl.prop === "transform") transformStops.push(decl.value);
      });
    });
    expect(opacityStops).toEqual(["0", "1"]);
    expect(transformStops).toEqual([]);
  });

  it("keeps the methods retry control at least forty-four pixels tall", () => {
    expect(declaration(login, {
      selector: ".th-login-methods-retry",
      property: "min-height",
    })).toBe("var(--th-space-11)");
  });

  it("keeps narrow login headings at word boundaries without a competing icon", () => {
    expect(declaration(login, {
      selector: ".th-login-title",
      property: "min-width",
      media: "(max-width: 240px)",
    })).toBe("0");
    expect(declaration(login, {
      selector: ".th-login-title",
      property: "flex-wrap",
      media: "(max-width: 240px)",
    })).toBe("nowrap");
    expect(declaration(login, {
      selector: ".th-login-title",
      property: "overflow-wrap",
      media: "(max-width: 240px)",
    })).toBe("normal");
    expect(declaration(login, {
      selector: ".th-login-title",
      property: "word-break",
      media: "(max-width: 240px)",
    })).toBe("keep-all");
    expect(declaration(login, {
      selector: ".th-login-title-icon",
      property: "display",
      media: "(max-width: 240px)",
    })).toBe("none");
  });

  it("fits the SSO label on one mobile-sized line at narrow zoom widths", () => {
    expect(declaration(login, {
      selector: ".th-login-card",
      property: "padding-inline",
      media: "(max-width: 240px)",
    })).toBe("var(--th-space-2)");
    expect(declaration(login, {
      selector: ".th-login-sso",
      property: "white-space",
      media: "(max-width: 240px)",
    })).toBe("nowrap");
    expect(declaration(login, {
      selector: ".th-login .th-btn",
      property: "font-size",
      media: "(max-width: 480px)",
    })).toBe("var(--login-mobile-secondary-size)");
  });

});
