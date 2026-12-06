// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { exploreHref, parseExplore } from "./explore";

describe("object addresses", () => {
  it("round-trips names with any character", () => {
    const ref = { c: "c1", d: "shop/eu", s: 'we"ird & <b>', o: "a?b#c=d" };
    const href = exploreHref(ref);
    expect(href.startsWith("/explore?")).toBe(true);
    expect(parseExplore(href.slice("/explore".length))).toEqual(ref);
  });
  it("rejects incomplete addresses", () => {
    expect(parseExplore("?c=1&d=x")).toBeNull();
  });
});
