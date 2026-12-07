// SPDX-License-Identifier: AGPL-3.0-only
// A function, procedure, trigger, sequence, type, domain, event, view or
// materialized view: its details, its definition as the server writes it,
// and dropping it or acting on it (restart, switch on or off, refresh) with
// an SQL preview.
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
  Status,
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
  transactional?: boolean;
};

/** What the dialog does: drop the object or one of the object actions. */
type Act = "drop" | Schemas["ObjectAction"]["action"];

const actLabels: Record<Act, MessageId> = {
  drop: "obj.act.drop",
  restart: "obj.act.restart",
  enable: "obj.act.enable",
  disable: "obj.act.disable",
  refresh: "obj.act.refresh",
  refresh_concurrently: "obj.act.refresh_concurrently",
};

const actTitles: Record<Act, MessageId> = {
  drop: "obj.act_title.drop",
  restart: "obj.act_title.restart",
  enable: "obj.act_title.enable",
  disable: "obj.act_title.disable",
  refresh: "obj.act_title.refresh",
  refresh_concurrently: "obj.act_title.refresh_concurrently",
};

const actIntros: Record<Act, MessageId> = {
  drop: "obj.act_intro.drop",
  restart: "obj.act_intro.restart",
  enable: "obj.act_intro.enable",
  disable: "obj.act_intro.disable",
  refresh: "obj.act_intro.refresh",
  refresh_concurrently: "obj.act_intro.refresh_concurrently",
};

function known(id: string): id is MessageId {
  return id in catalogs.en;
}

/**
 * Shows the SQL of dropping an object or of an action on it, then runs it.
 * Restarting a sequence asks for the new value first; the preview follows
 * the value.
 */
function ActionDialog({
  target,
  act,
  onClose,
  onDone,
}: {
  target: SchemaObjectRef;
  act: Act;
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const needsValue = act === "restart";
  const [value, setValue] = useState("");
  // The value the shown preview belongs to.
  const [asked, setAsked] = useState(needsValue ? null : "");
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
  const fetchPreview = useCallback((): Promise<Preview | null> => {
    if (asked === null) return Promise.resolve(null);
    if (act === "drop") {
      return call(
        api.POST("/connections/{id}/schema-objects/drop/preview", {
          params: { path: { id: target.c } },
          body,
        }),
      );
    }
    return call(
      api.POST("/connections/{id}/schema-objects/action/preview", {
        params: { path: { id: target.c } },
        body: {
          ...body,
          kind: body.kind as Schemas["ObjectAction"]["kind"],
          action: act,
          value: asked || undefined,
        },
      }),
    );
  }, [target.c, body, act, asked]);
  const { data: preview, error: loadError } = useLoad(fetchPreview);
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    return e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text;
  };
  const apply = async () => {
    if (!preview || asked === null) return;
    setBusy(true);
    setError("");
    try {
      if (act === "drop") {
        await call(
          api.POST("/connections/{id}/schema-objects/drop/apply", {
            params: { path: { id: target.c } },
            body: { ...body, fingerprint: preview.fingerprint, confirm },
          }),
        );
      } else {
        await call(
          api.POST("/connections/{id}/schema-objects/action/apply", {
            params: { path: { id: target.c } },
            body: {
              ...body,
              kind: body.kind as Schemas["ObjectAction"]["kind"],
              action: act,
              value: asked || undefined,
              fingerprint: preview.fingerprint,
              confirm,
            },
          }),
        );
      }
      onDone();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const label = t(actLabels[act]);
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t(actTitles[act], { name: target.o })}
    >
      <div className="flex flex-col gap-4">
        <p>{t(actIntros[act])}</p>
        {needsValue && (
          <form
            className="flex flex-wrap items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              setAsked(value.trim());
            }}
          >
            <Field
              label={t("obj.restart_value")}
              name="value"
              value={value}
              onChange={(v) => {
                setValue(v);
                setAsked(null);
              }}
              maxLength={32}
              autoComplete="off"
              required
            />
            <Button type="submit">{t("design.show_sql")}</Button>
          </form>
        )}
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {preview.transactional === false && (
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
          <Button
            variant={act === "drop" ? "danger" : "primary"}
            onPress={() => void apply()}
            isDisabled={busy || !preview}
          >
            {label}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

/** The actions an object offers besides editing and dropping. */
function actionsOf(kind: string, props: { key: string; value: string }[]): Act[] {
  const prop = (key: string) => props.find((p) => p.key === key)?.value ?? "";
  switch (kind) {
    case "sequence":
      return ["restart"];
    case "event":
      return [prop("status") === "enabled" ? "disable" : "enable"];
    case "materialized_view":
      // CONCURRENTLY needs data and a unique index.
      return prop("populated") === "yes" && prop("unique_index") === "yes"
        ? ["refresh", "refresh_concurrently"]
        : ["refresh"];
  }
  return [];
}

export function ObjectPage() {
  const t = useT();
  const { search } = useLocation();
  const navigate = useNavigate();
  const refreshTree = useTreeRefresh();
  // Stable while the address stays the same, so the dialog keeps its preview.
  const ref = useMemo(() => parseObjectRef(search), [search]);
  const [acting, setActing] = useState<Act | null>(null);
  const [done, setDone] = useState("");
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
  const { data, error, reload } = useLoad(fetchDefinition);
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
              {data?.writable &&
                actionsOf(k, data.definition.properties).map((a) => (
                  <Button
                    key={a}
                    onPress={() => {
                      setDone("");
                      setActing(a);
                    }}
                  >
                    {t(actLabels[a])}
                  </Button>
                ))}
              {data?.writable && (
                <Button variant="danger" onPress={() => setActing("drop")}>
                  {t("obj.drop")}
                </Button>
              )}
            </div>
          )
        }
      />
      <Status>{done}</Status>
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
      {acting && (
        <ActionDialog
          target={ref}
          act={acting}
          onClose={() => setActing(null)}
          onDone={() => {
            setActing(null);
            if (acting === "drop") {
              refreshTree();
              // Like a dropped table in the designer: back to the overview.
              void navigate("/", { replace: true });
              return;
            }
            setDone(t("obj.act_done"));
            void reload();
          }}
        />
      )}
    </>
  );
}
