// SPDX-License-Identifier: AGPL-3.0-only
// Structure tab of a table: columns, keys, foreign keys, constraints and
// indexes. With the Developer role every part can be changed; each change
// shows its SQL before it runs (DesignDialog).
import { useCallback, useEffect, useId, useState } from "react";
import { useNavigate } from "react-router";
import { api, call, type Schemas } from "../api/client";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { exploreHref, type ObjectRef } from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { useTreeRefresh } from "../lib/tree";
import { type DesignChange, DesignDialog, type DesignTarget } from "./DesignDialog";
import { Maintenance } from "./Maintenance";
import { RowSecurity } from "./RowSecurity";
import { Alert, Button, Field, Section, SelectField, Status } from "./ui";

type Structure = Schemas["Structure"];
type Column = Schemas["Column"];
export type ColumnSpec = Schemas["ColumnSpec"];
type Action = Schemas["DesignerAction"];
export type Engine = "postgres" | "mariadb";

export const typeSuggestions: Record<Engine, string[]> = {
  postgres: [
    "integer",
    "bigint",
    "smallint",
    "numeric(10, 2)",
    "real",
    "double precision",
    "boolean",
    "text",
    "varchar(255)",
    "char(10)",
    "date",
    "time",
    "timestamp",
    "timestamp with time zone",
    "uuid",
    "json",
    "jsonb",
    "bytea",
  ],
  mariadb: [
    "int",
    "bigint",
    "smallint",
    "tinyint",
    "decimal(10, 2)",
    "float",
    "double",
    "boolean",
    "varchar(255)",
    "char(10)",
    "text",
    "longtext",
    "date",
    "time",
    "datetime",
    "timestamp",
    "json",
    "blob",
  ],
};

const refActions = ["no_action", "restrict", "cascade", "set_null", "set_default"] as const;

export function emptyColumn(): ColumnSpec {
  return {
    name: "",
    type: "",
    nullable: true,
    default: { kind: "none" },
    comment: "",
    identity: false,
  };
}

/** Fields of a new or changed column. */
export function ColumnFields({
  value,
  onChange,
  engine,
  isNew,
}: {
  value: ColumnSpec;
  onChange: (c: ColumnSpec) => void;
  engine: Engine;
  isNew: boolean;
}) {
  const t = useT();
  const id = useId();
  const set = (patch: Partial<ColumnSpec>) => onChange({ ...value, ...patch });
  const kinds = [...(isNew ? [] : ["keep"]), "none", "null", "value", "expression"];
  return (
    <div className="flex flex-col gap-3">
      <Field
        label={t("design.column_name")}
        name="name"
        value={value.name}
        onChange={(name) => set({ name })}
        required
      />
      <div className="flex flex-col gap-1">
        <label htmlFor={`${id}-type`} className="text-sm font-medium">
          {t("design.column_type")}
        </label>
        <input
          id={`${id}-type`}
          list={`${id}-types`}
          value={value.type}
          onChange={(e) => set({ type: e.target.value })}
          required
          aria-describedby={`${id}-type-hint`}
          className="w-full rounded-md border border-control bg-raised px-3 py-2 font-mono text-fg"
        />
        <datalist id={`${id}-types`}>
          {typeSuggestions[engine].map((s) => (
            <option key={s} value={s}>
              {s}
            </option>
          ))}
        </datalist>
        <p id={`${id}-type-hint`} className="text-sm text-muted">
          {t("design.column_type_hint")}
        </p>
      </div>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={value.nullable}
          onChange={(e) => set({ nullable: e.target.checked })}
        />
        {t("design.column_nullable")}
      </label>
      {isNew && (
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={value.identity ?? false}
            onChange={(e) => set({ identity: e.target.checked })}
          />
          {t(engine === "mariadb" ? "design.column_auto_increment" : "design.column_identity")}
        </label>
      )}
      <SelectField
        id={`${id}-default`}
        label={t("design.column_default")}
        value={value.default.kind}
        onChange={(kind) =>
          set({
            default: { kind: kind as ColumnSpec["default"]["kind"], value: value.default.value },
          })
        }
        options={kinds.map((k) => ({ value: k, label: t(`design.default_${k}` as MessageId) }))}
      />
      {(value.default.kind === "value" || value.default.kind === "expression") && (
        <Field
          label={
            value.default.kind === "value"
              ? t("design.default_value_label")
              : t("design.default_expression_label")
          }
          description={
            value.default.kind === "expression" ? t("design.default_expression_hint") : undefined
          }
          name="default-value"
          value={value.default.value ?? ""}
          onChange={(v) => set({ default: { kind: value.default.kind, value: v } })}
        />
      )}
      <Field
        label={t("design.comment")}
        name="comment"
        value={value.comment}
        onChange={(comment) => set({ comment })}
      />
    </div>
  );
}

