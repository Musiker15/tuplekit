// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { bodyTemplate, linesToArguments, orReplace } from "./definition";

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
    expect(orReplace("CREATE CONSTRAINT TRIGGER t AFTER INSERT ON a")).toBe(
      "CREATE CONSTRAINT TRIGGER t AFTER INSERT ON a",
    );
  });
  it("starts a body in the chosen language", () => {
    expect(bodyTemplate("function", "plpgsql")).toContain("RETURN NULL;");
    expect(bodyTemplate("procedure", "plpgsql")).toBe("BEGIN\nEND");
    expect(bodyTemplate("function", "sql")).toBe("SELECT 1");
    expect(bodyTemplate("function", "plperl")).toBe("");
  });
  it("reads trigger arguments line by line", () => {
    expect(linesToArguments("")).toEqual([]);
    expect(linesToArguments("a\n\nb")).toEqual(["a", "", "b"]);
  });
});
