import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

describe("stylesheet type contracts", () => {
  const componentCss = Object.keys(import.meta.glob("./*.css"))
    .map((path) => path.slice(2))
    .filter((file) => file !== "tokens.css")
    .map((file) => ({
      file,
      css: readFileSync(`src/styles/${file}`, "utf8").replace(/\/\*[\s\S]*?\*\//g, ""),
    }));

  it("uses a named type tier for every font-size outside tokens.css", () => {
    const offenders: string[] = [];
    for (const { file, css } of componentCss) {
      for (const match of css.matchAll(/font-size\s*:\s*([^;}]+);/g)) {
        const value = (match[1] ?? "").trim();
        if (!/^var\((?:--th-type-(?:display|title|input|body|secondary|label|micro|dag-compact-(?:details|name|counts|graph-state))-size|--login-(?:desktop-(?:body|secondary)|mobile-(?:body|secondary|input))-size|--(?:sidebar-mobile-(?:secondary|label)|user-menu-mobile-secondary|empty-mobile-(?:body|secondary)|picker-mobile-(?:body|secondary))-size)\)$/.test(value)) {
          offenders.push(`${file}: font-size: ${value}`);
        }
      }
    }
    expect(offenders).toEqual([]);
  });

  it("declares no raw px, rem, or em font-size outside tokens.css", () => {
    const offenders: string[] = [];
    for (const { file, css } of componentCss) {
      for (const match of css.matchAll(/font-size\s*:\s*[^;}]*[\d.]+\s*(?:px|rem|em)\b/g)) {
        offenders.push(`${file}: ${match[0].trim()}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  it("uses only the three weight tokens for font-weight outside tokens.css", () => {
    const offenders: string[] = [];
    for (const { file, css } of componentCss) {
      for (const match of css.matchAll(/font-weight\s*:\s*([^;}]+);/g)) {
        const value = (match[1] ?? "").trim();
        if (!/^var\(--th-weight-(?:read|emphasize|announce)\)$/.test(value)) {
          offenders.push(`${file}: font-weight: ${value}`);
        }
      }
    }
    expect(offenders).toEqual([]);
  });

  it("never sizes text through the font shorthand", () => {
    const offenders: string[] = [];
    for (const { file, css } of componentCss) {
      for (const match of css.matchAll(/(?:^|[{};])\s*font\s*:\s*([^;]+);/gm)) {
        const value = (match[1] ?? "").trim();
        if (value !== "inherit") offenders.push(`${file}: font: ${value}`);
      }
    }
    expect(offenders).toEqual([]);
  });
});
