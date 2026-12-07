// SPDX-License-Identifier: AGPL-3.0-only
// Server overview: sessions and locks of the whole server (for roles on the
// whole connection) and the sizes of databases and tables.
import { useCallback, useEffect, useRef, useState } from "react";
import { useIntl } from "react-intl";
import { useBytes } from "../lib/bytes";
import { useLocation, useNavigate } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { useGuard } from "../components/Reauth";
import {
  Alert,
  Badge,
  Button,
  Code,
  DialogFrame,
  PageHeader,
  Section,
  Status,
  SelectField,
} from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { useLoad } from "../lib/useLoad";
import { canManageAccounts, useSession } from "../session";

type DBSession = Schemas["DBSession"];
type Lock = Schemas["Lock"];
type Engine = "postgres" | "mariadb";

const param = (search: string, key: string) => new URLSearchParams(search).get(key);

const th = "py-2 pr-3 text-left font-semibold";
const td = "py-2 pr-3 align-top";

function useDuration() {
  const intl = useIntl();
  return (seconds: number) => {
    if (seconds < 0) return "";
    if (seconds < 120)
      return intl.formatNumber(seconds, {
        style: "unit",
        unit: "second",
        maximumFractionDigits: 1,
      });
    if (seconds < 7200)
      return intl.formatNumber(seconds / 60, {
        style: "unit",
        unit: "minute",
        maximumFractionDigits: 0,
      });
    return intl.formatNumber(seconds / 3600, {
      style: "unit",
      unit: "hour",
      maximumFractionDigits: 1,
    });
  };
}

type Stop = { session: DBSession; terminate: boolean };

