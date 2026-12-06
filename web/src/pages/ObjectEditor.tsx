// SPDX-License-Identifier: AGPL-3.0-only
// The definition editor: a CREATE statement for a new view, function,
// procedure, trigger or event, or CREATE OR REPLACE for an existing one.
// Like every change, the SQL is shown once more before it runs.
import { useCallback, useId, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import { type Engine, SqlEditor } from "../components/SqlEditor";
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
  type DefinitionKind,
  definitionKinds,
  definitionTemplate,
  orReplace,
} from "../lib/definition";
import { errorText } from "../lib/errors";
import { objectHref, parseObjectRef, parseSchemaRef, type SchemaObjectRef } from "../lib/explore";
import { useTreeRefresh } from "../lib/tree";
import { useLoad } from "../lib/useLoad";

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
};
type Request = Schemas["WriteDefinition"];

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

/** The editor itself, once the starting text is known. */
function Editor({
  engine,
  connId,
  database,
  schema,
  initial,
  kind,
  replaces,
  onDone,
}: {
  engine: Engine;
  connId: string;
  database: string;
  schema: string;
  initial: string;
  kind: DefinitionKind;
  replaces: SchemaObjectRef | null;
  onDone: () => void;
}) {
  const t = useT();
  const uid = useId();
  const text = useRef(initial);
  const [request, setRequest] = useState<Request | null>(null);
  const fetchCompletion = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/completion", {
          params: { path: { id: connId }, query: { database, schema: schema || undefined } },
        }),
      ),
    [connId, database, schema],
  );
  const completion = useLoad(fetchCompletion);
  const namespace = useMemo(() => {
    const ns: Record<string, string[]> = {};
    for (const tc of completion.data?.tables ?? []) ns[tc.name] = tc.columns;
    return ns;
  }, [completion.data]);
  const show = () =>
    setRequest({
      database,
      schema: schema || undefined,
      kind,
      sql: text.current,
      replaces: replaces ? { name: replaces.o, signature: replaces.g || undefined } : undefined,
    });
  return (
    <>
      <SqlEditor
        id={`${uid}-editor`}
        label={t("obj.statement")}
        description={t("obj.keyboard_hint")}
        initial={initial}
        engine={engine}
        schema={namespace}
        onChange={(v) => {
          text.current = v;
        }}
        onRun={show}
      />
      <p className="text-sm text-muted">{t("obj.keyboard_hint")}</p>
      <div>
        <Button variant="primary" onPress={show}>
          {t("design.show_sql")}
        </Button>
      </div>
      {request && (
        <RunDialog
          connId={connId}
          request={request}
          name={replaces?.o ?? ""}
          onClose={() => setRequest(null)}
          onDone={() => {
            setRequest(null);
            onDone();
          }}
        />
      )}
    </>
  );
}

export function ObjectEditorPage({ mode }: { mode: "new" | "edit" }) {
  const { search } = useLocation();
  // Another object or schema starts with a fresh editor, kind and status.
  return <ObjectEditor key={search} mode={mode} search={search} />;
}

function ObjectEditor({ mode, search }: { mode: "new" | "edit"; search: string }) {
  const t = useT();
  const navigate = useNavigate();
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
    if (mode === "new") return { conn, definition: null };
    const def = await call(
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
    );
    return { conn, definition: def };
  }, [mode, c, d, s, k, o, g]);
  const { data, error } = useLoad(fetchStart);
  const [kind, setKind] = useState<DefinitionKind>("function");
  // Choosing another kind starts over with an example of that kind.
  const [version, setVersion] = useState(0);
  const [saved, setSaved] = useState(false);

  if (!schemaRef)
    return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const engine: Engine = data?.conn.engine === "mariadb" ? "mariadb" : "postgres";
  const where = [data?.conn.name ?? "…", d, ...(s ? [s] : [])].join(" › ");

  if (mode === "edit" && objectRef) {
    const def = data?.definition;
    return (
      <>
        <PageHeader title={t("obj.edit_title", { name: o })} description={t("obj.edit_intro")} />
        {error !== null && <Alert>{errorText(t, error)}</Alert>}
        {def && !def.editable && <Alert>{t("obj.edit_not_allowed")}</Alert>}
        {def?.editable && !def.definition.definition && (
          <Alert>{t("obj.definition_missing")}</Alert>
        )}
        {def?.editable && def.definition.definition && (
          <Section title={t("obj.definition")}>
            <div className="flex flex-col gap-3">
              <Editor
                engine={engine}
                connId={c}
                database={d}
                schema={s}
                initial={orReplace(def.definition.definition)}
                kind={k as DefinitionKind}
                replaces={objectRef}
                onDone={() => {
                  refreshTree();
                  void navigate(objectHref(objectRef), { replace: true });
                }}
              />
            </div>
          </Section>
        )}
      </>
    );
  }

  const kinds = definitionKinds(engine);
  return (
    <>
      <PageHeader
        title={t("obj.new_title")}
        description={t(engine === "mariadb" ? "obj.new_intro_mariadb" : "obj.new_intro_postgres", {
          where,
        })}
      />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      <Status>{saved ? t("obj.saved") : null}</Status>
      {data && (
        <Section title={t("obj.definition")}>
          <div className="flex flex-col gap-3">
            <SelectField
              id="object-kind"
              label={t("obj.kind_label")}
              value={kinds.includes(kind) ? kind : "function"}
              onChange={(v) => {
                setKind(v as DefinitionKind);
                setVersion((n) => n + 1);
                setSaved(false);
              }}
              options={kinds.map((x) => ({ value: x, label: t(`obj.kind.${x}` as MessageId) }))}
              description={t("obj.kind_hint")}
            />
            <Editor
              key={`${engine}-${version}`}
              engine={engine}
              connId={c}
              database={d}
              schema={s}
              initial={definitionTemplate(engine, kinds.includes(kind) ? kind : "function")}
              kind={kinds.includes(kind) ? kind : "function"}
              replaces={null}
              onDone={() => {
                setSaved(true);
                refreshTree();
              }}
            />
          </div>
        </Section>
      )}
    </>
  );
}
