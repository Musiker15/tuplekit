// SPDX-License-Identifier: AGPL-3.0-only
// Query plans of PostgreSQL (EXPLAIN (FORMAT JSON)) and MariaDB (EXPLAIN
// FORMAT=JSON) in one shape, for the plan tree and its table view.

/** One step of a plan. */
export type PlanNode = {
  /** What the step does, for example "Seq Scan" or "table". */
  operation: string;
  /** The table or index it works on, when it has one. */
  object: string;
  /** Estimated cost (PostgreSQL total cost, MariaDB cost or read cost). */
  cost: number | null;
  /** Estimated rows. */
  rows: number | null;
  /** Measured time in milliseconds (EXPLAIN ANALYZE), for the step itself. */
  time: number | null;
  /** Measured rows (EXPLAIN ANALYZE). */
  actualRows: number | null;
  /** Further details as label and value, shown as they come. */
  details: [string, string][];
  children: PlanNode[];
};

type Json = null | boolean | number | string | Json[] | { [k: string]: Json };
type Obj = { [k: string]: Json };

const isObj = (v: Json | undefined): v is Obj => !!v && typeof v === "object" && !Array.isArray(v);
const num = (v: Json | undefined): number | null => (typeof v === "number" ? v : null);
const text = (v: Json): string => (typeof v === "string" ? v : JSON.stringify(v));

/** The PostgreSQL keys shown in their own columns, left out of details. */
const pgShown = new Set([
  "Node Type",
  "Plans",
  "Relation Name",
  "Index Name",
  "Total Cost",
  "Plan Rows",
  "Actual Total Time",
  "Actual Rows",
  "Actual Loops",
  "Startup Cost",
  "Actual Startup Time",
  "Plan Width",
  "Parallel Aware",
  "Async Capable",
]);

function fromPostgres(p: Obj): PlanNode {
  const children = Array.isArray(p.Plans) ? p.Plans.filter(isObj).map(fromPostgres) : [];
  const loops = num(p["Actual Loops"]) ?? 1;
  const total = num(p["Actual Total Time"]);
  // The time of a node includes its children; per loop, so multiply.
  const inclusive = total === null ? null : total * loops;
  const childTime = children.reduce((s, c) => s + (c.time ?? 0), 0);
  const details: [string, string][] = Object.entries(p)
    .filter(([k]) => !pgShown.has(k))
    .map(([k, v]) => [k, text(v)]);
  if (num(p["Actual Loops"]) !== null) details.unshift(["Loops", String(loops)]);
  return {
    operation: text(p["Node Type"] ?? "?"),
    object: [p["Relation Name"], p["Index Name"]].filter((v) => typeof v === "string").join(" / "),
    cost: num(p["Total Cost"]),
    rows: num(p["Plan Rows"]),
    // Store the node's own share, so the tree can show where time goes.
    time: inclusive === null ? null : Math.max(0, inclusive - childTime),
    actualRows: p["Actual Rows"] === undefined ? null : (num(p["Actual Rows"]) ?? 0) * loops,
    details,
    children,
  };
}

/** MariaDB plans nest objects under keys; each object becomes a node. */
function fromMariaDB(key: string, v: Obj): PlanNode {
  const children: PlanNode[] = [];
  const details: [string, string][] = [];
  for (const [k, child] of Object.entries(v)) {
    if (isObj(child)) {
      children.push(fromMariaDB(k, child));
    } else if (Array.isArray(child) && child.some(isObj)) {
      for (const item of child) {
        if (!isObj(item)) continue;
        // nested_loop holds objects like {table: {...}}.
        const entries = Object.entries(item);
        if (entries.length === 1 && isObj(entries[0]![1])) {
          children.push(fromMariaDB(entries[0]![0], entries[0]![1] as Obj));
        } else {
          children.push(fromMariaDB(k, item));
        }
      }
    } else if (
      !["table_name", "key", "rows", "r_rows", "cost", "r_total_time_ms", "read_cost"].includes(k)
    ) {
      details.push([k, text(child)]);
    }
  }
  const cost =
    num(v.cost) ?? num(isObj(v.cost_info) ? v.cost_info.query_cost : undefined) ?? num(v.read_cost);
  return {
    operation: key,
    object: [v.table_name, v.key].filter((x) => typeof x === "string").join(" / "),
    cost,
    rows: num(v.rows),
    time: num(v.r_total_time_ms),
    actualRows: num(v.r_rows),
    details,
    children,
  };
}

/**
 * Reads the JSON text of EXPLAIN. It returns null when the text is not a
 * plan Tuplekit knows.
 */
export function parsePlan(json: string, engine: "postgres" | "mariadb"): PlanNode | null {
  let data: Json;
  try {
    data = JSON.parse(json) as Json;
  } catch {
    return null;
  }
  if (engine === "postgres") {
    const first = Array.isArray(data) ? data[0] : data;
    if (!isObj(first) || !isObj(first.Plan)) return null;
    const root = fromPostgres(first.Plan);
    for (const k of ["Planning Time", "Execution Time"]) {
      const v = num(first[k]);
      if (v !== null) root.details.push([k, `${v} ms`]);
    }
    return root;
  }
  if (!isObj(data)) return null;
  const top = Object.entries(data);
  if (top.length === 1 && isObj(top[0]![1])) return fromMariaDB(top[0]![0], top[0]![1] as Obj);
  return fromMariaDB("query", data);
}

/** The nodes of a plan in tree order with their depth, for the table view. */
export function flatten(root: PlanNode): { node: PlanNode; depth: number }[] {
  const out: { node: PlanNode; depth: number }[] = [];
  const walk = (n: PlanNode, depth: number) => {
    out.push({ node: n, depth });
    n.children.forEach((c) => walk(c, depth + 1));
  };
  walk(root, 0);
  return out;
}

/** The statement that explains sql; analyze runs it and measures. */
export function explainSql(sql: string, engine: "postgres" | "mariadb", analyze: boolean): string {
  const body = sql.trim().replace(/;\s*$/, "");
  if (engine === "postgres") {
    return `EXPLAIN (FORMAT JSON${analyze ? ", ANALYZE, BUFFERS" : ""}) ${body}`;
  }
  return `${analyze ? "ANALYZE" : "EXPLAIN"} FORMAT=JSON ${body}`;
}