/** Checkboxes to choose columns, in table order. */
function ColumnPicker({
  legend,
  columns,
  value,
  onChange,
}: {
  legend: string;
  columns: string[];
  value: string[];
  onChange: (v: string[]) => void;
}) {
  return (
    <fieldset className="flex flex-col gap-1">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      {columns.map((c) => (
        <label key={c} className="flex items-center gap-2 font-mono text-sm break-all">
          <input
            type="checkbox"
            checked={value.includes(c)}
            onChange={(e) =>
              onChange(
                e.target.checked
                  ? columns.filter((x) => x === c || value.includes(x))
                  : value.filter((x) => x !== c),
              )
            }
          />
          {c}
        </label>
      ))}
    </fieldset>
  );
}

const one = (action: Action): DesignChange => ({ actions: [action] });

type DialogState =
  | { kind: "add_column" }
  | { kind: "edit_column"; column: Column }
  | { kind: "drop_column"; column: Column }
  | { kind: "primary_key" }
  | { kind: "drop_primary_key" }
  | { kind: "add_foreign_key" }
  | { kind: "add_unique" }
  | { kind: "add_check" }
  | { kind: "add_index" }
  | { kind: "drop_constraint"; name: string }
  | { kind: "drop_index"; name: string }
  | { kind: "comment" }
  | { kind: "engine" }
  | { kind: "rename" }
  | { kind: "drop_table" };

function specOf(c: Column): ColumnSpec {
  return {
    name: c.name,
    type: c.type,
    nullable: c.nullable,
    default: { kind: "keep" },
    comment: c.comment,
  };
}

