// SPDX-License-Identifier: AGPL-3.0-only
// The settings of a database server with the server's own explanation, when
// a change takes effect, and changing a setting with an SQL preview and a
// passkey or TOTP confirmation.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import { HBARules } from "../components/HBARules";
import { useGuard } from "../components/Reauth";
import {
  Alert,
  Badge,
  Button,
  DialogFrame,
  EmptyState,
  Field,
  PageHeader,
  SelectField,
  Status,
} from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { useLoad } from "../lib/useLoad";

type Setting = Schemas["ConfigSetting"];
type Applies = Setting["applies"];

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  applies: Applies;
};

const th = "py-2 pr-3 text-left font-semibold";
const td = "py-2 pr-3 align-top";

const appliesLabels: Record<Applies, MessageId> = {
  now: "cfg.applies.now",
  new_sessions: "cfg.applies.new_sessions",
  restart: "cfg.applies.restart",
  never: "cfg.applies.never",
};
const appliesHints: Record<Applies, MessageId> = {
  now: "cfg.applies_hint.now",
  new_sessions: "cfg.applies_hint.new_sessions",
  restart: "cfg.applies_hint.restart",
  never: "cfg.applies_hint.never",
};

/** What the dialog asked for: a new value or the server's default. */
type Ask = { value: string; reset: boolean };

