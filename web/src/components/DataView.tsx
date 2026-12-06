// SPDX-License-Identifier: AGPL-3.0-only
// Data tab of a table: filters, sorting, paging and editing rows. Every
// change shows its SQL first; only the previewed statements run.
import { useEffect, useMemo, useState } from "react";
import { Form } from "react-aria-components";
import { api, call, type Schemas } from "../api/client";
import { type MessageId, useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { type ObjectRef } from "../lib/explore";
import { DataGrid, type GridRow } from "./DataGrid";
import { ExportDialog, ImportDialog } from "./Transfer";
import { Alert, Button, DialogFrame, Field, SelectField, Status } from "./ui";

type Column = Schemas["Column"];
type Result = Schemas["RowsResult"];
type Filter = Schemas["RowFilter"];
type Sort = Schemas["RowSort"];
type Statement = Schemas["Statement"];

const ops: Filter["op"][] = ["eq", "ne", "lt", "le", "gt", "ge", "contains", "is_null", "not_null"];
const pageSizes = ["50", "100", "250", "500"];

export function SqlBlock({ statements }: { statements: Statement[] }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      {statements.map((s, i) => (
        <div key={i}>
          <pre className="overflow-x-auto rounded-md border border-line bg-surface p-3 font-mono text-sm whitespace-pre-wrap">
            {s.sql}
          </pre>
          {s.params.length > 0 && (
            <p className="mt-1 text-sm text-muted">
              {t("data.params")}{" "}
              <span className="font-mono break-all">
                {s.params.map((p) => JSON.stringify(p)).join(", ")}
              </span>
            </p>
          )}
        </div>
      ))}
    </div>
  );
}

type Change = Schemas["RowChange"];

