// SPDX-License-Identifier: AGPL-3.0-only
// The SQL editor: pick a connection, database and schema, write statements
// in tabs, run them, see the result, and reopen statements from the history
// or from the saved queries. The server decides what the role allows.
import { useCallback, useId, useMemo, useRef, useState } from "react";
import { Form, Tab, TabList, TabPanel, Tabs } from "react-aria-components";
import { useLocation, useSearchParams } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { DataGrid, type GridRow } from "../components/DataGrid";
import { PlanView } from "../components/PlanView";
import { type Engine, SqlEditor } from "../components/SqlEditor";
import { ScriptRunner } from "../components/Transfer";
import {
  Alert,
  Button,
  Code,
  DialogFrame,
  EmptyState,
  Field,
  PageHeader,
  Section,
  SelectField,
  Status,
} from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import type { SqlStart } from "../lib/explore";
import { explainSql, parsePlan, type PlanNode } from "../lib/plan";
import { useLoad } from "../lib/useLoad";

type SQLResult = Schemas["SQLResult"];
type SavedQuery = Schemas["SavedQuery"];

export type Target = { c: string; d: string; s: string };

type TabInfo = { key: string; title: string; sql: string; saved?: SavedQuery };

const limits = ["100", "1000", "10000"];
const timeouts = ["10", "30", "120", "300"];

let tabCounter = 0;
function newTab(title: string, sql = "", saved?: SavedQuery): TabInfo {
  tabCounter += 1;
  return { key: `tab-${tabCounter}`, title, sql, saved };
}

/** The first line of a statement, for lists. */
function firstLine(sql: string): string {
  const line = sql.trim().split("\n")[0] ?? "";
  return line.length > 120 ? `${line.slice(0, 120)}…` : line;
}

