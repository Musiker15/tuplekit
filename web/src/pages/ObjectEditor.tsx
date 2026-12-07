// SPDX-License-Identifier: AGPL-3.0-only
// The definition editor: forms for a new PostgreSQL function, procedure or
// trigger, or for changing one. The server writes the statement from the
// fields and shows it once more before it runs. Views and MariaDB's objects
// are changed in the SQL editor.
import { useCallback, useId, useMemo, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import { SqlEditor } from "../components/SqlEditor";
import {
  Alert,
  Button,
  DialogFrame,
  Field,
  PageHeader,
  Section,
  SelectField,
  Status,
} from "../components/ui";
import { type MessageId, useT } from "../i18n";
import {
  bodyTemplate,
  type FormKind,
  formKinds,
  linesToArguments,
  orReplace,
} from "../lib/definition";
import { errorText } from "../lib/errors";
import {
  objectHref,
  parseObjectRef,
  parseSchemaRef,
  type SchemaObjectRef,
  type SchemaRef,
  sqlHref,
} from "../lib/explore";
import { useTreeRefresh } from "../lib/tree";
import { useLoad } from "../lib/useLoad";
import { canUseSqlEditor, useSession } from "../session";

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
};
type Request = Schemas["WriteDefinition"];
type Routine = Schemas["RoutineForm"];
type Argument = NonNullable<Routine["arguments"]>[number];
type Trigger = Schemas["TriggerForm"];
type Options = {
  languages: string[];
  trigger_functions: Schemas["QualifiedName"][];
  tables: { name: string; columns: string[] }[];
};
type RoutineSource = Schemas["RoutineSource"];
type TriggerSource = Schemas["TriggerSource"];

