// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { pgIdent } from "./RowSecurity";

describe("policy template", () => {
  it("quotes names that PostgreSQL would read differently", () => {
    expect(pgIdent("customers")).toBe('"customers"');
    expect(pgIdent("order")).toBe('"order"');
    expect(pgIdent("Customers")).toBe('"Customers"');
    expect(pgIdent('a"b c')).toBe('"a""b c"');
    expect(pgIdent("<img src=x onerror=alert(1)>")).toBe('"<img src=x onerror=alert(1)>"');
  });
});
