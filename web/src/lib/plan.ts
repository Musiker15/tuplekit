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

/** A step with its time including the steps below it. */
type Built = { node: PlanNode; inclusive: number | null };

/** The time of the steps below a step, each with what lies below it. */
const subtree = (children: Built[]) => children.reduce((s, c) => s + (c.inclusive ?? 0), 0);

/**
 * workers is how many processes share the loops of a step: below a Gather,
 * the workers and the leader run the loops side by side, so their time
 * adds up only once.
 */
function fromPostgres(p: Obj, workers = 1): Built {
  const gather = p["Node Type"] === "Gather" || p["Node Type"] === "Gather Merge";
  const below = gather ? (num(p["Workers Launched"]) ?? 0) + 1 : workers;
  const built = Array.isArray(p.Plans)
    ? p.Plans.filter(isObj).map((c) => fromPostgres(c, below))
    : [];
  const loops = num(p["Actual Loops"]) ?? 1;
  const total = num(p["Actual Total Time"]);
  // The time of a node includes its children; per loop, so multiply.
  const inclusive = total === null ? null : (total * loops) / workers;
  const details: [string, string][] = Object.entries(p)
    .filter(([k]) => !pgShown.has(k))
    .map(([k, v]) => [k, text(v)]);
  if (num(p["Actual Loops"]) !== null) details.unshift(["Loops", String(loops)]);
  const node: PlanNode = {
    operation: text(p["Node Type"] ?? "?"),
    object: [p["Relation Name"], p["Index Name"]].filter((v) => typeof v === "string").join(" / "),
    cost: num(p["Total Cost"]),
    // Both row counts are totals over all loops, so they compare.
    rows: p["Plan Rows"] === undefined ? null : (num(p["Plan Rows"]) ?? 0) * loops,
    // Store the node's own share, so the tree can show where time goes.
    time: inclusive === null ? null : Math.max(0, inclusive - subtree(built)),
    actualRows: p["Actual Rows"] === undefined ? null : (num(p["Actual Rows"]) ?? 0) * loops,
    details,
    children: built.map((b) => b.node),
  };
  return { node, inclusive };
}

/** A JSON value whose objects keep every entry, also repeated keys. */
type Entries = { entries: [string, Value][] };
type Value = null | boolean | number | string | Value[] | Entries;

const isEntries = (v: Value | undefined): v is Entries =>
  !!v && typeof v === "object" && !Array.isArray(v);

/**
 * Parses JSON and keeps repeated keys: MariaDB 10.6 writes one "table" key
 * per table of a join into the same object, which JSON.parse would reduce
 * to the last one.
 */
export function parseEntries(source: string): Value {
  const literal = /-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null/y;
  let i = 0;
  const ws = () => {
    while (i < source.length && /\s/.test(source[i]!)) i++;
  };
  const fail = (): never => {
    throw new SyntaxError(`unexpected JSON at ${i}`);
  };
  const value = (): Value => {
    ws();
    const c = source[i];
    if (c === "{") {
      i++;
      const entries: [string, Value][] = [];
      ws();
      if (source[i] === "}") {
        i++;
        return { entries };
      }
      for (;;) {
        ws();
        if (source[i] !== '"') fail();
        const key = value() as string;
        ws();
        if (source[i++] !== ":") fail();
        entries.push([key, value()]);
        ws();
        if (source[i] === ",") {
          i++;
          continue;
        }
        if (source[i++] !== "}") fail();
        return { entries };
      }
    }
    if (c === "[") {
      i++;
      const items: Value[] = [];
      ws();
      if (source[i] === "]") {
        i++;
        return items;
      }
      for (;;) {
        items.push(value());
        ws();
        if (source[i] === ",") {
          i++;
          continue;
        }
        if (source[i++] !== "]") fail();
        return items;
      }
    }
    // A string runs to the next unescaped quote; JSON.parse checks it.
    if (c === '"') {
      let j = i + 1;
      while (j < source.length && source[j] !== '"') j += source[j] === "\\" ? 2 : 1;
      if (j >= source.length) fail();
      const raw = source.slice(i, j + 1);
      i = j + 1;
      return JSON.parse(raw) as Value;
    }
    // Numbers and literals are single JSON tokens.
    literal.lastIndex = i;
    const m = literal.exec(source);
    if (!m) return fail();
    i += m[0].length;
    return JSON.parse(m[0]) as Value;
  };
  const v = value();
  ws();
  if (i !== source.length) fail();
  return v;
}