function StopDialog({
  connection,
  engine,
  stop,
  onClose,
  onDone,
}: {
  connection: string;
  engine: Engine;
  stop: Stop;
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const { session, terminate } = stop;
  const values = { id: session.id, user: session.user || "?" };
  const run = async () => {
    setBusy(true);
    setError("");
    try {
      await guard(() =>
        call(
          api.POST("/connections/{id}/server/sessions/stop", {
            params: { path: { id: connection } },
            body: { session_id: session.id, terminate },
          }),
        ),
      );
      onDone();
    } catch (e) {
      const text = errorText(t, e);
      setError(
        e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text,
      );
    } finally {
      setBusy(false);
    }
  };
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t(terminate ? "srv.end_session_title" : "srv.stop_query_title", values)}
    >
      <div className="flex flex-col gap-4">
        <p>{t(terminate ? "srv.end_session_text" : `srv.stop_query_text_${engine}`, values)}</p>
        {session.query && (
          <pre className="max-h-40 overflow-auto rounded-md border border-line bg-surface p-3 font-mono text-sm whitespace-pre-wrap">
            {session.query}
          </pre>
        )}
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap gap-2">
          <Button variant="danger" onPress={() => void run()} isDisabled={busy}>
            {t(terminate ? "srv.end_session" : "srv.stop_query")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

function Sessions({ connection, engine }: { connection: string; engine: Engine }) {
  const t = useT();
  const intl = useIntl();
  const duration = useDuration();
  const [showIdle, setShowIdle] = useState(false);
  const [auto, setAuto] = useState(false);
  const [stop, setStop] = useState<Stop | null>(null);
  const [done, setDone] = useState(false);
  const fetchSessions = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/server/sessions", { params: { path: { id: connection } } }),
      ).then((d) => ({ ...d, at: new Date() })),
    [connection],
  );
  const { data, error, reload } = useLoad(fetchSessions);
  // Auto refresh starts the next request five seconds after the previous
  // one settled, successful or not, so requests never pile up. While the
  // page is hidden it only waits.
  useEffect(() => {
    if (!auto) return;
    let timer: ReturnType<typeof setTimeout>;
    let active = true;
    const tick = async () => {
      if (!document.hidden) await reload();
      if (active) timer = setTimeout(() => void tick(), 5000);
    };
    timer = setTimeout(() => void tick(), 5000);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [auto, reload]);
  // After a stop, the row may be gone; once the dialog has closed and given
  // the focus back, the focus moves to the result.
  useEffect(() => {
    if (!done || stop !== null) return;
    const frame = requestAnimationFrame(() =>
      requestAnimationFrame(() => statusRef.current?.focus()),
    );
    return () => cancelAnimationFrame(frame);
  }, [done, stop]);
  const statusRef = useRef<HTMLDivElement>(null);
  const openStop = (s: Stop) => {
    setDone(false);
    setStop(s);
  };

  const sessions = (data?.sessions ?? []).filter(
    (s) =>
      showIdle ||
      (!s.background && s.state !== "" && s.state !== "idle" && s.state !== "Sleep") ||
      s.blocked_by.length > 0,
  );
  const blocking = (data?.sessions ?? []).flatMap((s) =>
    s.blocked_by.map((b) => ({ waiting: s.id, blocking: b })),
  );
  const locks: Lock[] = data?.locks ?? [];

  return (
    <>
      <Section title={t("srv.sessions")} description={t("srv.sessions_intro")}>
        <div className="mb-4 flex flex-wrap items-center gap-4">
          <Button onPress={() => void reload()}>{t("srv.refresh")}</Button>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
            {t("srv.auto_refresh")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={showIdle}
              onChange={(e) => setShowIdle(e.target.checked)}
            />
            {t("srv.show_idle")}
          </label>
          {data && (
            <span className="text-sm text-muted">
              {t("srv.updated", { time: intl.formatTime(data.at, { timeStyle: "medium" }) })}
            </span>
          )}
        </div>
        <div ref={statusRef} tabIndex={-1} className="outline-none">
          <Status>{done ? t("srv.stopped") : null}</Status>
        </div>
        {data?.limited && <p className="mb-4 text-muted">{t("srv.limited")}</p>}
        {error !== null && (
          <Alert>
            {errorText(t, error)}
            {error instanceof ApiError && error.code === "database_error" && ` ${error.message}`}
          </Alert>
        )}
        {data && sessions.length === 0 && <p className="text-muted">{t("srv.no_sessions")}</p>}
        {sessions.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-line">
                  <th scope="col" className={th}>
                    {t("srv.id")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.user")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.database")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.client")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.state")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.running_for")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.transaction_for")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.waits_for")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.blocked_by")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.statement")}
                  </th>
                  <th scope="col" className={th}>
                    {t("common.actions")}
                  </th>
                </tr>
              </thead>
              <tbody>
                {sessions.map((s) => (
                  <tr key={s.id} className="border-b border-line">
                    <th scope="row" className={`${td} font-mono font-normal`}>
                      {s.id}
                      {s.own && <span className="block text-xs text-muted">{t("srv.own")}</span>}
                      {s.background && (
                        <span className="block text-xs text-muted">{t("srv.background")}</span>
                      )}
                    </th>
                    <td className={td}>{s.user}</td>
                    <td className={td}>{s.database}</td>
                    <td className={`${td} break-all`}>{s.client}</td>
                    <td className={td}>{s.state}</td>
                    <td className={`${td} whitespace-nowrap`}>{duration(s.query_seconds)}</td>
                    <td className={`${td} whitespace-nowrap`}>{duration(s.transaction_seconds)}</td>
                    <td className={td}>{s.wait}</td>
                    <td className={td}>
                      {s.blocked_by.length > 0 && (
                        <>
                          <Badge tone="warning">{t("srv.blocked")}</Badge>{" "}
                          <span className="font-mono">{s.blocked_by.join(", ")}</span>
                        </>
                      )}
                    </td>
                    <td className={td}>
                      {s.query && (
                        <code
                          className="line-clamp-3 max-w-md font-mono text-xs break-all"
                          title={s.query}
                        >
                          {s.query}
                        </code>
                      )}
                    </td>
                    <td className={td}>
                      {!s.own && !s.background && (
                        <div className="flex flex-col gap-1">
                          {s.query_seconds >= 0 && (
                            <Button onPress={() => openStop({ session: s, terminate: false })}>
                              {t("srv.stop_query")}
                              <span className="sr-only"> {s.id}</span>
                            </Button>
                          )}
                          <Button
                            variant="danger"
                            onPress={() => openStop({ session: s, terminate: true })}
                          >
                            {t("srv.end_session")}
                            <span className="sr-only"> {s.id}</span>
                          </Button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Section>
      <Section title={t("srv.blocking")}>
        {blocking.length === 0 ? (
          <p className="text-muted">{t("srv.blocking_none")}</p>
        ) : (
          <ul className="list-disc pl-5">
            {blocking.map((b) => (
              <li key={`${b.waiting}-${b.blocking}`}>{t("srv.blocking_entry", b)}</li>
            ))}
          </ul>
        )}
      </Section>
      <Section title={t("srv.locks")} description={t(`srv.locks_intro_${engine}`)}>
        {locks.length === 0 ? (
          <p className="text-muted">{t("srv.no_locks")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-line">
                  <th scope="col" className={th}>
                    {t("srv.id")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.lock_type")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.lock_object")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.lock_mode")}
                  </th>
                  <th scope="col" className={th}>
                    {t("srv.lock_status")}
                  </th>
                </tr>
              </thead>
              <tbody>
                {locks.map((l, i) => (
                  <tr key={i} className="border-b border-line">
                    <td className={`${td} font-mono`}>{l.session_id}</td>
                    <td className={td}>{l.type}</td>
                    <td className={td}>{l.object && <Code>{l.object}</Code>}</td>
                    <td className={td}>{l.mode}</td>
                    <td className={td}>
                      {l.granted ? (
                        t("srv.granted")
                      ) : (
                        <Badge tone="warning">{t("srv.waiting")}</Badge>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Section>
      {stop && (
        <StopDialog
          connection={connection}
          engine={engine}
          stop={stop}
          onClose={() => setStop(null)}
          onDone={() => {
            setStop(null);
            setDone(true);
            void reload();
          }}
        />
      )}
    </>
  );
}

function Sizes({
  connection,
  engine,
  database,
  onDatabase,
}: {
  connection: string;
  engine: Engine;
  database: string;
  onDatabase: (d: string) => void;
}) {
  const t = useT();
  const bytes = useBytes();
  const intl = useIntl();
  const fetchDatabases = useCallback(
    () => call(api.GET("/connections/{id}/server/sizes", { params: { path: { id: connection } } })),
    [connection],
  );
  const { data, error } = useLoad(fetchDatabases);
  const fetchTables = useCallback(
    () =>
      database
        ? call(
            api.GET("/connections/{id}/server/sizes", {
              params: { path: { id: connection }, query: { database } },
            }),
          )
        : Promise.resolve(null),
    [connection, database],
  );
  const { data: tableData, error: tableError } = useLoad(fetchTables);
  return (
    <Section title={t("srv.sizes")} description={t(`srv.sizes_intro_${engine}`)}>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className={th}>
                  {t("srv.database")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.size")}
                </th>
                <th scope="col" className={th}>
                  {t("common.actions")}
                </th>
              </tr>
            </thead>
            <tbody>
              {(data.databases ?? []).map((d) => (
                <tr key={d.name} className="border-b border-line">
                  <th scope="row" className={`${td} font-normal`}>
                    {d.name}
                  </th>
                  <td className={`${td} whitespace-nowrap`}>
                    {d.bytes < 0 ? t("srv.size_unknown") : bytes(d.bytes)}
                  </td>
                  <td className={td}>
                    <Button
                      variant={d.name === database ? "primary" : "quiet"}
                      aria-current={d.name === database ? "true" : undefined}
                      onPress={() => onDatabase(d.name)}
                    >
                      {t("srv.show_tables")}
                      <span className="sr-only"> {d.name}</span>
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {tableError !== null && (
        <div className="mt-6">
          <Alert>{errorText(t, tableError)}</Alert>
        </div>
      )}
      {tableData?.tables && (
        <div className="mt-6">
          <h3 className="mb-2 font-semibold">
            {t("srv.tables_of", { database: tableData.database ?? database })}
          </h3>
          {tableData.tables.length === 0 ? (
            <p className="text-muted">{t("srv.no_tables")}</p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-line">
                    {engine === "postgres" && (
                      <th scope="col" className={th}>
                        {t("srv.schema")}
                      </th>
                    )}
                    <th scope="col" className={th}>
                      {t("srv.table")}
                    </th>
                    <th scope="col" className={th}>
                      {t("srv.kind")}
                    </th>
                    <th scope="col" className={th}>
                      {t("srv.total")}
                    </th>
                    <th scope="col" className={th}>
                      {t("srv.data")}
                    </th>
                    <th scope="col" className={th}>
                      {t("srv.indexes")}
                    </th>
                    {engine === "mariadb" && (
                      <th scope="col" className={th}>
                        {t("srv.free")}
                      </th>
                    )}
                    <th scope="col" className={th}>
                      {t("srv.rows")}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {tableData.tables.map((x) => (
                    <tr key={`${x.schema}.${x.name}`} className="border-b border-line">
                      {engine === "postgres" && <td className={td}>{x.schema}</td>}
                      <th scope="row" className={`${td} font-normal`}>
                        {x.name}
                      </th>
                      <td className={td}>{t(`srv.kind.${x.kind}` as MessageId)}</td>
                      <td className={`${td} whitespace-nowrap`}>{bytes(x.total_bytes)}</td>
                      <td className={`${td} whitespace-nowrap`}>{bytes(x.table_bytes)}</td>
                      <td className={`${td} whitespace-nowrap`}>{bytes(x.index_bytes)}</td>
                      {engine === "mariadb" && (
                        <td className={`${td} whitespace-nowrap`}>
                          {x.free_bytes < 0 ? "" : bytes(x.free_bytes)}
                        </td>
                      )}
                      <td className={`${td} whitespace-nowrap`}>
                        {x.rows < 0 ? "" : intl.formatNumber(x.rows)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </Section>
  );
}

type StatementOrder = "total" | "mean" | "calls";

/** The statements that cost the server most (pg_stat_statements, performance_schema). */
function Statements({ connection, engine }: { connection: string; engine: Engine }) {
  const t = useT();
  const intl = useIntl();
  const [order, setOrder] = useState<StatementOrder>("total");
  const fetchStatements = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/server/statements", {
          params: { path: { id: connection }, query: { order } },
        }),
      ),
    [connection, order],
  );
  const { data, error, reload } = useLoad(fetchStatements);
  const ms = (v: number) => intl.formatNumber(v, { maximumFractionDigits: 2 });
  const reasons: Record<string, MessageId> = {
    extension_missing: "srv.stats_extension_missing",
    not_loaded: "srv.stats_not_loaded",
    performance_schema: "srv.stats_schema_off",
    no_access: "srv.stats_no_access",
  };
  return (
    <Section title={t("srv.statements")} description={t(`srv.statements_intro_${engine}`)}>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="w-64">
          <SelectField
            id="srv-order"
            label={t("srv.order")}
            value={order}
            onChange={(v) => setOrder(v as StatementOrder)}
            options={[
              { value: "total", label: t("srv.order_total") },
              { value: "mean", label: t("srv.order_mean") },
              { value: "calls", label: t("srv.order_calls") },
            ]}
          />
        </div>
        <Button onPress={() => void reload()} aria-label={t("srv.refresh_statements")}>
          {t("srv.refresh")}
        </Button>
      </div>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && engine === "postgres" && (
        <p className="mb-2 text-sm text-muted">
          {t("srv.statements_database", { database: data.database })}
        </p>
      )}
      {data && !data.available && (
        <p className="max-w-prose">{t(reasons[data.reason] ?? "srv.stats_extension_missing")}</p>
      )}
      {data?.available && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <caption className="sr-only">{t("srv.statements")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className={th}>
                  {t("srv.statement")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.database")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.calls")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.total_ms")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.mean_ms")}
                </th>
                <th scope="col" className={th}>
                  {t("srv.rows")}
                </th>
              </tr>
            </thead>
            <tbody>
              {data.statements.map((s, i) => (
                <tr key={i} className="border-b border-line">
                  <td className={`${td} max-w-xl`}>
                    <Code>{s.query}</Code>
                  </td>
                  <td className={td}>{s.database}</td>
                  <td className={td}>{intl.formatNumber(s.calls)}</td>
                  <td className={td}>{ms(s.total_ms)}</td>
                  <td className={td}>{ms(s.mean_ms)}</td>
                  <td className={td}>{intl.formatNumber(s.rows)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Section>
  );
}

export function ServerPage() {
  const t = useT();
  const { search } = useLocation();
  const navigate = useNavigate();
  const { session } = useSession();
  const connId = param(search, "c") ?? "";
  const database = param(search, "d") ?? "";
  const fetchConn = useCallback(
    () => call(api.GET("/connections/{id}", { params: { path: { id: connId } } })),
    [connId],
  );
  const { data: conn, error } = useLoad(fetchConn);
  if (!connId) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const engine: Engine = conn?.engine === "mariadb" ? "mariadb" : "postgres";
  const setDatabase = (d: string) => {
    const p = new URLSearchParams(search);
    p.set("d", d);
    void navigate(`/server?${p.toString()}`, { replace: true });
  };
  return (
    <>
      <PageHeader
        title={t("srv.title")}
        description={t("srv.intro", { connection: conn?.name ?? "…" })}
      />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {conn &&
        (canManageAccounts(session, connId) ? (
          <>
            <Sessions key={`sessions:${connId}`} connection={connId} engine={engine} />
            <Statements key={`statements:${connId}`} connection={connId} engine={engine} />
          </>
        ) : (
          <p className="mb-6 text-muted">{t("srv.sessions_hidden")}</p>
        ))}
      {conn && (
        <Sizes
          key={`sizes:${connId}`}
          connection={connId}
          engine={engine}
          database={database}
          onDatabase={setDatabase}
        />
      )}
    </>
  );
}