export function SqlPage() {
  const t = useT();
  const [params, setParams] = useSearchParams();
  const target: Target = {
    c: params.get("c") ?? "",
    d: params.get("d") ?? "",
    s: params.get("s") ?? "",
  };
  const setTarget = (next: Target) => {
    const p = new URLSearchParams();
    if (next.c) p.set("c", next.c);
    if (next.d) p.set("d", next.d);
    if (next.s) p.set("s", next.s);
    setParams(p, { replace: true });
  };

  const fetchConnections = useCallback(() => call(api.GET("/connections")), []);
  const connections = useLoad(fetchConnections);
  const conn = connections.data?.find((c) => c.id === target.c);
  const engine: Engine = conn?.engine === "mariadb" ? "mariadb" : "postgres";

  const fetchDatabases = useCallback(
    () =>
      target.c
        ? call(api.GET("/connections/{id}/databases", { params: { path: { id: target.c } } }))
        : Promise.resolve(null),
    [target.c],
  );
  const databases = useLoad(fetchDatabases);
  const hasSchemas = databases.data?.has_schemas ?? false;

  const fetchSchemas = useCallback(
    () =>
      target.c && target.d && hasSchemas
        ? call(
            api.GET("/connections/{id}/schemas", {
              params: { path: { id: target.c }, query: { database: target.d } },
            }),
          )
        : Promise.resolve(null),
    [target.c, target.d, hasSchemas],
  );
  const schemas = useLoad(fetchSchemas);

  const ready = Boolean(target.c && target.d && (!hasSchemas || target.s));
  const fetchCompletion = useCallback(
    () =>
      ready
        ? call(
            api.GET("/connections/{id}/completion", {
              params: {
                path: { id: target.c },
                query: { database: target.d, schema: target.s || undefined },
              },
            }),
          )
        : Promise.resolve(null),
    [ready, target.c, target.d, target.s],
  );
  const completion = useLoad(fetchCompletion);
  const namespace = useMemo(() => {
    const ns: Record<string, string[]> = {};
    for (const tc of completion.data?.tables ?? []) ns[tc.name] = tc.columns;
    return ns;
  }, [completion.data]);

  // A statement handed over by another page, such as a definition to change.
  const start = (useLocation().state as SqlStart | null)?.sql ?? "";
  const [tabs, setTabs] = useState<TabInfo[]>(() => [newTab(t("sql.tab_title", { n: 1 }), start)]);
  const [active, setActive] = useState(tabs[0]?.key ?? "");
  const openTab = (sql = "", saved?: SavedQuery) => {
    const tab = newTab(saved?.name ?? t("sql.tab_title", { n: tabCounter + 1 }), sql, saved);
    setTabs((list) => [...list, tab]);
    setActive(tab.key);
  };
  const closeTab = (key: string) => {
    const rest = tabs.filter((x) => x.key !== key);
    const list = rest.length ? rest : [newTab(t("sql.tab_title", { n: tabCounter + 1 }))];
    setTabs(list);
    if (active === key) setActive(list[list.length - 1]?.key ?? "");
  };

  const fetchHistory = useCallback(
    () =>
      call(
        api.GET("/sql/history", {
          params: { query: { connection_id: target.c || undefined, limit: 50 } },
        }),
      ),
    [target.c],
  );
  const history = useLoad(fetchHistory);
  const fetchSaved = useCallback(() => call(api.GET("/sql/saved")), []);
  const saved = useLoad(fetchSaved);
  const [notice, setNotice] = useState("");

  const connOptions = [
    { value: "", label: t("sql.choose") },
    ...(connections.data ?? []).map((c) => ({ value: c.id, label: c.name })),
  ];
  const dbOptions = [
    { value: "", label: t("sql.choose") },
    ...(databases.data?.databases ?? []).map((d) => ({ value: d.name, label: d.name })),
  ];
  const schemaOptions = [
    { value: "", label: t("sql.choose") },
    ...(schemas.data ?? []).map((s) => ({ value: s.name, label: s.name })),
  ];

  const deleteSaved = async (q: SavedQuery) => {
    try {
      await call(api.DELETE("/sql/saved/{id}", { params: { path: { id: q.id } } }));
      setNotice(t("sql.saved_deleted", { name: q.name }));
      saved.reload();
    } catch (e) {
      setNotice(errorText(t, e));
    }
  };
  const clearHistory = async () => {
    await call(api.DELETE("/sql/history")).catch(() => undefined);
    history.reload();
  };

  const loadError = connections.error ?? databases.error ?? schemas.error ?? completion.error;

  return (
    <>
      <PageHeader title={t("sql.title")} description={t("sql.intro")} />
      <Status>{notice}</Status>
      <div className="mb-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
        <SelectField
          id="sql-connection"
          label={t("sql.connection")}
          value={target.c}
          onChange={(c) => setTarget({ c, d: "", s: "" })}
          options={connOptions}
        />
        <SelectField
          id="sql-database"
          label={t("sql.database")}
          value={target.d}
          onChange={(d) => setTarget({ c: target.c, d, s: "" })}
          options={dbOptions}
        />
        {hasSchemas && (
          <SelectField
            id="sql-schema"
            label={t("sql.schema")}
            value={target.s}
            onChange={(s) => setTarget({ ...target, s })}
            options={schemaOptions}
            description={t("sql.schema_hint")}
          />
        )}
      </div>
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      {!ready && <p className="mb-4 text-muted">{t("sql.pick_target")}</p>}

      <Tabs selectedKey={active} onSelectionChange={(k) => setActive(String(k))}>
        <div className="mb-4 flex flex-wrap items-end gap-2 border-b border-line">
          <TabList aria-label={t("sql.tabs")} className="flex flex-wrap gap-1">
            {tabs.map((tab) => (
              <Tab
                key={tab.key}
                id={tab.key}
                className="-mb-px cursor-pointer border-b-2 border-transparent px-4 py-2 outline-none data-[focus-visible]:outline-3 data-[focus-visible]:outline-focus data-[selected]:border-accent data-[selected]:font-semibold"
              >
                {tab.title}
              </Tab>
            ))}
          </TabList>
          <Button variant="quiet" onPress={() => openTab()}>
            {t("sql.new_tab")}
          </Button>
        </div>
        {tabs.map((tab) => (
          <TabPanel key={tab.key} id={tab.key} shouldForceMount className="data-[inert]:hidden">
            <SqlTab
              tab={tab}
              target={target}
              ready={ready}
              engine={engine}
              namespace={namespace}
              production={conn?.environment === "production"}
              onClose={() => closeTab(tab.key)}
              onRan={history.reload}
              onSaved={(q) => {
                setTabs((list) =>
                  list.map((x) => (x.key === tab.key ? { ...x, title: q.name, saved: q } : x)),
                );
                saved.reload();
              }}
            />
          </TabPanel>
        ))}
      </Tabs>

      <div className="mt-8">
        <Section title={t("transfer.run_file")}>
          <ScriptRunner target={target} ready={ready} />
        </Section>
      </div>

      <div className="mt-8 grid grid-cols-1 gap-6 xl:grid-cols-2">
        <Section title={t("sql.saved")}>
          {saved.data && saved.data.length === 0 && <EmptyState title={t("sql.saved_empty")} />}
          <ul className="flex flex-col gap-2">
            {(saved.data ?? []).map((q) => (
              <li
                key={q.id}
                className="flex flex-wrap items-center gap-2 border-b border-line pb-2"
              >
                <span className="min-w-0 flex-1">
                  <span className="block font-medium break-all">{q.name}</span>
                  <Code>{firstLine(q.sql)}</Code>
                </span>
                <Button
                  onPress={() => openTab(q.sql, q)}
                  aria-label={t("sql.open_named", { name: q.name })}
                >
                  {t("sql.open")}
                </Button>
                <Button
                  variant="quiet"
                  onPress={() => void deleteSaved(q)}
                  aria-label={t("sql.delete_named", { name: q.name })}
                >
                  {t("sql.delete")}
                </Button>
              </li>
            ))}
          </ul>
        </Section>
        <Section title={t("sql.history")}>
          {history.data && history.data.length === 0 && (
            <EmptyState title={t("sql.history_empty")} />
          )}
          <ol className="flex flex-col gap-2">
            {(history.data ?? []).map((h) => (
              <li
                key={h.id}
                className="flex flex-wrap items-center gap-2 border-b border-line pb-2"
              >
                <span className="min-w-0 flex-1">
                  <Code>{firstLine(h.sql)}</Code>
                  <span className="block text-sm text-muted">
                    {t(`sql.status_${h.status}` as MessageId)} ·{" "}
                    {t("sql.history_meta", {
                      at: new Date(h.executed_at),
                      ms: h.duration_ms,
                      database: h.database,
                    })}
                  </span>
                </span>
                <Button onPress={() => openTab(h.sql)}>{t("sql.open")}</Button>
              </li>
            ))}
          </ol>
          {history.data && history.data.length > 0 && (
            <Button variant="quiet" onPress={() => void clearHistory()} className="mt-3">
              {t("sql.history_clear")}
            </Button>
          )}
        </Section>
      </div>
    </>
  );
}