export function StructureView({
  target,
  engine,
  kind,
}: {
  target: ObjectRef;
  engine: Engine;
  /** The object's type from the tree; maintenance is for tables only. */
  kind?: string;
}) {
  const t = useT();
  const navigate = useNavigate();
  const refreshTree = useTreeRefresh();
  const fetchStructure = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/structure", {
          params: {
            path: { id: target.c },
            query: { database: target.d, schema: target.s || undefined, table: target.o },
          },
        }),
      ),
    [target.c, target.d, target.s, target.o],
  );
  const { data, error, reload } = useLoad(fetchStructure);
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const [notice, setNotice] = useState("");
  const designTarget: DesignTarget = { c: target.c, d: target.d, s: target.s, table: target.o };

  const applied = (table: string) => {
    setNotice(t("design.applied"));
    if (table !== target.o) {
      refreshTree();
      navigate(table ? exploreHref({ ...target, o: table }) : "/");
      return;
    }
    reload();
  };

  if (error !== null) return <Alert>{errorText(t, error)}</Alert>;
  if (!data) return <p>{t("data.loading")}</p>;
  const s: Structure = data.structure;
  const w = data.writable;
  const names = s.columns.map((c) => c.name);
  const props = {
    target: designTarget,
    onApplied: applied,
    onOpenChange: (o: boolean) => !o && setDialog(null),
  };

  return (
    <div className="flex flex-col gap-2">
      <Status>{notice}</Status>
      {w && !data.transactional && (
        <p className="mb-2 text-sm text-muted">{t("design.mariadb_hint")}</p>
      )}

      <Section title={t("structure.columns")}>
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-sm">
            <caption className="sr-only">{t("structure.columns")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="p-2">
                  {t("structure.name")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.type")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.nullable")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.default")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.comment")}
                </th>
                {w && (
                  <th scope="col" className="p-2">
                    {t("common.actions")}
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {s.columns.map((c) => (
                <tr key={c.name} className="border-b border-line">
                  <th scope="row" className="p-2 font-mono font-normal break-all">
                    {c.name}
                    {c.primary_key && (
                      <span className="ml-2 text-xs text-muted">{t("data.pk")}</span>
                    )}
                    {c.identity && (
                      <span className="ml-2 text-xs text-muted">{t("structure.identity")}</span>
                    )}
                    {c.computed && (
                      <span className="ml-2 text-xs text-muted">{t("data.generated")}</span>
                    )}
                  </th>
                  <td className="p-2 font-mono">{c.type}</td>
                  <td className="p-2">{c.nullable ? t("structure.yes") : t("structure.no")}</td>
                  <td className="p-2 font-mono break-all">{c.default}</td>
                  <td className="p-2 break-all">{c.comment}</td>
                  {w && (
                    <td className="p-2">
                      <div className="flex flex-wrap gap-1">
                        <Button
                          variant="quiet"
                          onPress={() => setDialog({ kind: "edit_column", column: c })}
                          aria-label={t("design.edit_named", { name: c.name })}
                        >
                          {t("common.edit")}
                        </Button>
                        <Button
                          variant="quiet"
                          onPress={() => setDialog({ kind: "drop_column", column: c })}
                          aria-label={t("design.drop_named", { name: c.name })}
                        >
                          {t("design.drop")}
                        </Button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {w && (
          <Button className="mt-3" onPress={() => setDialog({ kind: "add_column" })}>
            {t("design.add_column")}
          </Button>
        )}
      </Section>

      <Section title={t("design.keys")}>
        <h3 className="font-semibold">{t("design.primary_key")}</h3>
        <p className="mb-2 font-mono text-sm break-all">
          {s.primary_key ? s.primary_key.columns.join(", ") : t("design.none")}
        </p>
        {w && (
          <div className="mb-4 flex flex-wrap gap-2">
            <Button onPress={() => setDialog({ kind: "primary_key" })}>
              {t("design.set_primary_key")}
            </Button>
            {s.primary_key && (
              <Button variant="quiet" onPress={() => setDialog({ kind: "drop_primary_key" })}>
                {t("design.drop_primary_key")}
              </Button>
            )}
          </div>
        )}
        <ObjectList
          title={t("design.foreign_keys")}
          empty={t("design.none")}
          rows={s.foreign_keys.map((f) => ({
            name: f.name,
            text: `(${f.columns.join(", ")}) → ${f.ref_schema}.${f.ref_table} (${f.ref_columns.join(", ")}) · ${t(`design.ref_${f.on_delete}` as MessageId)}`,
          }))}
          onDrop={w ? (name) => setDialog({ kind: "drop_constraint", name }) : undefined}
        />
        {w && (
          <Button className="mb-4" onPress={() => setDialog({ kind: "add_foreign_key" })}>
            {t("design.add_foreign_key")}
          </Button>
        )}
        <ObjectList
          title={t("design.uniques")}
          empty={t("design.none")}
          rows={s.uniques.map((u) => ({ name: u.name, text: u.columns.join(", ") }))}
          onDrop={w ? (name) => setDialog({ kind: "drop_constraint", name }) : undefined}
        />
        {w && (
          <Button className="mb-4" onPress={() => setDialog({ kind: "add_unique" })}>
            {t("design.add_unique")}
          </Button>
        )}
        <ObjectList
          title={t("design.checks")}
          empty={t("design.none")}
          rows={s.checks.map((c) => ({ name: c.name, text: c.expression }))}
          onDrop={w ? (name) => setDialog({ kind: "drop_constraint", name }) : undefined}
        />
        {w && (
          <Button onPress={() => setDialog({ kind: "add_check" })}>{t("design.add_check")}</Button>
        )}
      </Section>

      <Section title={t("design.indexes")}>
        <ObjectList
          title={t("design.indexes")}
          hideTitle
          empty={t("design.none")}
          rows={s.indexes.map((x) => ({ name: x.name, text: x.definition, locked: x.constraint }))}
          onDrop={w ? (name) => setDialog({ kind: "drop_index", name }) : undefined}
        />
        {w && (
          <Button onPress={() => setDialog({ kind: "add_index" })}>{t("design.add_index")}</Button>
        )}
      </Section>

      <Section title={t("design.table")}>
        <p className="mb-3 break-all">{s.comment || t("design.no_comment")}</p>
        {s.engine && (
          <p className="mb-3">
            {t("design.engine")}: <span className="font-mono">{s.engine}</span>
          </p>
        )}
        {w && (
          <div className="flex flex-wrap gap-2">
            <Button onPress={() => setDialog({ kind: "comment" })}>
              {t("design.edit_comment")}
            </Button>
            {s.engine && data.engines.length > 0 && (
              <Button onPress={() => setDialog({ kind: "engine" })}>
                {t("design.change_engine")}
              </Button>
            )}
            <Button onPress={() => setDialog({ kind: "rename" })}>
              {t("design.rename_table")}
            </Button>
            <Button variant="danger" onPress={() => setDialog({ kind: "drop_table" })}>
              {t("design.drop_table")}
            </Button>
          </div>
        )}
      </Section>
      {w && kind && ["table", "materialized_view", "foreign_table"].includes(kind) && (
        <Maintenance target={target} engine={engine} kind={kind} />
      )}
      {engine === "postgres" && kind === "table" && <RowSecurity target={target} />}

      {dialog?.kind === "add_column" && (
        <ColumnDialog
          {...props}
          engine={engine}
          title={t("design.add_column")}
          initial={emptyColumn()}
          toChange={(c) => one({ kind: "add_column", column: c })}
          isNew
        />
      )}
      {dialog?.kind === "edit_column" && (
        <ColumnDialog
          {...props}
          engine={engine}
          title={t("design.edit_column", { name: dialog.column.name })}
          initial={specOf(dialog.column)}
          toChange={(c) => one({ kind: "alter_column", name: dialog.column.name, column: c })}
          isNew={false}
        />
      )}
      {dialog?.kind === "drop_column" && (
        <ConfirmDialog
          {...props}
          title={t("design.drop_column", { name: dialog.column.name })}
          text={t("design.drop_column_text")}
          change={one({ kind: "drop_column", name: dialog.column.name })}
        />
      )}
      {dialog?.kind === "primary_key" && (
        <ColumnsDialog
          {...props}
          title={t("design.set_primary_key")}
          columns={names}
          initial={s.primary_key?.columns ?? []}
          toChange={(cols) => one({ kind: "set_primary_key", columns: cols })}
        />
      )}
      {dialog?.kind === "drop_primary_key" && (
        <ConfirmDialog
          {...props}
          title={t("design.drop_primary_key")}
          text={t("design.drop_primary_key_text")}
          change={one({ kind: "drop_primary_key" })}
        />
      )}
      {dialog?.kind === "add_unique" && (
        <ColumnsDialog
          {...props}
          title={t("design.add_unique")}
          columns={names}
          initial={[]}
          withName
          toChange={(cols, name) => one({ kind: "add_unique", columns: cols, name })}
        />
      )}
      {dialog?.kind === "add_index" && (
        <ColumnsDialog
          {...props}
          title={t("design.add_index")}
          columns={names}
          initial={[]}
          withName
          withUnique
          toChange={(cols, name, unique) =>
            one({ kind: "create_index", columns: cols, name, unique })
          }
        />
      )}
      {dialog?.kind === "add_check" && <CheckDialog {...props} columns={names} />}
      {dialog?.kind === "add_foreign_key" && (
        <ForeignKeyDialog {...props} columns={names} engine={engine} />
      )}
      {dialog?.kind === "drop_constraint" && (
        <ConfirmDialog
          {...props}
          title={t("design.drop_constraint", { name: dialog.name })}
          text={t("design.drop_constraint_text")}
          change={one({ kind: "drop_constraint", name: dialog.name })}
        />
      )}
      {dialog?.kind === "drop_index" && (
        <ConfirmDialog
          {...props}
          title={t("design.drop_index", { name: dialog.name })}
          text={t("design.drop_index_text")}
          change={one({ kind: "drop_index", name: dialog.name })}
        />
      )}
      {dialog?.kind === "comment" && (
        <TextDialog
          {...props}
          title={t("design.edit_comment")}
          label={t("design.comment")}
          initial={s.comment}
          toChange={(comment) => one({ kind: "set_comment", comment })}
        />
      )}
      {dialog?.kind === "engine" && (
        <EngineDialog
          {...props}
          engines={data.engines}
          initial={s.engine ?? ""}
          title={t("design.change_engine")}
        />
      )}
      {dialog?.kind === "rename" && (
        <TextDialog
          {...props}
          title={t("design.rename_table")}
          label={t("design.new_name")}
          initial={target.o}
          toChange={(new_name) => one({ kind: "rename_table", new_name })}
          required
        />
      )}
      {dialog?.kind === "drop_table" && (
        <ConfirmDialog
          {...props}
          title={t("design.drop_table")}
          text={t("design.drop_table_text", { name: target.o })}
          change={one({ kind: "drop_table" })}
        />
      )}
    </div>
  );
}

function ObjectList({
  title,
  hideTitle,
  empty,
  rows,
  onDrop,
}: {
  title: string;
  hideTitle?: boolean;
  empty: string;
  rows: { name: string; text: string; locked?: boolean }[];
  onDrop?: (name: string) => void;
}) {
  const t = useT();
  return (
    <div className="mb-3">
      {!hideTitle && <h3 className="font-semibold">{title}</h3>}
      {rows.length === 0 ? (
        <p className="text-sm text-muted">{empty}</p>
      ) : (
        <ul className="flex flex-col gap-1">
          {rows.map((r) => (
            <li
              key={r.name}
              className="flex flex-wrap items-center gap-2 border-b border-line py-1 text-sm"
            >
              <span className="font-mono break-all">{r.name}</span>
              <span className="min-w-0 flex-1 font-mono break-all text-muted">{r.text}</span>
              {onDrop && !r.locked && (
                <Button
                  variant="quiet"
                  onPress={() => onDrop(r.name)}
                  aria-label={t("design.drop_named", { name: r.name })}
                >
                  {t("design.drop")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

type DialogProps = {
  target: DesignTarget;
  onApplied: (table: string) => void;
  onOpenChange: (open: boolean) => void;
};

function ColumnDialog({
  title,
  initial,
  toChange,
  engine,
  isNew,
  ...props
}: DialogProps & {
  title: string;
  initial: ColumnSpec;
  toChange: (c: ColumnSpec) => DesignChange;
  engine: Engine;
  isNew: boolean;
}) {
  const [col, setCol] = useState(initial);
  return (
    <DesignDialog isOpen title={title} makeChange={() => toChange(col)} {...props}>
      <ColumnFields value={col} onChange={setCol} engine={engine} isNew={isNew} />
    </DesignDialog>
  );
}

function ConfirmDialog({
  title,
  text,
  change,
  ...props
}: DialogProps & { title: string; text: string; change: DesignChange }) {
  return (
    <DesignDialog isOpen title={title} makeChange={() => change} {...props}>
      <p>{text}</p>
    </DesignDialog>
  );
}

/** Chooses another storage engine for a MariaDB table. */
function EngineDialog({
  title,
  engines,
  initial,
  ...props
}: DialogProps & {
  title: string;
  engines: Schemas["StorageEngine"][];
  initial: string;
}) {
  const t = useT();
  const [value, setValue] = useState(initial);
  return (
    <DesignDialog
      isOpen
      title={title}
      makeChange={() => one({ kind: "set_engine", engine: value })}
      {...props}
    >
      <SelectField
        id="engine"
        label={t("design.engine")}
        value={value}
        onChange={setValue}
        description={t("design.engine_hint")}
        options={[
          // An engine the server no longer offers stays visible as the current one.
          ...(engines.some((e) => e.name === initial) ? [] : [{ value: initial, label: initial }]),
          ...engines.map((e) => ({
            value: e.name,
            label: e.transactions ? t("design.engine_transactions", { name: e.name }) : e.name,
          })),
        ]}
      />
    </DesignDialog>
  );
}

function TextDialog({
  title,
  label,
  initial,
  toChange,
  required,
  ...props
}: DialogProps & {
  title: string;
  label: string;
  initial: string;
  toChange: (v: string) => DesignChange;
  required?: boolean;
}) {
  const [value, setValue] = useState(initial);
  return (
    <DesignDialog isOpen title={title} makeChange={() => toChange(value)} {...props}>
      <Field label={label} name="value" value={value} onChange={setValue} required={required} />
    </DesignDialog>
  );
}

function ColumnsDialog({
  title,
  columns,
  initial,
  withName,
  withUnique,
  toChange,
  ...props
}: DialogProps & {
  title: string;
  columns: string[];
  initial: string[];
  withName?: boolean;
  withUnique?: boolean;
  toChange: (cols: string[], name?: string, unique?: boolean) => DesignChange;
}) {
  const t = useT();
  const [cols, setCols] = useState(initial);
  const [name, setName] = useState("");
  const [unique, setUnique] = useState(false);
  return (
    <DesignDialog
      isOpen
      title={title}
      makeChange={() =>
        cols.length === 0 ? t("design.choose_columns") : toChange(cols, name || undefined, unique)
      }
      {...props}
    >
      {withName && (
        <Field
          label={t("design.object_name")}
          description={t("design.object_name_hint")}
          name="name"
          value={name}
          onChange={setName}
        />
      )}
      <ColumnPicker
        legend={t("design.columns")}
        columns={columns}
        value={cols}
        onChange={setCols}
      />
      {withUnique && (
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={unique} onChange={(e) => setUnique(e.target.checked)} />
          {t("design.unique_index")}
        </label>
      )}
    </DesignDialog>
  );
}

type Condition = { column: string; op: string; value: string };
const checkOps = ["eq", "ne", "lt", "le", "gt", "ge", "not_null"] as const;

function CheckDialog({ columns, ...props }: DialogProps & { columns: string[] }) {
  const t = useT();
  const [name, setName] = useState("");
  const [conds, setConds] = useState<Condition[]>([
    { column: columns[0] ?? "", op: "ge", value: "" },
  ]);
  const set = (i: number, patch: Partial<Condition>) =>
    setConds((list) => list.map((c, j) => (j === i ? { ...c, ...patch } : c)));
  return (
    <DesignDialog
      isOpen
      title={t("design.add_check")}
      makeChange={() => ({
        actions: [
          {
            kind: "add_check",
            name: name || undefined,
            conditions: conds.map((c) => ({
              column: c.column,
              op: c.op as Condition["op"] as never,
              value: c.op === "not_null" ? undefined : c.value,
            })),
          },
        ],
      })}
      {...props}
    >
      <Field
        label={t("design.object_name")}
        description={t("design.object_name_hint")}
        name="name"
        value={name}
        onChange={setName}
      />
      <p className="text-sm text-muted">{t("design.check_hint")}</p>
      {conds.map((c, i) => (
        <fieldset key={i} className="flex flex-col gap-2 rounded-md border border-line p-3">
          <legend className="px-1 text-sm font-medium">
            {t("design.check_condition_n", { n: i + 1 })}
          </legend>
          <SelectField
            id={`check-col-${i}`}
            label={t("design.check_column")}
            value={c.column}
            onChange={(v) => set(i, { column: v })}
            options={columns.map((x) => ({ value: x, label: x }))}
          />
          <SelectField
            id={`check-op-${i}`}
            label={t("design.check_op")}
            value={c.op}
            onChange={(v) => set(i, { op: v })}
            options={checkOps.map((o) => ({ value: o, label: t(`design.check_op_${o}`) }))}
          />
          {c.op !== "not_null" && (
            <Field
              label={t("design.check_value")}
              name={`check-value-${i}`}
              value={c.value}
              onChange={(v) => set(i, { value: v })}
            />
          )}
          {conds.length > 1 && (
            <Button
              variant="quiet"
              onPress={() => setConds((list) => list.filter((_, j) => j !== i))}
            >
              {t("design.remove_condition")}
            </Button>
          )}
        </fieldset>
      ))}
      <Button
        onPress={() =>
          setConds((list) => [...list, { column: columns[0] ?? "", op: "eq", value: "" }])
        }
      >
        {t("design.add_condition")}
      </Button>
    </DesignDialog>
  );
}

function ForeignKeyDialog({
  columns,
  engine,
  ...props
}: DialogProps & { columns: string[]; engine: Engine }) {
  const t = useT();
  const { target } = props;
  // On MariaDB the referenced "schema" is a database.
  const [refSchema, setRefSchema] = useState(engine === "mariadb" ? target.d : target.s);
  const [refTable, setRefTable] = useState("");
  const [cols, setCols] = useState<string[]>([]);
  const [refCols, setRefCols] = useState<Record<string, string>>({});
  const [onDelete, setOnDelete] = useState<string>("no_action");
  const [onUpdate, setOnUpdate] = useState<string>("no_action");
  const [tables, setTables] = useState<string[]>([]);
  const [refColumns, setRefColumns] = useState<string[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    const database = engine === "mariadb" ? refSchema : target.d;
    call(
      api.GET("/connections/{id}/objects", {
        params: {
          path: { id: target.c },
          query: { database, schema: engine === "mariadb" ? undefined : refSchema },
        },
      }),
    )
      .then(
        (list) => active && setTables(list.filter((o) => o.type === "table").map((o) => o.name)),
      )
      .catch((e: unknown) => active && setError(errorText(t, e)));
    return () => {
      active = false;
    };
  }, [engine, refSchema, target.c, target.d, t]);
  useEffect(() => {
    if (!refTable) return;
    let active = true;
    const database = engine === "mariadb" ? refSchema : target.d;
    call(
      api.GET("/connections/{id}/columns", {
        params: {
          path: { id: target.c },
          query: {
            database,
            schema: engine === "mariadb" ? undefined : refSchema,
            table: refTable,
          },
        },
      }),
    )
      .then((r) => active && setRefColumns(r.columns.map((c) => c.name)))
      .catch((e: unknown) => active && setError(errorText(t, e)));
    return () => {
      active = false;
    };
  }, [engine, refSchema, refTable, target.c, target.d, t]);

  const actionOptions = refActions.map((a) => ({
    value: a,
    label: t(`design.ref_${a}` as MessageId),
  }));
  return (
    <DesignDialog
      isOpen
      title={t("design.add_foreign_key")}
      makeChange={() => {
        if (cols.length === 0 || !refTable) return t("design.choose_columns");
        const refs = cols.map((c) => refCols[c] ?? "");
        if (refs.some((r) => !r)) return t("design.choose_ref_columns");
        return {
          actions: [
            {
              kind: "add_foreign_key",
              foreign_key: {
                columns: cols,
                ref_schema: refSchema,
                ref_table: refTable,
                ref_columns: refs,
                on_delete: onDelete as never,
                on_update: onUpdate as never,
              },
            },
          ],
        };
      }}
      {...props}
    >
      {error && <Alert>{error}</Alert>}
      <ColumnPicker
        legend={t("design.columns")}
        columns={columns}
        value={cols}
        onChange={setCols}
      />
      <Field
        label={engine === "mariadb" ? t("design.ref_database") : t("design.ref_schema")}
        name="ref-schema"
        value={refSchema}
        onChange={setRefSchema}
      />
      <SelectField
        id="fk-ref-table"
        label={t("design.ref_table")}
        value={refTable}
        onChange={setRefTable}
        options={[
          { value: "", label: t("sql.choose") },
          ...tables.map((x) => ({ value: x, label: x })),
        ]}
      />
      {refTable &&
        cols.map((c) => (
          <SelectField
            key={c}
            id={`fk-ref-${c}`}
            label={t("design.ref_column_for", { name: c })}
            value={refCols[c] ?? ""}
            onChange={(v) => setRefCols((m) => ({ ...m, [c]: v }))}
            options={[
              { value: "", label: t("sql.choose") },
              ...refColumns.map((x) => ({ value: x, label: x })),
            ]}
          />
        ))}
      <SelectField
        id="fk-on-delete"
        label={t("design.on_delete")}
        value={onDelete}
        onChange={setOnDelete}
        options={actionOptions}
      />
      <SelectField
        id="fk-on-update"
        label={t("design.on_update")}
        value={onUpdate}
        onChange={setOnUpdate}
        options={actionOptions}
      />
    </DesignDialog>
  );
}
