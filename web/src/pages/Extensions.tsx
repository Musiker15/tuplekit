// SPDX-License-Identifier: AGPL-3.0-only
// The extensions of a PostgreSQL database: the installed ones with update
// and remove, and the ones the server offers with install. Every change
// shows its statement first.
import { useCallback, useMemo, useState } from "react";
import { useLocation } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import {
  Alert,
  Badge,
  Button,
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
import { useLoad } from "../lib/useLoad";

type Extension = Schemas["Extension"];
type Action = Schemas["ExtensionChange"]["action"];

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
};

const th = "py-2 pr-3 text-left font-semibold";
const td = "py-2 pr-3 align-top";

const titles: Record<Action, MessageId> = {
  install: "ext.title_install",
  update: "ext.title_update",
  remove: "ext.title_remove",
};
const intros: Record<Action, MessageId> = {
  install: "ext.intro_install",
  update: "ext.intro_update",
  remove: "ext.intro_remove",
};
const labels: Record<Action, MessageId> = {
  install: "ext.install",
  update: "ext.update",
  remove: "ext.remove",
};

/** The choices of a change; the preview shows the statement for them. */
type Choice = { schema: string; version: string; cascade: boolean };

function firstChoice(action: Action, ext: Extension): Choice {
  if (action === "update") {
    const version = ext.updates.includes(ext.default) ? ext.default : (ext.updates.at(-1) ?? "");
    return { schema: "", version, cascade: false };
  }
  return { schema: "", version: "", cascade: ext.requires.length > 0 };
}

