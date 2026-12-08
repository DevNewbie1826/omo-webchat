import { describe, expect, it } from "vitest";
import en from "./locales/en.json";
import ko from "./locales/ko.json";

describe("authentication locale parity", () => {
  it("keeps every English key present in Korean and vice versa", () => {
    expect(Object.keys(en).sort()).toEqual(Object.keys(ko).sort());
  });
});