const vnum = (v: Value | undefined): number | null => (typeof v === "number" ? v : null);
const vtext = (v: Value): string =>
  isEntries(v)
    ? `{${v.entries.map(([k, x]) => `${k}: ${vtext(x)}`).join(", ")}}`
    : Array.isArray(v)
      ? `[${v.map(vtext).join(", ")}]`
      : typeof v === "string"
        ? v
        : String(v);
const get = (o: Entries, key: string): Value | undefined => o.entries.find(([k]) => k === key)?.[1];

/** Keys that are statistics or settings, not steps of the plan. */
const notSteps = (k: string) =>
  k.startsWith("r_") || k === "query_optimization" || k === "cost_info";

const mariaShown = new Set([
  "table_name",
  "key",
  "rows",
  "r_rows",
  "cost",
  "read_cost",
  "r_total_time_ms",
  "r_table_time_ms",
  "r_other_time_ms",
]);

/** MariaDB plans nest objects under keys; each step object becomes a node. */
function fromMariaDB(key: string, v: Entries): Built {
  const built: Built[] = [];
  const details: [string, string][] = [];
  for (const [k, child] of v.entries) {
    if (isEntries(child) && !notSteps(k)) {
      built.push(fromMariaDB(k, child));
    } else if (Array.isArray(child) && child.some(isEntries)) {
      for (const item of child) {
        if (!isEntries(item)) continue;
        // nested_loop holds objects like {table: {...}}.
        if (item.entries.length === 1 && isEntries(item.entries[0]![1])) {
          built.push(fromMariaDB(item.entries[0]![0], item.entries[0]![1] as Entries));
        } else {
          built.push(fromMariaDB(k, item));
        }
      }
    } else if (!mariaShown.has(k)) {
      details.push([k, vtext(child)]);
    }
  }
  const costInfo = get(v, "cost_info");
  const cost =
    vnum(get(v, "cost")) ??
    vnum(isEntries(costInfo) ? get(costInfo, "query_cost") : undefined) ??
    vnum(get(v, "read_cost"));
  // A table reports its own time in two parts; blocks report the time
  // including the steps below them; other steps report none.
  let time: number | null = null;
  let inclusive: number | null = null;
  const tableTime = vnum(get(v, "r_table_time_ms"));
  const otherTime = vnum(get(v, "r_other_time_ms"));
  const total = vnum(get(v, "r_total_time_ms"));
  const measured = built.some((b) => b.inclusive !== null);
  if (tableTime !== null || otherTime !== null) {
    time = (tableTime ?? 0) + (otherTime ?? 0);
    inclusive = time + subtree(built);
  } else if (total !== null) {
    time = Math.max(0, total - subtree(built));
    inclusive = total;
  } else if (measured) {
    inclusive = subtree(built);
  }
  const name = get(v, "table_name");
  const index = get(v, "key");
  const node: PlanNode = {
    operation: key,
    object: [name, index].filter((x) => typeof x === "string").join(" / "),
    cost,
    rows: vnum(get(v, "rows")),
    time,
    actualRows: vnum(get(v, "r_rows")),
    details,
    children: built.map((b) => b.node),
  };
  return { node, inclusive };
}

/**
 * Reads the JSON text of EXPLAIN. It returns null when the text is not a
 * plan Tuplekit knows.
 */
export function parsePlan(json: string, engine: "postgres" | "mariadb"): PlanNode | null {
  try {
    return readPlan(json, engine);
  } catch {
    // A plan nested deeper than the stack allows is shown as text.
    return null;
  }
}

function readPlan(json: string, engine: "postgres" | "mariadb"): PlanNode | null {
  let data: Json;
  try {
    data = JSON.parse(json) as Json;
  } catch {
    return null;
  }
  if (engine === "postgres") {
    const first = Array.isArray(data) ? data[0] : data;
    if (!isObj(first) || !isObj(first.Plan)) return null;
    const root = fromPostgres(first.Plan).node;
    for (const k of ["Planning Time", "Execution Time"]) {
      const v = num(first[k]);
      if (v !== null) root.details.push([k, `${v} ms`]);
    }
    return root;
  }
  let entries: Value;
  try {
    entries = parseEntries(json);
  } catch {
    return null;
  }
  if (!isEntries(entries)) return null;
  // The plan is the query_block; other top-level objects, such as
  // query_optimization, become details of it.
  const block = get(entries, "query_block");
  if (!isEntries(block)) return null;
  const root = fromMariaDB("query_block", block).node;
  for (const [k, v] of entries.entries) {
    if (k !== "query_block") root.details.push([k, vtext(v)]);
  }
  return root;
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