function RowEditor({
  target,
  columns,
  row,
  production,
  onDone,
  onCancel,
}: {
  target: ObjectRef & { table: string };
  columns: Column[];
  row: GridRow | null;
  production: boolean;
  onDone: (message: string) => void;
  onCancel: () => void;
}) {
  const t = useT();
  const editing = row !== null;
  const initial = (i: number) => (row ? (row.cells[i] ?? null) : null);
  const [values, setValues] = useState<(string | null)[]>(() => columns.map((_, i) => initial(i)));
  // For a new row, columns with a default start as "use the default".
  const [useDefault, setUseDefault] = useState<boolean[]>(() =>
    columns.map((c) => !editing && (c.has_default || c.generated)),
  );
  const [preview, setPreview] = useState<Schemas["RowsPreview"] | null>(null);
  const [change, setChange] = useState<Change | null>(null);
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const ref = { database: target.d, schema: target.s, table: target.table };

  const key = () => {
    const k: Record<string, string> = {};
    columns.forEach((c, i) => {
      if (c.primary_key) k[c.name] = initial(i) ?? "";
    });
    return k;
  };

  const buildSave = (): Change => {
    const vals: Record<string, string | null> = {};
    columns.forEach((c, i) => {
      if (c.generated || c.kind === "binary") return;
      if (!editing) {
        if (!useDefault[i]) vals[c.name] = values[i] ?? null;
        return;
      }
      if (values[i] !== initial(i)) vals[c.name] = values[i] ?? null;
    });
    return editing
      ? { kind: "update", key: key(), values: vals }
      : { kind: "insert", values: vals };
  };

  const showPreview = async (c: Change) => {
    setError("");
    setErrors({});
    try {
      const p = await call(
        api.POST("/connections/{id}/rows/preview", {
          params: { path: { id: target.c } },
          body: { ...ref, changes: [c] },
        }),
      );
      setPreview(p);
      setChange(c);
    } catch (e) {
      const fe = fieldErrors(t, e);
      if (Object.keys(fe).length) setErrors(fe);
      setError(errorText(t, e));
    }
  };

  const run = async () => {
    if (!preview || !change) return;
    setError("");
    try {
      await call(
        api.POST("/connections/{id}/rows/apply", {
          params: { path: { id: target.c } },
          body: { ...ref, changes: [change], fingerprint: preview.fingerprint, confirm },
        }),
      );
      onDone(t(`data.done_${change.kind}`));
    } catch (e) {
      setError(errorText(t, e));
    }
  };

  if (preview && change) {
    return (
      <div className="flex flex-col gap-4">
        <p>{t(`data.preview_${change.kind}`)}</p>
        <SqlBlock statements={preview.statements} />
        {preview.confirm_required && (
          <Field
            label={t("data.confirm_table", { name: target.table })}
            name="confirm"
            value={confirm}
            onChange={setConfirm}
            required
            autoComplete="off"
          />
        )}
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="quiet" onPress={() => setPreview(null)}>
            {t("common.back")}
          </Button>
          <Button
            variant={change.kind === "delete" ? "danger" : "primary"}
            onPress={run}
            isDisabled={preview.confirm_required && confirm !== target.table}
          >
            {t(`data.run_${change.kind}`)}
          </Button>
        </div>
      </div>
    );
  }

  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        void showPreview(buildSave());
      }}
      className="flex flex-col gap-4"
    >
      {error && <Alert>{error}</Alert>}
      <div className="flex max-h-[55vh] flex-col gap-4 overflow-y-auto pr-1">
        {columns.map((c, i) => {
          const locked = c.generated || c.kind === "binary";
          const isNull = values[i] === null;
          return (
            <fieldset
              key={c.name}
              className="flex flex-col gap-1 rounded-md border border-line p-3"
            >
              <legend className="px-1 text-sm font-medium break-all">
                {c.name} <span className="font-normal text-muted">{c.type}</span>
                {c.primary_key && <span className="ml-1 text-xs text-muted">{t("data.pk")}</span>}
              </legend>
              {locked ? (
                <p className="text-sm text-muted">
                  {c.generated ? t("data.generated") : t("data.binary_readonly")}
                </p>
              ) : (
                <>
                  {!editing && (c.has_default || c.nullable) && (
                    <label className="flex items-center gap-2 text-sm">
                      <input
                        type="checkbox"
                        checked={useDefault[i] ?? false}
                        onChange={(e) =>
                          setUseDefault((u) => u.map((x, j) => (j === i ? e.target.checked : x)))
                        }
                      />
                      {c.has_default ? t("data.use_default") : t("data.leave_null")}
                    </label>
                  )}
                  {!(!editing && useDefault[i]) && (
                    <>
                      <Field
                        label={t("data.value")}
                        name={`value-${i}`}
                        value={values[i] ?? ""}
                        onChange={(v) => setValues((vs) => vs.map((x, j) => (j === i ? v : x)))}
                        multiline={c.kind === "json" || (values[i]?.length ?? 0) > 80}
                        error={errors[c.name]}
                      />
                      {c.nullable && (
                        <label className="flex items-center gap-2 text-sm">
                          <input
                            type="checkbox"
                            checked={isNull}
                            onChange={(e) =>
                              setValues((vs) =>
                                vs.map((x, j) => (j === i ? (e.target.checked ? null : "") : x)),
                              )
                            }
                          />
                          {t("data.set_null")}
                        </label>
                      )}
                    </>
                  )}
                </>
              )}
            </fieldset>
          );
        })}
      </div>
      <div className="flex flex-wrap justify-between gap-2">
        {editing ? (
          <Button variant="danger" onPress={() => showPreview({ kind: "delete", key: key() })}>
            {t("data.delete_row")}
          </Button>
        ) : (
          <span />
        )}
        <div className="flex gap-2">
          <Button variant="quiet" onPress={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" variant="primary">
            {t("data.show_sql")}
          </Button>
        </div>
      </div>
      {production && <p className="text-sm text-danger">{t("data.production_hint")}</p>}
    </Form>
  );
}