function SqlTab({
  tab,
  target,
  ready,
  engine,
  namespace,
  production,
  onClose,
  onRan,
  onSaved,
}: {
  tab: TabInfo;
  target: Target;
  ready: boolean;
  engine: Engine;
  namespace: Record<string, string[]>;
  production: boolean;
  onClose: () => void;
  onRan: () => void;
  onSaved: (q: SavedQuery) => void;
}) {
  const t = useT();
  const uid = useId();
  const sqlRef = useRef(tab.sql);
  const [limit, setLimit] = useState("1000");
  const [timeout, setTimeoutValue] = useState("30");
  const [dryRun, setDryRun] = useState(false);
  const [running, setRunning] = useState<string | null>(null);
  const [result, setResult] = useState<SQLResult | null>(null);
  const [error, setError] = useState<ApiError | unknown>(null);
  // Which run asked to confirm UPDATE or DELETE without WHERE.
  const [confirm, setConfirm] = useState<"" | "run" | "plan" | "analyze">("");
  const [saveOpen, setSaveOpen] = useState(false);
  // The plan of the last "Show plan" or "Run and measure".
  const [plan, setPlan] = useState<{ node: PlanNode | null; analyzed: boolean } | null>(null);

  const run = async (confirmUnbounded = false, explain: "" | "plan" | "analyze" = "") => {
    if (!ready || running) return;
    const queryId = crypto.randomUUID();
    setRunning(queryId);
    setError(null);
    try {
      const r = await call(
        api.POST("/connections/{id}/sql", {
          params: { path: { id: target.c } },
          body: {
            database: target.d,
            schema: target.s || undefined,
            sql: explain
              ? explainSql(sqlRef.current, engine, explain === "analyze")
              : sqlRef.current,
            limit: Number(limit),
            timeout_seconds: Number(timeout),
            // Measuring never keeps a change: it runs rolled back.
            dry_run: dryRun || explain === "analyze",
            confirm_unbounded: confirmUnbounded,
            query_id: queryId,
          },
        }),
      );
      if (explain) {
        // The plan is the JSON text in the first cell.
        const cell = r.rows[0]?.[0] ?? "";
        setPlan({ node: parsePlan(cell, engine), analyzed: explain === "analyze" });
        setResult(
          r.rows.length > 0 && parsePlan(cell, engine) ? { ...r, columns: [], rows: [] } : r,
        );
      } else {
        setPlan(null);
        setResult(r);
      }
    } catch (e) {
      if (e instanceof ApiError && e.code === "confirm_unbounded") {
        setConfirm(explain || "run");
      } else {
        setResult(null);
        setPlan(null);
        setError(e);
      }
    } finally {
      setRunning(null);
      onRan();
    }
  };
  const cancel = async () => {
    if (running)
      await call(api.POST("/sql/cancel", { body: { query_id: running } })).catch(() => undefined);
  };

  const rows: GridRow[] = (result?.rows ?? []).map((cells, index) => ({ index, cells }));
  const truncated = new Set((result?.truncated ?? []).map(([r, c]) => `${r}:${c}`));

  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-muted">{t("sql.keyboard_hint")}</p>
      <SqlEditor
        id={`${uid}-editor`}
        label={t("sql.editor_label", { name: tab.title })}
        description={t("sql.keyboard_hint")}
        initial={tab.sql}
        engine={engine}
        schema={namespace}
        onChange={(v) => {
          sqlRef.current = v;
        }}
        onRun={() => void run()}
      />
      <div className="flex flex-wrap items-end gap-3">
        <Button
          variant="primary"
          onPress={() => void run()}
          isDisabled={!ready || running !== null}
        >
          {t("sql.run")}
        </Button>
        <Button onPress={() => void run(false, "plan")} isDisabled={!ready || running !== null}>
          {t("plan.show")}
        </Button>
        <Button onPress={() => void run(false, "analyze")} isDisabled={!ready || running !== null}>
          {t("plan.analyze")}
        </Button>
        {running !== null && <Button onPress={() => void cancel()}>{t("sql.cancel")}</Button>}
        <SelectField
          id={`${uid}-limit`}
          label={t("sql.limit")}
          value={limit}
          onChange={setLimit}
          options={limits.map((l) => ({ value: l, label: l }))}
        />
        <SelectField
          id={`${uid}-timeout`}
          label={t("sql.timeout")}
          value={timeout}
          onChange={setTimeoutValue}
          options={timeouts.map((s) => ({ value: s, label: t("sql.seconds", { n: Number(s) }) }))}
        />
        <label className="flex min-h-10 items-center gap-2">
          <input type="checkbox" checked={dryRun} onChange={(e) => setDryRun(e.target.checked)} />
          {t("sql.dry_run")}
        </label>
        <Button onPress={() => setSaveOpen(true)}>{t("sql.save")}</Button>
        <Button variant="quiet" onPress={onClose}>
          {t("sql.close_tab")}
        </Button>
      </div>
      {production && (
        <p className="text-sm font-semibold text-danger">{t("sql.production_hint")}</p>
      )}

      <output aria-live="polite" className="block">
        {running !== null ? t("sql.running") : result ? summary(t, result) : ""}
      </output>
      {error !== null && (
        <Alert>
          <p>{errorText(t, error)}</p>
          {error instanceof ApiError && error.code === "database_error" && (
            <p className="mt-2">
              <Code>{error.message}</Code>
            </p>
          )}
        </Alert>
      )}
      {plan &&
        (plan.node ? (
          <PlanView plan={plan.node} analyzed={plan.analyzed} />
        ) : (
          <Alert tone="warning">{t("plan.unreadable")}</Alert>
        ))}
      {result && result.columns.length > 0 && (
        <>
          <DataGrid
            label={t("sql.result_label", { name: tab.title })}
            columns={result.columns}
            rows={rows}
            offset={0}
            hasMore={result.has_more}
            truncated={truncated}
          />
          {result.has_more && (
            <p className="text-sm text-muted">{t("sql.more_rows", { n: rows.length })}</p>
          )}
        </>
      )}

      <DialogFrame
        isOpen={confirm !== ""}
        onOpenChange={(o) => !o && setConfirm("")}
        title={t("sql.confirm_title")}
      >
        <p className="mb-4">{t("sql.confirm_text")}</p>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="danger"
            onPress={() => {
              const again = confirm;
              setConfirm("");
              void run(true, again === "run" ? "" : again);
            }}
          >
            {t("sql.confirm_run")}
          </Button>
          <Button onPress={() => setConfirm("")}>{t("common.cancel")}</Button>
        </div>
      </DialogFrame>
      <SaveDialog
        isOpen={saveOpen}
        onOpenChange={setSaveOpen}
        tab={tab}
        target={target}
        sql={() => sqlRef.current}
        onSaved={onSaved}
      />
    </div>
  );
}