function ConfigDialog({
  c,
  setting,
  engine,
  persists,
  onClose,
  onDone,
}: {
  c: string;
  setting: Setting;
  engine: string;
  persists: boolean;
  onClose: () => void;
  onDone: (warning?: string) => void;
}) {
  const t = useT();
  const guard = useGuard();
  const boolOptions = engine === "mariadb" ? ["ON", "OFF"] : ["on", "off"];
  const choices = setting.type === "bool" ? boolOptions : setting.options;
  // A select needs the exact spelling of an option.
  const first = setting.sensitive
    ? ""
    : (choices.find((o) => o.toLowerCase() === setting.value.toLowerCase()) ?? setting.value);
  const [value, setValue] = useState(first);
  const [asked, setAsked] = useState<Ask | null>(null);
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const fetchPreview = useCallback(
    (): Promise<Preview | null> =>
      asked === null
        ? Promise.resolve(null)
        : call(
            api.POST("/connections/{id}/config/preview", {
              params: { path: { id: c } },
              body: { name: setting.name, value: asked.value, reset: asked.reset || undefined },
            }),
          ),
    [c, setting.name, asked],
  );
  const { data: preview, error: loadError } = useLoad(fetchPreview);
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    return e instanceof ApiError && (e.code === "database_error" || e.code === "invalid_value")
      ? `${text} ${e.message}`
      : text;
  };
  const ask = (a: Ask | null) => {
    setAsked(a);
    setConfirm("");
    setError("");
  };
  const edit = (v: string) => {
    setValue(v);
    ask(null);
  };
  const apply = async () => {
    if (!preview || asked === null) return;
    setBusy(true);
    setError("");
    try {
      await guard(() =>
        call(
          api.POST("/connections/{id}/config/apply", {
            params: { path: { id: c } },
            body: {
              name: setting.name,
              value: asked.value,
              reset: asked.reset || undefined,
              fingerprint: preview.fingerprint,
              confirm,
            },
          }),
        ),
      );
      onDone();
    } catch (e) {
      // The value is saved; only the reload failed.
      if (e instanceof ApiError && e.code === "config_not_reloaded") {
        onDone(errorText(t, e));
        return;
      }
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const range = [
    setting.min !== "" ? t("cfg.min", { min: setting.min }) : "",
    setting.max !== "" ? t("cfg.max", { max: setting.max }) : "",
  ].join(" ");
  const unit = setting.unit ? t("cfg.unit", { unit: setting.unit }) : "";
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t("cfg.title_change", { name: setting.name })}
    >
      <div className="flex flex-col gap-4">
        {setting.description && <p>{setting.description}</p>}
        <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
          <dt className="text-muted">{t("cfg.current")}</dt>
          <dd className="font-mono break-all">
            {setting.value}
            {setting.unit && ` ${setting.unit}`}
          </dd>
          <dt className="text-muted">
            {t(engine === "mariadb" ? "cfg.default_mariadb" : "cfg.default")}
          </dt>
          <dd className="font-mono break-all">{setting.default}</dd>
          {setting.source && (
            <>
              <dt className="text-muted">{t("cfg.source")}</dt>
              <dd className="font-mono break-all">{setting.source}</dd>
            </>
          )}
          <dt className="text-muted">{t("cfg.applies_label")}</dt>
          <dd>{t(appliesHints[setting.applies])}</dd>
        </dl>
        {!persists && <Alert tone="warning">{t("cfg.not_persistent")}</Alert>}
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            ask({ value, reset: false });
          }}
        >
          {choices.length > 0 ? (
            <SelectField
              id="cfg-value"
              label={t("cfg.new_value")}
              value={value}
              onChange={edit}
              options={[
                ...(choices.some((o) => o.toLowerCase() === value.toLowerCase())
                  ? []
                  : [{ value, label: value }]),
                ...choices.map((o) => ({ value: o, label: o })),
              ]}
            />
          ) : (
            <Field
              label={t("cfg.new_value")}
              name="value"
              value={value}
              onChange={edit}
              autoComplete="off"
              maxLength={4096}
              description={
                [
                  setting.list ? t("cfg.list_hint") : "",
                  setting.sensitive ? t("cfg.sensitive_hint") : "",
                  unit,
                  range,
                ]
                  .filter(Boolean)
                  .join(" ") || undefined
              }
            />
          )}
          <div className="flex flex-wrap gap-2">
            <Button type="submit">{t("design.show_sql")}</Button>
            {setting.changed && (
              <Button onPress={() => ask({ value: "", reset: true })}>{t("cfg.reset")}</Button>
            )}
          </div>
        </form>
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {preview.applies === "restart" && (
              <Alert tone="warning">{t("cfg.applies_hint.restart")}</Alert>
            )}
            {preview.confirm_required && (
              <Field
                label={t("design.confirm_label", { name: setting.name })}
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
            {t("cfg.save")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

export function ConfigPage() {
  const t = useT();
  const { search } = useLocation();
  const c = useMemo(() => new URLSearchParams(search).get("c") ?? "", [search]);
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("");
  const [changedOnly, setChangedOnly] = useState(false);
  const [editing, setEditing] = useState<Setting | null>(null);
  const [done, setDone] = useState("");
  const [warning, setWarning] = useState("");
  const timer = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const fetchAll = useCallback(async () => {
    if (!c) return null;
    const [conn, config] = await Promise.all([
      call(api.GET("/connections/{id}", { params: { path: { id: c } } })),
      call(api.GET("/connections/{id}/config", { params: { path: { id: c } } })),
    ]);
    return { conn, config };
  }, [c]);
  const { data, error, reload } = useLoad(fetchAll);
  if (!c) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const settings = data?.config.settings ?? [];
  const categories = [...new Set(settings.map((s) => s.category).filter(Boolean))].toSorted();
  const q = query.trim().toLowerCase();
  const shown = settings.filter(
    (s) =>
      (q === "" || s.name.toLowerCase().includes(q) || s.description.toLowerCase().includes(q)) &&
      (category === "" || s.category === category) &&
      (!changedOnly || s.changed),
  );
  const pending = settings.filter((s) => s.pending_restart);
  const writable = data?.config.writable ?? false;
  return (
    <>
      <PageHeader
        title={t("cfg.title")}
        description={t("cfg.in", { connection: data?.conn.name ?? "…" })}
      />
      <p className="mb-4 max-w-prose text-muted">
        {data?.config.persists === false ? t("cfg.intro_mariadb") : t("cfg.intro")}
      </p>
      <Status>{done}</Status>
      {warning && (
        <div className="mb-4">
          <Alert tone="warning">{warning}</Alert>
        </div>
      )}
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && !writable && <p className="mb-4 max-w-prose">{t("cfg.read_only")}</p>}
      {pending.length > 0 && (
        <div className="mb-4">
          <Alert tone="warning">
            {t("cfg.pending", { list: pending.map((s) => s.name).join(", ") })}
          </Alert>
        </div>
      )}
      {data && (
        <>
          <div className="mb-4 flex flex-wrap items-end gap-4">
            <div className="w-72 max-w-full">
              <Field
                label={t("cfg.search")}
                name="q"
                type="search"
                value={query}
                onChange={setQuery}
                autoComplete="off"
              />
            </div>
            {categories.length > 0 && (
              <div className="w-80 max-w-full">
                <SelectField
                  id="cfg-category"
                  label={t("cfg.category")}
                  value={category}
                  onChange={setCategory}
                  options={[
                    { value: "", label: t("cfg.all_categories") },
                    ...categories.map((x) => ({ value: x, label: x })),
                  ]}
                />
              </div>
            )}
            <label className="flex items-center gap-2 pb-2">
              <input
                type="checkbox"
                checked={changedOnly}
                onChange={(e) => setChangedOnly(e.target.checked)}
              />
              {t("cfg.changed_only")}
            </label>
          </div>
          <p className="mb-2 text-sm text-muted" aria-live="polite">
            {t("cfg.count", { shown: shown.length, total: settings.length })}
          </p>
          {shown.length === 0 ? (
            <EmptyState title={t("cfg.none")} />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <caption className="sr-only">{t("cfg.title")}</caption>
                <thead>
                  <tr className="border-b border-line">
                    <th scope="col" className={th}>
                      {t("cfg.name")}
                    </th>
                    <th scope="col" className={th}>
                      {t("cfg.value")}
                    </th>
                    <th scope="col" className={th}>
                      {t("cfg.applies_label")}
                    </th>
                    <th scope="col" className={th}>
                      {t("cfg.description")}
                    </th>
                    {writable && (
                      <th scope="col" className={th}>
                        {t("ext.actions")}
                      </th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {shown.map((s) => (
                    <tr key={s.name} className="border-b border-line">
                      <th scope="row" className={`${td} text-left font-mono font-normal break-all`}>
                        {s.name}
                        {s.changed && (
                          <span className="ml-2">
                            <Badge>{t("cfg.changed")}</Badge>
                          </span>
                        )}
                        {s.pending_restart && (
                          <span className="ml-2">
                            <Badge tone="warning">{t("cfg.pending_badge")}</Badge>
                          </span>
                        )}
                      </th>
                      <td className={`${td} font-mono break-all`}>
                        {s.value}
                        {s.unit && <span className="text-muted"> {s.unit}</span>}
                      </td>
                      <td className={`${td} whitespace-nowrap`}>{t(appliesLabels[s.applies])}</td>
                      <td className={td}>{s.description}</td>
                      {writable && (
                        <td className={td}>
                          {s.applies !== "never" && (
                            <Button
                              onPress={() => {
                                setDone("");
                                setWarning("");
                                setEditing(s);
                              }}
                              aria-label={t("cfg.change_label", { name: s.name })}
                            >
                              {t("cfg.change")}
                            </Button>
                          )}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
      {data?.conn.engine === "postgres" && (
        <div className="mt-8">
          <HBARules c={c} />
        </div>
      )}
      {editing && data && (
        <ConfigDialog
          c={c}
          setting={editing}
          engine={data.conn.engine}
          persists={data.config.persists}
          onClose={() => setEditing(null)}
          onDone={(note) => {
            setEditing(null);
            setWarning(note ?? "");
            setDone(note ? "" : t("cfg.done"));
            // pg_reload_conf() only signals the server; give it a moment.
            window.clearTimeout(timer.current);
            timer.current = window.setTimeout(() => void reload(), 300);
          }}
        />
      )}
    </>
  );
}
