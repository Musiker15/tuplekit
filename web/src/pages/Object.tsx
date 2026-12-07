// SPDX-License-Identifier: AGPL-3.0-only
// A function, procedure, trigger, sequence, type, domain or event: its
// details, its definition as the server writes it, and dropping it with an
// SQL preview.
import { useCallback, useMemo, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import {
  Alert,
  Button,
  DialogFrame,
  EmptyState,
  Field,
  PageHeader,
  Section,
} from "../components/ui";
import { catalogs, type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { orReplace } from "../lib/definition";
import { objectEditHref, parseObjectRef, type SchemaObjectRef, sqlHref } from "../lib/explore";
import { useTreeRefresh } from "../lib/tree";
import { useLoad } from "../lib/useLoad";

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  transactional: boolean;
};

function known(id: string): id is MessageId {
  return id in catalogs.en;
}

function DropDialog({
  target,
  onClose,
  onDropped,
}: {
  target: SchemaObjectRef;
  onClose: () => void;
  onDropped: () => void;
}) {
  const t = useT();
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const body = useMemo(
    () => ({
      database: target.d,
      schema: target.s || undefined,
      kind: target.k as Schemas["DropObject"]["kind"],
      name: target.o,
      signature: target.g || undefined,
    }),
    [target],
  );
  const fetchPreview = useCallback(
    () =>
      call(
        api.POST("/connections/{id}/schema-objects/drop/preview", {
          params: { path: { id: target.c } },
          body,
        }),
      ) as Promise<Preview>,
    [target.c, body],
  );
  const { data: preview, error: loadError } = useLoad(fetchPreview);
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
        api.POST("/connections/{id}/schema-objects/drop/apply", {
          params: { path: { id: target.c } },
          body: { ...body, fingerprint: preview.fingerprint, confirm },
        }),
      );
      onDropped();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t("obj.drop_title", { name: target.o })}
    >
      <div className="flex flex-col gap-4">
        <p>{t("obj.drop_intro")}</p>
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {!preview.transactional && (
              <Alert tone="warning">{t("design.not_transactional")}</Alert>
            )}
            {preview.confirm_required && (
              <Field
                label={t("design.confirm_label", { name: target.o })}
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
          <Button variant="danger" onPress={() => void apply()} isDisabled={busy || !preview}>
            {t("obj.drop")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

export function ObjectPage() {
  const t = useT();
  const { search } = useLocation();
  const navigate = useNavigate();
  const refreshTree = useTreeRefresh();
  // Stable while the address stays the same, so the dialog keeps its preview.
  const ref = useMemo(() => parseObjectRef(search), [search]);
  const [dropping, setDropping] = useState(false);
  const c = ref?.c ?? "";
  const d = ref?.d ?? "";
  const s = ref?.s ?? "";
  const k = ref?.k ?? "";
  const o = ref?.o ?? "";
  const g = ref?.g ?? "";
  const fetchDefinition = useCallback(
    () =>
      !c
        ? Promise.resolve(null)
        : call(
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
          ),
    [c, d, s, k, o, g],
  );
  const { data, error } = useLoad(fetchDefinition);
  if (!ref) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const kindId = `obj.kind.${k}`;
  const kindLabel = known(kindId) ? t(kindId) : k;
  const where = [d, ...(s ? [s] : [])].join(" › ");
  const def = data?.definition;
  // Objects without a form are changed in the SQL editor, starting from
  // the server's definition.
  const sqlChange =
    !data?.editable &&
    Boolean(data?.sql_editable && def?.definition) &&
    data?.source?.unsupported !== "language_usage" &&
    ["view", "function", "procedure", "trigger", "event"].includes(k);
  return (
    <>
      <PageHeader
        title={g && k !== "trigger" ? `${o}(${g})` : o}
        description={t("obj.in", { kind: kindLabel, where })}
        actions={
          (data?.editable || sqlChange || data?.writable) && (
            <div className="flex flex-wrap gap-2">
              {data?.editable && (
                <Button onPress={() => void navigate(objectEditHref(ref))}>{t("obj.edit")}</Button>
              )}
              {sqlChange && (
                <Button
                  onPress={() =>
                    void navigate(sqlHref(ref), {
                      state: { sql: orReplace(def?.definition ?? "") },
                    })
                  }
                >
                  {t("obj.edit_sql")}
                </Button>
              )}
              {data?.writable && (
                <Button variant="danger" onPress={() => setDropping(true)}>
                  {t("obj.drop")}
                </Button>
              )}
            </div>
          )
        }
      />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {def && (
        <>
          <Section title={t("obj.properties")}>
            <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2 text-sm">
              {def.object.table && k === "trigger" && (
                <div className="contents">
                  <dt className="font-medium">{t("obj.prop.table")}</dt>
                  <dd className="break-all">{def.object.table}</dd>
                </div>
              )}
              {def.properties
                .filter((p) => p.value !== "" && !(k === "trigger" && p.key === "table"))
                .map((p) => {
                  const id = `obj.prop.${p.key}`;
                  return (
                    <div key={p.key} className="contents">
                      <dt className="font-medium">{known(id) ? t(id) : p.key}</dt>
                      <dd className="font-mono break-all">{p.value}</dd>
                    </div>
                  );
                })}
              {def.object.comment && (
                <div className="contents">
                  <dt className="font-medium">{t("obj.comment")}</dt>
                  <dd className="break-words">{def.object.comment}</dd>
                </div>
              )}
            </dl>
          </Section>
          <Section title={t("obj.definition")}>
            {def.definition ? (
              <pre className="overflow-x-auto rounded-md border border-line bg-surface p-3 font-mono text-sm whitespace-pre-wrap">
                {def.definition}
              </pre>
            ) : (
              <EmptyState title={t("obj.definition_missing")} />
            )}
          </Section>
        </>
      )}
      {dropping && (
        <DropDialog
          target={ref}
          onClose={() => setDropping(false)}
          onDropped={() => {
            setDropping(false);
            refreshTree();
            // Like a dropped table in the designer: back to the overview.
            void navigate("/", { replace: true });
          }}
        />
      )}
    </>
  );
}