export function DataView({ target, production }: { target: ObjectRef; production: boolean }) {
  const t = useT();
  const [filters, setFilters] = useState<Filter[]>([]);
  const [draft, setDraft] = useState<Filter[]>([]);
  const [sorts, setSorts] = useState<Sort[]>([]);
  const [limit, setLimit] = useState(100);
  const [offset, setOffset] = useState(0);
  const [editing, setEditing] = useState<GridRow | "new" | null>(null);
  const [notice, setNotice] = useState("");
  const [transfer, setTransfer] = useState<"export" | "import" | null>(null);
  const [version, setVersion] = useState(0);

  // The request for the current page; a new object loads again.
  const request = useMemo(
    () => ({
      id: target.c,
      body: {
        database: target.d,
        schema: target.s,
        table: target.o,
        filters,
        sorts,
        limit,
        offset,
      },
      version,
    }),
    [target, filters, sorts, limit, offset, version],
  );
  const [state, setState] = useState<{ for: unknown; result: Result | null; error: string }>({
    for: null,
    result: null,
    error: "",
  });
  useEffect(() => {
    let active = true;
    call(
      api.POST("/connections/{id}/rows/query", {
        params: { path: { id: request.id } },
        body: request.body,
      }),
    ).then(
      (r) => active && setState({ for: request, result: r, error: "" }),
      (e: unknown) =>
        active && setState((s) => ({ for: request, result: s.result, error: errorText(t, e) })),
    );
    return () => {
      active = false;
    };
  }, [request, t]);
  const result = state.result;
  const error = state.error;
  const loading = state.for !== request;

  const toggleSort = (column: string) => {
    setOffset(0);
    setSorts((s) => {
      const cur = s.find((x) => x.column === column);
      if (!cur) return [{ column, desc: false }];
      if (!cur.desc) return [{ column, desc: true }];
      return [];
    });
  };

  const columns = result?.columns ?? [];
  const rows: GridRow[] = (result?.rows ?? []).map((cells, index) => ({ index, cells }));
  const truncated = new Set((result?.truncated ?? []).map(([r, c]) => `${r}:${c}`));
  const colOptions = columns.map((c) => ({ value: c.name, label: c.name }));

  return (
    <div className="flex flex-col gap-4">
      <Status>{notice}</Status>
      <details className="rounded-md border border-line p-3" open={draft.length > 0}>
        <summary className="cursor-pointer font-medium">
          {t("data.filters", { count: filters.length })}
        </summary>
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            setOffset(0);
            setFilters(draft.filter((f) => f.column));
          }}
          className="mt-3 flex flex-col gap-3"
        >
          {draft.map((f, i) => (
            <div
              key={i}
              className="grid grid-cols-1 items-end gap-2 sm:grid-cols-[1fr_1fr_1fr_auto]"
            >
              <SelectField
                id={`f-col-${i}`}
                label={t("data.filter_column")}
                value={f.column}
                onChange={(v) =>
                  setDraft((d) => d.map((x, j) => (j === i ? { ...x, column: v } : x)))
                }
                options={colOptions}
              />
              <SelectField
                id={`f-op-${i}`}
                label={t("data.filter_op")}
                value={f.op}
                onChange={(v) =>
                  setDraft((d) => d.map((x, j) => (j === i ? { ...x, op: v as Filter["op"] } : x)))
                }
                options={ops.map((o) => ({ value: o, label: t(`data.op_${o}` as MessageId) }))}
              />
              {f.op === "is_null" || f.op === "not_null" ? (
                <span />
              ) : (
                <Field
                  label={t("data.value")}
                  name={`f-val-${i}`}
                  value={f.value ?? ""}
                  onChange={(v) =>
                    setDraft((d) => d.map((x, j) => (j === i ? { ...x, value: v } : x)))
                  }
                />
              )}
              <Button variant="quiet" onPress={() => setDraft((d) => d.filter((_, j) => j !== i))}>
                {t("data.filter_remove")}
              </Button>
            </div>
          ))}
          <div className="flex flex-wrap gap-2">
            <Button
              onPress={() =>
                setDraft((d) => [...d, { column: columns[0]?.name ?? "", op: "eq", value: "" }])
              }
              isDisabled={columns.length === 0}
            >
              {t("data.filter_add")}
            </Button>
            <Button type="submit" variant="primary">
              {t("data.filter_apply")}
            </Button>
          </div>
        </Form>
      </details>

      <div className="flex flex-wrap items-end gap-3">
        <SelectField
          id="page-size"
          label={t("data.page_size")}
          value={String(limit)}
          onChange={(v) => {
            setOffset(0);
            setLimit(Number(v));
          }}
          options={pageSizes.map((s) => ({ value: s, label: s }))}
        />
        <Button onPress={() => setVersion((v) => v + 1)}>{t("data.refresh")}</Button>
        {result?.writable && (
          <Button variant="primary" onPress={() => setEditing("new")}>
            {t("data.add_row")}
          </Button>
        )}
        <Button onPress={() => setTransfer("export")}>{t("transfer.export")}</Button>
        {result?.insertable && (
          <Button onPress={() => setTransfer("import")}>{t("transfer.import")}</Button>
        )}
      </div>
      {result && !result.editable && <p className="text-sm text-muted">{t("data.no_pk")}</p>}
      {error && <Alert>{error}</Alert>}
      <div aria-live="polite" className="sr-only">
        {loading
          ? t("data.loading")
          : result
            ? t("data.range", { from: rows.length ? offset + 1 : 0, to: offset + rows.length })
            : ""}
      </div>
      {result && (
        <DataGrid
          label={t("data.grid_label", { name: target.o })}
          columns={columns}
          rows={rows}
          offset={offset}
          hasMore={result.has_more}
          truncated={truncated}
          sorts={sorts}
          onSort={toggleSort}
          onOpenRow={result.writable ? (r) => setEditing(r) : undefined}
        />
      )}
      {result && rows.length === 0 && <p className="text-muted">{t("data.empty")}</p>}
      <nav aria-label={t("data.paging")} className="flex flex-wrap items-center gap-3">
        <Button onPress={() => setOffset(Math.max(0, offset - limit))} isDisabled={offset === 0}>
          {t("data.previous")}
        </Button>
        <span className="text-sm">
          {t("data.range", { from: rows.length ? offset + 1 : 0, to: offset + rows.length })}
        </span>
        <Button onPress={() => setOffset(offset + limit)} isDisabled={!result?.has_more}>
          {t("data.next")}
        </Button>
      </nav>
      {result && (
        <details className="rounded-md border border-line p-3">
          <summary className="cursor-pointer font-medium">{t("data.sql_used")}</summary>
          <div className="mt-3">
            <SqlBlock statements={[result.statement]} />
          </div>
        </details>
      )}
      {transfer === "export" && (
        <ExportDialog target={{ ...target, table: target.o }} onClose={() => setTransfer(null)} />
      )}
      {transfer === "import" && (
        <ImportDialog
          target={{ ...target, table: target.o }}
          onClose={() => setTransfer(null)}
          onImported={(count) => {
            setNotice(t("transfer.imported", { n: count }));
            setVersion((v) => v + 1);
          }}
        />
      )}
      <DialogFrame
        isOpen={editing !== null}
        onOpenChange={(o) => !o && setEditing(null)}
        title={editing === "new" ? t("data.add_row") : t("data.edit_row")}
      >
        {editing !== null && (
          <RowEditor
            target={{ ...target, table: target.o }}
            columns={columns}
            row={editing === "new" ? null : editing}
            production={production}
            onCancel={() => setEditing(null)}
            onDone={(msg) => {
              setEditing(null);
              setNotice(msg);
              setVersion((v) => v + 1);
            }}
          />
        )}
      </DialogFrame>
    </div>
  );
}