function ExtensionDialog({
  c,
  d,
  ext,
  action,
  schemas,
  onClose,
  onDone,
}: {
  c: string;
  d: string;
  ext: Extension;
  action: Action;
  schemas: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const [choice, setChoice] = useState<Choice>(() => firstChoice(action, ext));
  // The choice the shown preview belongs to; removing has nothing to choose.
  const [asked, setAsked] = useState<Choice | null>(
    action === "remove" ? firstChoice(action, ext) : null,
  );
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const body = useCallback(
    (ch: Choice) => ({
      database: d,
      action,
      name: ext.name,
      schema: ch.schema || undefined,
      version: ch.version || undefined,
      cascade: ch.cascade || undefined,
    }),
    [d, action, ext.name],
  );
  const fetchPreview = useCallback(
    (): Promise<Preview | null> =>
      asked === null
        ? Promise.resolve(null)
        : call(
            api.POST("/connections/{id}/extensions/preview", {
              params: { path: { id: c } },
              body: body(asked),
            }),
          ),
    [c, body, asked],
  );
  const { data: preview, error: loadError } = useLoad(fetchPreview);
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    return e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text;
  };
  const change = (next: Partial<Choice>) => {
    setChoice((cur) => ({ ...cur, ...next }));
    setAsked(null);
    setError("");
  };
  const apply = async () => {
    if (!preview || asked === null) return;
    setBusy(true);
    setError("");
    try {
      await call(
        api.POST("/connections/{id}/extensions/apply", {
          params: { path: { id: c } },
          body: { ...body(asked), fingerprint: preview.fingerprint, confirm },
        }),
      );
      onDone();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const versions = action === "update" ? ext.updates : ext.versions;
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t(titles[action], { name: ext.name })}
    >
      <div className="flex flex-col gap-4">
        <p>{t(intros[action])}</p>
        {action !== "remove" && (
          <form
            className="flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              setAsked(choice);
            }}
          >
            {action === "install" && (
              <SelectField
                id="ext-schema"
                label={t("ext.schema")}
                value={choice.schema}
                onChange={(v) => change({ schema: v })}
                options={[
                  { value: "", label: t("ext.schema_default") },
                  ...schemas.map((s) => ({ value: s, label: s })),
                ]}
              />
            )}
            <SelectField
              id="ext-version"
              label={t("ext.version")}
              value={choice.version}
              onChange={(v) => change({ version: v })}
              options={[
                ...(action === "install"
                  ? [{ value: "", label: t("ext.version_default", { version: ext.default }) }]
                  : []),
                ...versions.map((v) => ({ value: v, label: v })),
              ]}
            />
            {action === "install" &&
              (ext.requires.length > 0 ||
                (choice.version !== "" && choice.version !== ext.default)) && (
                <label className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={choice.cascade}
                    onChange={(e) => change({ cascade: e.target.checked })}
                  />
                  {/* The server lists what the default version needs. */}
                  {choice.version === "" || choice.version === ext.default
                    ? t("ext.cascade", { list: ext.requires.join(", ") })
                    : t("ext.cascade_any")}
                </label>
              )}
            <div>
              <Button type="submit">{t("design.show_sql")}</Button>
            </div>
          </form>
        )}
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {preview.confirm_required && (
              <Field
                label={t("design.confirm_label", { name: ext.name })}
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
            variant={action === "remove" ? "danger" : "primary"}
            onPress={() => void apply()}
            isDisabled={busy || !preview}
          >
            {t(labels[action])}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

export function ExtensionsPage() {
  const t = useT();
  const { search } = useLocation();
  const params = useMemo(() => new URLSearchParams(search), [search]);
  const c = params.get("c") ?? "";
  const d = params.get("d") ?? "";
  const [query, setQuery] = useState("");
  const [acting, setActing] = useState<{ ext: Extension; action: Action } | null>(null);
  const [done, setDone] = useState("");
  const fetchAll = useCallback(async () => {
    if (!c || !d) return null;
    const [conn, list, schemas] = await Promise.all([
      call(api.GET("/connections/{id}", { params: { path: { id: c } } })),
      call(
        api.GET("/connections/{id}/extensions", {
          params: { path: { id: c }, query: { database: d } },
        }),
      ),
      call(
        api.GET("/connections/{id}/schemas", {
          params: { path: { id: c }, query: { database: d } },
        }),
      ),
    ]);
    return { conn, list, schemas: schemas.map((s) => s.name) };
  }, [c, d]);
  const { data, error, reload } = useLoad(fetchAll);
  if (!c || !d) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const q = query.trim().toLowerCase();
  const match = (x: Extension) =>
    q === "" || x.name.toLowerCase().includes(q) || x.comment.toLowerCase().includes(q);
  const all = data?.list.extensions ?? [];
  const installed = all.filter((x) => x.installed !== "" && match(x));
  const available = all.filter((x) => x.installed === "" && match(x));
  const writable = data?.list.writable ?? false;
  const open = (ext: Extension, action: Action) => {
    setDone("");
    setActing({ ext, action });
  };
  return (
    <>
      <PageHeader
        title={t("ext.title")}
        description={t("ext.in", { connection: data?.conn.name ?? "…", database: d })}
      />
      <p className="mb-4 max-w-prose text-muted">{t("ext.intro")}</p>
      <Status>{done}</Status>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && !writable && <p className="mb-4 max-w-prose">{t("ext.read_only")}</p>}
      {data && (
        <>
          <div className="mb-6 max-w-sm">
            <Field
              label={t("ext.search")}
              name="q"
              type="search"
              value={query}
              onChange={setQuery}
              autoComplete="off"
            />
          </div>
          <Section title={t("ext.installed")}>
            {installed.length === 0 ? (
              <EmptyState title={q ? t("ext.none_found") : t("ext.none_installed")} />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-line">
                      <th scope="col" className={th}>
                        {t("ext.name")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.version")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.schema")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.description")}
                      </th>
                      {writable && (
                        <th scope="col" className={th}>
                          {t("ext.actions")}
                        </th>
                      )}
                    </tr>
                  </thead>
                  <tbody>
                    {installed.map((x) => (
                      <tr key={x.name} className="border-b border-line">
                        <th scope="row" className={`${td} text-left font-mono font-normal`}>
                          {x.name}
                        </th>
                        <td className={`${td} font-mono`}>
                          {x.installed}
                          {x.updates.length > 0 && (
                            <span className="ml-2">
                              <Badge tone="warning">
                                {t("ext.update_available", {
                                  version: x.updates.includes(x.default)
                                    ? x.default
                                    : (x.updates.at(-1) ?? ""),
                                })}
                              </Badge>
                            </span>
                          )}
                        </td>
                        <td className={`${td} font-mono`}>
                          {x.schema || (
                            <span className="font-sans text-muted">{t("ext.schema_hidden")}</span>
                          )}
                        </td>
                        <td className={td}>{x.comment}</td>
                        {writable && (
                          <td className={td}>
                            <div className="flex flex-wrap gap-2">
                              {x.updates.length > 0 && (
                                <Button
                                  onPress={() => open(x, "update")}
                                  aria-label={t("ext.update_label", { name: x.name })}
                                >
                                  {t("ext.update")}
                                </Button>
                              )}
                              <Button
                                variant="danger"
                                onPress={() => open(x, "remove")}
                                aria-label={t("ext.remove_label", { name: x.name })}
                              >
                                {t("ext.remove")}
                              </Button>
                            </div>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Section>
          <Section title={t("ext.available")}>
            {available.length === 0 ? (
              <EmptyState title={q ? t("ext.none_found") : t("ext.none_available")} />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-line">
                      <th scope="col" className={th}>
                        {t("ext.name")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.version")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.description")}
                      </th>
                      {writable && (
                        <th scope="col" className={th}>
                          {t("ext.actions")}
                        </th>
                      )}
                    </tr>
                  </thead>
                  <tbody>
                    {available.map((x) => (
                      <tr key={x.name} className="border-b border-line">
                        <th scope="row" className={`${td} text-left font-mono font-normal`}>
                          {x.name}
                        </th>
                        <td className={`${td} font-mono`}>{x.default}</td>
                        <td className={td}>
                          {x.comment}
                          {x.superuser && (
                            <span className="ml-2">
                              <Badge>{t("ext.superuser")}</Badge>
                            </span>
                          )}
                        </td>
                        {writable && (
                          <td className={td}>
                            <Button
                              onPress={() => open(x, "install")}
                              aria-label={t("ext.install_label", { name: x.name })}
                            >
                              {t("ext.install")}
                            </Button>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Section>
        </>
      )}
      {acting && data && (
        <ExtensionDialog
          c={c}
          d={d}
          ext={acting.ext}
          action={acting.action}
          schemas={data.schemas}
          onClose={() => setActing(null)}
          onDone={() => {
            setActing(null);
            setDone(t("ext.done"));
            void reload();
          }}
        />
      )}
    </>
  );
}
