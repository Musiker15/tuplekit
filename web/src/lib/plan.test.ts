// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { explainSql, flatten, parsePlan } from "./plan";

const pgPlan = JSON.stringify([
  {
    Plan: {
      "Node Type": "Hash Join",
      "Total Cost": 120.5,
      "Plan Rows": 100,
      "Actual Total Time": 10,
      "Actual Rows": 98,
      "Actual Loops": 1,
      "Hash Cond": "(o.customer_id = c.id)",
      Plans: [
        {
          "Node Type": "Seq Scan",
          "Relation Name": "orders",
          "Total Cost": 80,
          "Plan Rows": 2000,
          "Actual Total Time": 4,
          "Actual Rows": 2000,
          "Actual Loops": 1,
        },
        {
          "Node Type": "Index Scan",
          "Relation Name": "customers",
          "Index Name": "customers_pkey",
          "Total Cost": 8,
          "Plan Rows": 1,
          "Actual Total Time": 0.5,
          "Actual Rows": 1,
          "Actual Loops": 4,
        },
      ],
    },
    "Planning Time": 0.2,
    "Execution Time": 10.3,
  },
]);

describe("query plans", () => {
  it("reads a PostgreSQL plan with measured times", () => {
    const root = parsePlan(pgPlan, "postgres")!;
    expect(root.operation).toBe("Hash Join");
    expect(root.children.map((c) => c.object)).toEqual(["orders", "customers / customers_pkey"]);
    // Loops multiply time and rows; a node's own time leaves out its children.
    expect(root.children[1]!.time).toBe(2);
    expect(root.children[1]!.actualRows).toBe(4);
    expect(root.time).toBe(4);
    expect(root.details).toContainEqual(["Hash Cond", "(o.customer_id = c.id)"]);
    expect(root.details).toContainEqual(["Execution Time", "10.3 ms"]);
    expect(flatten(root).map((x) => x.depth)).toEqual([0, 1, 1]);
  });

  it("reads a MariaDB plan", () => {
    const plan = JSON.stringify({
      query_block: {
        select_id: 1,
        cost: 0.03,
        nested_loop: [
          { table: { table_name: "orders", access_type: "ALL", rows: 2000, filtered: 100 } },
          { table: { table_name: "customers", access_type: "eq_ref", key: "PRIMARY", rows: 1 } },
        ],
      },
    });
    const root = parsePlan(plan, "mariadb")!;
    expect(root.operation).toBe("query_block");
    expect(root.cost).toBe(0.03);
    expect(root.children.map((c) => c.object)).toEqual(["orders", "customers / PRIMARY"]);
    expect(root.children[0]!.details).toContainEqual(["access_type", "ALL"]);
  });

  it("refuses text that is no plan", () => {
    expect(parsePlan("not json", "postgres")).toBeNull();
    expect(parsePlan("[1]", "postgres")).toBeNull();
  });

  it("builds the EXPLAIN statement", () => {
    expect(explainSql("SELECT 1;", "postgres", false)).toBe("EXPLAIN (FORMAT JSON) SELECT 1");
    expect(explainSql("SELECT 1", "postgres", true)).toBe(
      "EXPLAIN (FORMAT JSON, ANALYZE, BUFFERS) SELECT 1",
    );
    expect(explainSql("SELECT 1", "mariadb", true)).toBe("ANALYZE FORMAT=JSON SELECT 1");
  });
});
