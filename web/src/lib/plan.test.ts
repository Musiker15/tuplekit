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

/** A measured PostgreSQL step. */
const step = (type: string, time: number, plans: object[] = []) => ({
  "Node Type": type,
  "Actual Total Time": time,
  "Actual Loops": 1,
  Plans: plans,
});

describe("query plans", () => {
  it("reads a PostgreSQL plan with measured times", () => {
    const root = parsePlan(pgPlan, "postgres")!;
    expect(root.operation).toBe("Hash Join");
    expect(root.children.map((c) => c.object)).toEqual(["orders", "customers / customers_pkey"]);
    // Loops multiply time and rows; a node's own time leaves out its children.
    expect(root.children[1]!.time).toBe(2);
    expect(root.children[1]!.actualRows).toBe(4);
    // The estimate is per loop as well, so both are totals.
    expect(root.children[1]!.rows).toBe(4);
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

  it("keeps every table of a MariaDB 10.6 join", () => {
    // 10.6 repeats the key "table" in one object.
    const plan = `{"query_block": {"select_id": 1,
      "table": {"table_name": "o", "access_type": "ALL", "rows": 2000},
      "table": {"table_name": "c", "access_type": "eq_ref", "key": "PRIMARY", "rows": 1}}}`;
    const root = parsePlan(plan, "mariadb")!;
    expect(root.children.map((c) => c.object)).toEqual(["o", "c / PRIMARY"]);
    expect(root.cost).toBeNull();
  });

  it("reads measured MariaDB 11 plans with their own times", () => {
    const plan = JSON.stringify({
      query_optimization: { r_total_time_ms: 0.5 },
      query_block: {
        select_id: 1,
        cost: 1.2,
        r_loops: 1,
        r_total_time_ms: 10,
        nested_loop: [
          {
            table: {
              table_name: "o",
              rows: 2000,
              r_rows: 2000,
              r_table_time_ms: 6,
              r_other_time_ms: 1,
              r_engine_stats: { pages_accessed: 12 },
            },
          },
        ],
      },
    });
    const root = parsePlan(plan, "mariadb")!;
    expect(root.operation).toBe("query_block");
    expect(root.children).toHaveLength(1);
    expect(root.children[0]!.time).toBe(7);
    // The block's own time leaves out the table below it.
    expect(root.time).toBe(3);
    expect(root.children[0]!.details.map(([k]) => k)).toContain("r_engine_stats");
    expect(root.details.map(([k]) => k)).toContain("query_optimization");
  });

  it("subtracts whole subtrees from a step's own time", () => {
    // Root(10) -> A(8) -> B(5): each step keeps only its own share.
    const pg = parsePlan(
      JSON.stringify([{ Plan: step("Root", 10, [step("A", 8, [step("B", 5)])]) }]),
      "postgres",
    )!;
    expect(flatten(pg).map((x) => x.node.time)).toEqual([2, 3, 5]);

    // query_block(10) -> filesort(9) -> temporary_table(no time) -> table(6 + 1).
    const maria = parsePlan(
      JSON.stringify({
        query_block: {
          r_total_time_ms: 10,
          filesort: {
            r_total_time_ms: 9,
            temporary_table: {
              nested_loop: [{ table: { table_name: "t", r_table_time_ms: 6, r_other_time_ms: 1 } }],
            },
          },
        },
      }),
      "mariadb",
    )!;
    expect(flatten(maria).map((x) => x.node.time)).toEqual([1, 2, null, 7]);
  });

  it("counts the time of parallel workers once", () => {
    // A Gather of 10 ms over a scan of 9 ms per loop in two workers and the leader.
    const plan = parsePlan(
      JSON.stringify([
        {
          Plan: {
            ...step("Gather", 10),
            "Workers Launched": 2,
            Plans: [{ ...step("Parallel Seq Scan", 9), "Actual Loops": 3 }],
          },
        },
      ]),
      "postgres",
    )!;
    expect(flatten(plan).map((x) => x.node.time)).toEqual([1, 9]);
  });

  it("falls back to text for a PostgreSQL plan nested too deep", () => {
    let deep: object = step("Leaf", 1);
    for (let i = 0; i < 20000; i++) deep = step("Node", 1, [deep]);
    expect(parsePlan(JSON.stringify([{ Plan: deep }]), "postgres")).toBeNull();
  });

  it("reads strings with escapes and refuses broken ones", () => {
    const root = parsePlan(
      String.raw`{"query_block": {"table": {"table_name": "a\"b\\cä", "rows": 1}}}`,
      "mariadb",
    )!;
    expect(root.children[0]!.object).toBe('a"b\\cä');
    expect(
      parsePlan(String.raw`{"query_block": {"table": {"table_name": "a\"}}}`, "mariadb"),
    ).toBeNull();
    expect(parsePlan('{"query_block": {"rows": 01}}', "mariadb")).toBeNull();
  });

  it("refuses text that is no plan", () => {
    expect(parsePlan("not json", "postgres")).toBeNull();
    expect(parsePlan("[1]", "postgres")).toBeNull();
    // Nesting deeper than the stack allows falls back to the text.
    const deep = '{"query_block": ' + '{"a": '.repeat(20000) + "1" + "}".repeat(20000) + "}";
    expect(parsePlan(deep, "mariadb")).toBeNull();
  });

  it("builds the EXPLAIN statement", () => {
    expect(explainSql("SELECT 1;", "postgres", false)).toBe("EXPLAIN (FORMAT JSON) SELECT 1");
    expect(explainSql("SELECT 1", "postgres", true)).toBe(
      "EXPLAIN (FORMAT JSON, ANALYZE, BUFFERS) SELECT 1",
    );
    expect(explainSql("SELECT 1", "mariadb", true)).toBe("ANALYZE FORMAT=JSON SELECT 1");
  });
});
