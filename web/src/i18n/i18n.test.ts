// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { detectLocale } from ".";

describe("detectLocale", () => {
  it("uses the first supported browser language", () => {
    expect(detectLocale(["fr-FR", "de-AT", "en"])).toBe("de");
  });
  it("falls back to English", () => {
    expect(detectLocale(["fr", "es"])).toBe("en");
  });
});
