// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { definitionKinds, definitionTemplate, orReplace } from "./definition";

describe("definition editor", () => {
  it("adds OR REPLACE once", () => {
    expect(orReplace("CREATE TRIGGER t BEFORE INSERT ON a")).toBe(
      "CREATE OR REPLACE TRIGGER t BEFORE INSERT ON a",
    );
    expect(orReplace("CREATE DEFINER=`root`@`%` FUNCTION f()")).toBe(
      "CREATE OR REPLACE DEFINER=`root`@`%` FUNCTION f()",
    );
    expect(orReplace("CREATE OR REPLACE FUNCTION f()")).toBe("CREATE OR REPLACE FUNCTION f()");
    expect(orReplace("create or replace view v")).toBe("create or replace view v");
  });
  it("has a template for every kind", () => {
    for (const engine of ["postgres", "mariadb"] as const) {
      for (const kind of definitionKinds(engine)) {
        const sql = definitionTemplate(engine, kind);
        expect(sql).toMatch(new RegExp(`^CREATE ${kind.toUpperCase()} `));
      }
    }
    expect(definitionKinds("postgres")).not.toContain("event");
  });
});