function summary(t: ReturnType<typeof useT>, r: SQLResult): string {
  const parts: string[] = [];
  if (r.affected !== null && r.affected !== undefined) {
    parts.push(t("sql.affected", { n: r.affected }));
  } else if (r.columns.length > 0) {
    parts.push(t("sql.rows", { n: r.rows.length }));
  } else {
    parts.push(t("sql.done"));
  }
  if (r.dry_run) parts.push(t("sql.rolled_back"));
  parts.push(t("sql.duration", { ms: r.duration_ms }));
  return parts.join(" ");
}

function SaveDialog({
  isOpen,
  onOpenChange,
  tab,
  target,
  sql,
  onSaved,
}: {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  tab: TabInfo;
  target: Target;
  sql: () => string;
  onSaved: (q: SavedQuery) => void;
}) {
  const t = useT();
  const [name, setName] = useState(tab.saved?.name ?? "");
  const [error, setError] = useState("");
  const submit = async () => {
    const body = {
      name,
      sql: sql(),
      connection_id: target.c || undefined,
      database: target.d || undefined,
    };
    try {
      const q = tab.saved
        ? await call(api.PUT("/sql/saved/{id}", { params: { path: { id: tab.saved.id } }, body }))
        : await call(api.POST("/sql/saved", { body }));
      setError("");
      onSaved(q);
      onOpenChange(false);
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <DialogFrame isOpen={isOpen} onOpenChange={onOpenChange} title={t("sql.save_title")}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
        className="flex flex-col gap-4"
      >
        <Field
          label={t("sql.save_name")}
          name="name"
          value={name}
          onChange={setName}
          required
          maxLength={100}
          error={error}
        />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary">
            {t("sql.save")}
          </Button>
          <Button onPress={() => onOpenChange(false)}>{t("common.cancel")}</Button>
        </div>
      </Form>
    </DialogFrame>
  );
}