function RunDialog({
  connId,
  request,
  name,
  onClose,
  onDone,
}: {
  connId: string;
  request: Request;
  /** The replaced object, typed to confirm on production. */
  name: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const fetchPreview = useCallback(
    () =>
      call(
        api.POST("/connections/{id}/schema-objects/write/preview", {
          params: { path: { id: connId } },
          body: request,
        }),
      ) as Promise<Preview>,
    [connId, request],
  );
  const { data: preview, error: loadError } = useLoad(fetchPreview);
  // Errors of the database server come with its own message.
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    return e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text;
  };
  const apply = async () => {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await call(
        api.POST("/connections/{id}/schema-objects/write/apply", {
          params: { path: { id: connId } },
          body: { ...request, fingerprint: preview.fingerprint, confirm },
        }),
      );
      onDone();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <DialogFrame isOpen onOpenChange={(o) => !o && onClose()} title={t("obj.run_title")}>
      <div className="flex flex-col gap-4">
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {preview.confirm_required && (
              <Field
                label={t("design.confirm_label", { name })}
                name="confirm"
                value={confirm}
                onChange={setConfirm}
                autoComplete="off"
              />
            )}
          </>
        )}
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" onPress={() => void apply()} isDisabled={busy || !preview}>
            {t("design.apply")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

function Checkbox({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (v: boolean) => void;
}) {
  return (
    <label className="flex items-center gap-2">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

function ArgumentRow({
  id,
  n,
  value,
  onChange,
  onRemove,
}: {
  id: string;
  n: number;
  value: Argument;
  onChange: (a: Argument) => void;
  onRemove: () => void;
}) {
  const t = useT();
  return (
    <fieldset className="flex flex-col gap-3 rounded-md border border-line p-3">
      <legend className="px-1 text-sm font-medium">{t("obj.argument_n", { n })}</legend>
      <SelectField
        id={`${id}-mode`}
        label={t("obj.field.arg_mode")}
        value={value.mode}
        onChange={(mode) => onChange({ ...value, mode: mode as Argument["mode"] })}
        options={["in", "out", "inout", "variadic"].map((m) => ({
          value: m,
          label: m.toUpperCase(),
        }))}
      />
      <Field
        label={t("obj.field.arg_name")}
        name={`${id}-name`}
        value={value.name ?? ""}
        onChange={(name) => onChange({ ...value, name })}
        description={t("obj.field.arg_name_hint")}
        autoComplete="off"
      />
      <Field
        label={t("obj.field.arg_type")}
        name={`${id}-type`}
        value={value.type}
        onChange={(type) => onChange({ ...value, type })}
        autoComplete="off"
        required
      />
      <Field
        label={t("obj.field.arg_default")}
        name={`${id}-default`}
        value={value.default ?? ""}
        onChange={(v) => onChange({ ...value, default: v === "" ? null : v })}
        description={t("obj.field.arg_default_hint")}
        autoComplete="off"
      />
      <div>
        <Button onPress={onRemove}>{t("obj.remove_argument", { n })}</Button>
      </div>
    </fieldset>
  );
}

/** The fields of a function or procedure. */
function RoutineFields({
  kind,
  value,
  onChange,
  languages,
  source,
  namespace,
  onRun,
}: {
  kind: "function" | "procedure";
  value: Routine;
  onChange: (r: Routine) => void;
  languages: string[];
  /** The changed object; name, arguments and result stay. */
  source: RoutineSource | null;
  namespace: Record<string, string[]>;
  onRun: () => void;
}) {
  const t = useT();
  const id = useId();
  const args = value.arguments ?? [];
  const setArgs = (list: Argument[]) => onChange({ ...value, arguments: list });
  const returns = value.returns ?? { kind: "" };
  const language = languages.includes(value.language) ? languages : [value.language, ...languages];
  return (
    <div className="flex flex-col gap-4">
      {source ? (
        <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2">
          <dt className="text-muted">{t("obj.prop.arguments")}</dt>
          <dd className="font-mono break-all">{source.arguments || "–"}</dd>
          {kind === "function" && (
            <>
              <dt className="text-muted">{t("obj.prop.returns")}</dt>
              <dd className="font-mono break-all">{source.result}</dd>
            </>
          )}
        </dl>
      ) : (
        <>
          <Field
            label={t("obj.field.name")}
            name="name"
            value={value.name ?? ""}
            onChange={(name) => onChange({ ...value, name })}
            autoComplete="off"
            required
          />
          <fieldset className="flex flex-col gap-3">
            <legend className="text-sm font-medium">{t("obj.field.arguments")}</legend>
            {args.length === 0 && <p className="text-sm text-muted">{t("obj.no_arguments")}</p>}
            {args.map((a, i) => (
              <ArgumentRow
                // The position is the identity of an argument.
                // oxlint-disable-next-line react/no-array-index-key
                key={i}
                id={`${id}-arg-${i}`}
                n={i + 1}
                value={a}
                onChange={(next) => setArgs(args.map((x, j) => (j === i ? next : x)))}
                onRemove={() => setArgs(args.filter((_, j) => j !== i))}
              />
            ))}
            <div>
              <Button
                onPress={() =>
                  setArgs([...args, { mode: "in", name: "", type: "integer", default: null }])
                }
              >
                {t("obj.add_argument")}
              </Button>
            </div>
          </fieldset>
          {kind === "function" && (
            <>
              <SelectField
                id={`${id}-returns`}
                label={t("obj.field.returns")}
                value={returns.kind}
                onChange={(k) =>
                  onChange({ ...value, returns: { ...returns, kind: k as typeof returns.kind } })
                }
                options={(["type", "setof", "trigger", "void", ""] as const).map((k) => ({
                  value: k,
                  label: t(`obj.returns.${k || "out"}` as MessageId),
                }))}
              />
              {(returns.kind === "type" || returns.kind === "setof") && (
                <Field
                  label={t("obj.field.return_type")}
                  name="return-type"
                  value={returns.type ?? ""}
                  onChange={(type) => onChange({ ...value, returns: { ...returns, type } })}
                  autoComplete="off"
                  required
                />
              )}
            </>
          )}
        </>
      )}
      <SelectField
        id={`${id}-language`}
        label={t("obj.field.language")}
        value={value.language}
        onChange={(l) => onChange({ ...value, language: l })}
        options={language.map((l) => ({ value: l, label: l }))}
      />
      {kind === "function" && (
        <>
          <SelectField
            id={`${id}-volatility`}
            label={t("obj.field.volatility")}
            value={value.volatility ?? "volatile"}
            onChange={(v) => onChange({ ...value, volatility: v as Routine["volatility"] })}
            options={(["volatile", "stable", "immutable"] as const).map((v) => ({
              value: v,
              label: t(`obj.volatility.${v}`),
            }))}
          />
          <SelectField
            id={`${id}-parallel`}
            label={t("obj.field.parallel")}
            value={value.parallel ?? "unsafe"}
            onChange={(v) => onChange({ ...value, parallel: v as Routine["parallel"] })}
            options={(["unsafe", "restricted", "safe"] as const).map((v) => ({
              value: v,
              label: t(`obj.parallel.${v}`),
            }))}
          />
          <Checkbox
            label={t("obj.field.strict")}
            checked={value.strict ?? false}
            onChange={(strict) => onChange({ ...value, strict })}
          />
        </>
      )}
      <SelectField
        id={`${id}-security`}
        label={t("obj.field.security")}
        value={value.security}
        onChange={(v) => onChange({ ...value, security: v as Routine["security"] })}
        options={(["invoker", "definer"] as const).map((v) => ({
          value: v,
          label: t(`obj.security.${v}`),
        }))}
      />
      <SqlEditor
        id={`${id}-body`}
        label={t("obj.field.body")}
        description={t("obj.body_hint")}
        initial={value.body}
        engine="postgres"
        schema={namespace}
        onChange={(body) => onChange({ ...value, body })}
        onRun={onRun}
      />
    </div>
  );
}

/** A trigger function as a select value; names may contain dots. */
const fnKey = (f: Schemas["QualifiedName"]) => JSON.stringify([f.schema, f.name]);
const fnLabel = (f: Schemas["QualifiedName"]) => `${f.schema}.${f.name}`;

/** Adds or removes an item of a list. */
function toggle<T>(list: T[], item: T, on: boolean): T[] {
  return on ? [...list.filter((x) => x !== item), item] : list.filter((x) => x !== item);
}

/** The fields of a trigger. */
function TriggerFields({
  value,
  onChange,
  options,
  source,
}: {
  value: Trigger;
  onChange: (tr: Trigger) => void;
  options: Options;
  /** The changed trigger; name and table stay. */
  source: TriggerSource | null;
}) {
  const t = useT();
  const id = useId();
  const table = source?.table ?? value.table ?? "";
  const columns = options.tables.find((x) => x.name === table)?.columns ?? source?.columns ?? [];
  const events = value.events;
  const functions = options.trigger_functions.some((f) => fnKey(f) === fnKey(value.function))
    ? options.trigger_functions
    : [value.function, ...options.trigger_functions].filter((f) => f.name !== "");
  return (
    <div className="flex flex-col gap-4">
      {source ? null : (
        <>
          <Field
            label={t("obj.field.name")}
            name="name"
            value={value.name ?? ""}
            onChange={(name) => onChange({ ...value, name })}
            autoComplete="off"
            required
          />
          {options.tables.length === 0 ? (
            <Alert>{t("obj.no_tables")}</Alert>
          ) : (
            <SelectField
              id={`${id}-table`}
              label={t("obj.field.table")}
              value={table}
              onChange={(tb) => onChange({ ...value, table: tb, columns: [] })}
              options={options.tables.map((x) => ({ value: x.name, label: x.name }))}
            />
          )}
        </>
      )}
      <SelectField
        id={`${id}-timing`}
        label={t("obj.field.timing")}
        value={value.timing}
        onChange={(v) => onChange({ ...value, timing: v as Trigger["timing"] })}
        options={(["before", "after", "instead_of"] as const).map((v) => ({
          value: v,
          label: t(`obj.timing.${v}`),
        }))}
      />
      <fieldset className="flex flex-col gap-2">
        <legend className="text-sm font-medium">{t("obj.field.events")}</legend>
        {(["insert", "update", "delete", "truncate"] as const).map((e) => (
          <Checkbox
            key={e}
            label={e.toUpperCase()}
            checked={events.includes(e)}
            onChange={(on) =>
              onChange({
                ...value,
                events: toggle(events, e, on),
                columns: e === "update" && !on ? [] : value.columns,
              })
            }
          />
        ))}
      </fieldset>
      {events.includes("update") && columns.length > 0 && (
        <fieldset className="flex flex-col gap-2" aria-describedby={`${id}-columns-hint`}>
          <legend className="text-sm font-medium">{t("obj.field.columns")}</legend>
          <p id={`${id}-columns-hint`} className="text-sm text-muted">
            {t("obj.field.columns_hint")}
          </p>
          {columns.map((c) => (
            <Checkbox
              key={c}
              label={c}
              checked={(value.columns ?? []).includes(c)}
              onChange={(on) => onChange({ ...value, columns: toggle(value.columns ?? [], c, on) })}
            />
          ))}
        </fieldset>
      )}
      <SelectField
        id={`${id}-level`}
        label={t("obj.field.level")}
        value={value.level}
        onChange={(v) => onChange({ ...value, level: v as Trigger["level"] })}
        options={(["row", "statement"] as const).map((v) => ({
          value: v,
          label: t(`obj.level.${v}`),
        }))}
      />
      {functions.length === 0 ? (
        <Alert>{t("obj.no_trigger_functions")}</Alert>
      ) : (
        <SelectField
          id={`${id}-function`}
          label={t("obj.field.function")}
          description={t("obj.field.function_hint")}
          value={fnKey(value.function)}
          onChange={(k) => {
            const f = functions.find((x) => fnKey(x) === k);
            if (f) onChange({ ...value, function: f });
          }}
          options={functions.map((f) => ({ value: fnKey(f), label: fnLabel(f) }))}
        />
      )}
      <Field
        label={t("obj.field.trigger_args")}
        name="trigger-arguments"
        value={(value.arguments ?? []).join("\n")}
        onChange={(text) => onChange({ ...value, arguments: linesToArguments(text) })}
        description={t("obj.field.trigger_args_hint")}
        multiline
      />
    </div>
  );
}

function newRoutine(kind: "function" | "procedure", languages: string[]): Routine {
  const language = languages.includes("plpgsql") ? "plpgsql" : (languages[0] ?? "sql");
  return {
    name: "",
    arguments: [],
    returns: kind === "function" ? { kind: "type", type: "integer" } : { kind: "" },
    language,
    volatility: kind === "function" ? "volatile" : "",
    strict: false,
    security: "invoker",
    parallel: kind === "function" ? "unsafe" : "",
    body: bodyTemplate(kind, language),
  };
}

function newTrigger(options: Options): Trigger {
  return {
    name: "",
    table: options.tables[0]?.name ?? "",
    timing: "before",
    events: ["insert"],
    columns: [],
    level: "row",
    function: options.trigger_functions[0] ?? { schema: "", name: "" },
    arguments: [],
  };
}

/** The form for one object and the button that shows its SQL. */
function DefinitionForm({
  where,
  kind,
  replaces,
  routineSource,
  triggerSource,
  options,
  onDone,
}: {
  where: SchemaRef;
  kind: FormKind;
  replaces: SchemaObjectRef | null;
  routineSource: RoutineSource | null;
  triggerSource: TriggerSource | null;
  options: Options;
  onDone: () => void;
}) {
  const t = useT();
  const [routine, setRoutine] = useState<Routine>(() =>
    routineSource
      ? {
          language: routineSource.language,
          volatility: (routineSource.volatility || "") as Routine["volatility"],
          strict: routineSource.strict,
          security: routineSource.security as Routine["security"],
          parallel: (routineSource.parallel || "") as Routine["parallel"],
          body: routineSource.body,
        }
      : newRoutine(kind === "procedure" ? "procedure" : "function", options.languages),
  );
  const [trigger, setTrigger] = useState<Trigger>(() =>
    triggerSource
      ? {
          timing: triggerSource.timing,
          events: triggerSource.events,
          columns: triggerSource.columns,
          level: triggerSource.level,
          function: triggerSource.function,
          arguments: triggerSource.arguments,
        }
      : newTrigger(options),
  );
  const [request, setRequest] = useState<Request | null>(null);
  const namespace = useMemo(() => {
    const ns: Record<string, string[]> = {};
    for (const tc of options.tables) ns[tc.name] = tc.columns;
    return ns;
  }, [options.tables]);
  const show = () =>
    setRequest({
      database: where.d,
      schema: where.s,
      kind,
      replaces: replaces ? { name: replaces.o, signature: replaces.g || undefined } : undefined,
      ...(kind === "trigger" ? { trigger } : { routine }),
    });
  return (
    <div className="flex flex-col gap-4">
      {kind === "trigger" ? (
        <TriggerFields
          value={trigger}
          onChange={setTrigger}
          options={options}
          source={triggerSource}
        />
      ) : (
        <RoutineFields
          kind={kind}
          value={routine}
          onChange={setRoutine}
          languages={options.languages}
          source={routineSource}
          namespace={namespace}
          onRun={show}
        />
      )}
      <div>
        <Button variant="primary" onPress={show}>
          {t("design.show_sql")}
        </Button>
      </div>
      {request && (
        <RunDialog
          connId={where.c}
          request={request}
          name={replaces?.o ?? ""}
          onClose={() => setRequest(null)}
          onDone={() => {
            setRequest(null);
            onDone();
          }}
        />
      )}
    </div>
  );
}

export function ObjectEditorPage({ mode }: { mode: "new" | "edit" }) {
  const { search } = useLocation();
  // Another object or schema starts with a fresh form, kind and status.
  return <ObjectEditor key={search} mode={mode} search={search} />;
}

function ObjectEditor({ mode, search }: { mode: "new" | "edit"; search: string }) {
  const t = useT();
  const navigate = useNavigate();
  const { session } = useSession();
  const refreshTree = useTreeRefresh();
  const objectRef = useMemo(
    () => (mode === "edit" ? parseObjectRef(search) : null),
    [mode, search],
  );
  const schemaRef = useMemo(
    () => (mode === "new" ? parseSchemaRef(search) : objectRef),
    [mode, search, objectRef],
  );
  const c = schemaRef?.c ?? "";
  const d = schemaRef?.d ?? "";
  const s = schemaRef?.s ?? "";
  const k = objectRef?.k ?? "";
  const o = objectRef?.o ?? "";
  const g = objectRef?.g ?? "";
  const fetchStart = useCallback(async () => {
    if (!c) return null;
    const conn = await call(api.GET("/connections/{id}", { params: { path: { id: c } } }));
    if (conn.engine !== "postgres") return { conn, definition: null, options: null };
    const definition =
      mode === "edit"
        ? await call(
            api.GET("/connections/{id}/schema-objects/definition", {
              params: {
                path: { id: c },
                query: {
                  database: d,
                  schema: s || undefined,
                  kind: k as Schemas["SchemaObject"]["kind"],
                  name: o,
                  signature: g || undefined,
                },
              },
            }),
          )
        : null;
    if (definition && !definition.editable) return { conn, definition, options: null };
    const options = await call(
      api.GET("/connections/{id}/schema-objects/write/options", {
        params: { path: { id: c }, query: { database: d, schema: s } },
      }),
    );
    return { conn, definition, options };
  }, [mode, c, d, s, k, o, g]);
  const { data, error, reload } = useLoad(fetchStart);
  const [kind, setKind] = useState<FormKind>("function");
  const [saved, setSaved] = useState(false);
  // A saved object starts the form over.
  const [round, setRound] = useState(0);

  if (!schemaRef)
    return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const where = [data?.conn.name ?? "…", d, ...(s ? [s] : [])].join(" › ");
  const toSql = (sql: string) =>
    void navigate(sqlHref({ c, d, s }), { state: { sql: orReplace(sql) } });

  if (data && data.conn.engine !== "postgres") {
    return (
      <>
        <PageHeader
          title={mode === "new" ? t("obj.new_title") : t("obj.edit_title", { name: o })}
        />
        <Alert>{t("obj.mariadb_hint")}</Alert>
        {canUseSqlEditor(session, c, data.conn.engine, d) && (
          <p>
            <Link to={sqlHref({ c, d, s })} className="text-accent underline">
              {t("explore.open_sql")}
            </Link>
          </p>
        )}
      </>
    );
  }

  if (mode === "edit" && objectRef) {
    const def = data?.definition;
    const unsupported = def?.source?.unsupported;
    return (
      <>
        <PageHeader
          title={t("obj.edit_title", { name: o })}
          description={t(k === "trigger" ? "obj.edit_trigger_intro" : "obj.edit_intro")}
        />
        {error !== null && <Alert>{errorText(t, error)}</Alert>}
        {def && !def.editable && (
          <Alert>
            {unsupported
              ? t(`obj.form_unsupported.${unsupported}` as MessageId)
              : t("obj.edit_not_allowed")}
          </Alert>
        )}
        {def &&
          !def.editable &&
          def.sql_editable &&
          def.definition.definition &&
          // The account cannot use the language in the SQL editor either.
          unsupported !== "language_usage" && (
            <div>
              <Button onPress={() => toSql(def.definition.definition)}>{t("obj.edit_sql")}</Button>
            </div>
          )}
        {def?.editable && def.source && data?.options && (
          <Section title={t("obj.definition")}>
            <DefinitionForm
              where={{ c, d, s }}
              kind={k as FormKind}
              replaces={objectRef}
              routineSource={k === "trigger" ? null : (def.source as RoutineSource)}
              triggerSource={k === "trigger" ? (def.source as TriggerSource) : null}
              options={data.options}
              onDone={() => {
                refreshTree();
                void navigate(objectHref(objectRef), { replace: true });
              }}
            />
          </Section>
        )}
      </>
    );
  }

  return (
    <>
      <PageHeader title={t("obj.new_title")} description={t("obj.new_intro", { where })} />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      <Status>{saved ? t("obj.saved") : null}</Status>
      {data?.options && (
        <Section title={t("obj.definition")}>
          <div className="flex flex-col gap-4">
            <SelectField
              id="object-kind"
              label={t("obj.kind_label")}
              value={kind}
              onChange={(v) => {
                setKind(v as FormKind);
                setSaved(false);
              }}
              options={formKinds.map((x) => ({ value: x, label: t(`obj.kind.${x}` as MessageId) }))}
            />
            <DefinitionForm
              key={`${kind}-${round}`}
              where={{ c, d, s }}
              kind={kind}
              replaces={null}
              routineSource={null}
              triggerSource={null}
              options={data.options}
              onDone={() => {
                setSaved(true);
                setRound((n) => n + 1);
                refreshTree();
                // A new trigger function belongs in the list of the trigger form.
                void reload();
              }}
            />
          </div>
        </Section>
      )}
    </>
  );
}
