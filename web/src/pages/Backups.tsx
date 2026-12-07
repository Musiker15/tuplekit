// SPDX-License-Identifier: AGPL-3.0-only
// Logical backups of a database: start one, follow its progress, download,
// restore, test a restore, delete, and set a schedule.
import { useCallback, useEffect, useMemo, useState } from "react";
import { useIntl } from "react-intl";
import { useLocation } from "react-router";
import { ApiError, api, apiBase, call, type Schemas } from "../api/client";
import { useGuard } from "../components/Reauth";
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
import { useBytes } from "../lib/bytes";
import { errorText } from "../lib/errors";
import { useLoad } from "../lib/useLoad";

type Backup = Schemas["Backup"];
type Run = Schemas["BackupRun"];
type Schedule = Schemas["BackupSchedule"];

const th = "py-2 pr-3 text-left font-semibold";
const td = "py-2 pr-3 align-top";

const statusLabels: Record<Backup["status"], MessageId> = {
  running: "bak.status.running",
  done: "bak.status.done",
  failed: "bak.status.failed",
  cancelled: "bak.status.cancelled",
};
const statusTones: Record<Backup["status"], "neutral" | "success" | "danger" | "warning"> = {
  running: "neutral",
  done: "success",
  failed: "danger",
  cancelled: "warning",
};

function describe(t: ReturnType<typeof useT>, e: unknown) {
  const text = errorText(t, e);
  return e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text;
}

/** One line about a restore or restore test, with a stop button while it runs. */
function RunLine({ run, onStop }: { run: Run; onStop: (run: Run) => void }) {
  const t = useT();
  const intl = useIntl();
  const bytes = useBytes();
  const when = intl.formatDate(run.started_at, { dateStyle: "short", timeStyle: "short" });
  let text: string;
  if (run.kind === "test") {
    text =
      run.status === "done"
        ? t("bak.test_passed", { when, tables: run.detail })
        : run.status === "running"
          ? t("bak.test_running", { size: bytes(run.progress_bytes) })
          : t("bak.test_failed", { when });
  } else {
    text =
      run.status === "done"
        ? t("bak.restored", { when, database: run.target_database })
        : run.status === "running"
          ? t("bak.restoring", { database: run.target_database, size: bytes(run.progress_bytes) })
          : t("bak.restore_failed", { when, database: run.target_database });
  }
  return (
    <li>
      {text}
      {run.status === "running" && (
        <Button className="ml-2" onPress={() => onStop(run)}>
          {t("bak.stop")}
        </Button>
      )}
      {run.status !== "done" && run.status !== "running" && run.detail && (
        <span className="block text-muted break-words">{run.detail}</span>
      )}
      {run.log && (
        <details className="mt-1">
          <summary>{t("bak.show_log")}</summary>
          <pre className="mt-1 overflow-x-auto font-mono text-xs whitespace-pre-wrap">
            {run.log}
          </pre>
        </details>
      )}
    </li>
  );
}

function RestoreDialog({
  c,
  backup,
  databases,
  onClose,
  onDone,
}: {
  c: string;
  backup: Backup;
  databases: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [database, setDatabase] = useState(backup.database);
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    setError("");
    try {
      await guard(() =>
        call(
          api.POST("/connections/{id}/backups/{backup}/restore", {
            params: { path: { id: c, backup: backup.id } },
            body: { database, confirm },
          }),
        ),
      );
      onDone();
    } catch (e) {
      setError(describe(t, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t("bak.restore_title", { database: backup.database })}
    >
      <div className="flex flex-col gap-4">
        <p>
          {t(backup.engine === "postgres" ? "bak.restore_intro_pg" : "bak.restore_intro_mariadb")}
        </p>
        <SelectField
          id="bak-target"
          label={t("bak.restore_into")}
          value={database}
          onChange={(v) => {
            setDatabase(v);
            setConfirm("");
          }}
          options={databases.map((d) => ({ value: d, label: d }))}
        />
        <Alert tone="warning">{t("bak.restore_warning", { database })}</Alert>
        <Field
          label={t("bak.restore_confirm", { database })}
          name="confirm"
          value={confirm}
          onChange={setConfirm}
          autoComplete="off"
        />
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap gap-2">
          <Button
            variant="danger"
            onPress={() => void run()}
            isDisabled={busy || confirm !== database}
          >
            {t("bak.restore")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

const pad = (n: number) => String(n).padStart(2, "0");

function ScheduleForm({
  c,
  d,
  schedule,
  onSaved,
}: {
  c: string;
  d: string;
  schedule: Schedule | null;
  onSaved: (text: string) => void;
}) {
  const t = useT();
  const [mode, setMode] = useState(
    !schedule
      ? "daily"
      : schedule.every_hours > 0
        ? "hours"
        : schedule.weekday >= 0
          ? "weekly"
          : "daily",
  );
  const [time, setTime] = useState(
    schedule
      ? `${pad(Math.floor(schedule.at_minute / 60))}:${pad(schedule.at_minute % 60)}`
      : "02:00",
  );
  const [weekday, setWeekday] = useState(
    String(schedule && schedule.weekday >= 0 ? schedule.weekday : 0),
  );
  const [hours, setHours] = useState(String(schedule?.every_hours || 6));
  const [keep, setKeep] = useState(String(schedule?.keep ?? 7));
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true);
  const [error, setError] = useState("");
  const intl = useIntl();
  const days = [0, 1, 2, 3, 4, 5, 6].map((n) => ({
    value: String(n),
    // 2023-01-01 was a Sunday.
    label: intl.formatDate(new Date(Date.UTC(2023, 0, 1 + n)), {
      weekday: "long",
      timeZone: "UTC",
    }),
  }));
  const save = async () => {
    setError("");
    if (mode === "hours" && !(Number(hours) >= 1)) {
      setError(t("bak.hours_invalid"));
      return;
    }
    const [h, m] = time.split(":").map(Number);
    try {
      await call(
        api.PUT("/connections/{id}/backup-schedule", {
          params: { path: { id: c } },
          body: {
            database: d,
            every_hours: mode === "hours" ? Number(hours) : 0,
            at_minute: mode === "hours" ? 0 : (h ?? 0) * 60 + (m ?? 0),
            weekday: mode === "weekly" ? Number(weekday) : -1,
            keep: Number(keep),
            enabled,
          },
        }),
      );
      onSaved(t("bak.schedule_saved"));
    } catch (e) {
      setError(describe(t, e));
    }
  };
  const remove = async () => {
    setError("");
    try {
      await call(
        api.DELETE("/connections/{id}/backup-schedule", {
          params: { path: { id: c }, query: { database: d } },
        }),
      );
      onSaved(t("bak.schedule_removed"));
    } catch (e) {
      setError(describe(t, e));
    }
  };
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <div className="flex flex-wrap items-end gap-4">
        <div className="w-56">
          <SelectField
            id="bak-mode"
            label={t("bak.schedule_mode")}
            value={mode}
            onChange={setMode}
            options={[
              { value: "daily", label: t("bak.mode_daily") },
              { value: "weekly", label: t("bak.mode_weekly") },
              { value: "hours", label: t("bak.mode_hours") },
            ]}
          />
        </div>
        {mode === "weekly" && (
          <div className="w-48">
            <SelectField
              id="bak-weekday"
              label={t("bak.weekday")}
              value={weekday}
              onChange={setWeekday}
              options={days}
            />
          </div>
        )}
        {mode === "hours" ? (
          <div className="w-40">
            <Field
              label={t("bak.every_hours")}
              name="hours"
              type="number"
              value={hours}
              onChange={setHours}
            />
          </div>
        ) : (
          <div className="w-40">
            <Field
              label={t("bak.time")}
              name="time"
              type="time"
              value={time}
              onChange={setTime}
              description={t("bak.time_utc")}
            />
          </div>
        )}
        <div className="w-40">
          <Field label={t("bak.keep")} name="keep" type="number" value={keep} onChange={setKeep} />
        </div>
      </div>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        {t("bak.enabled")}
      </label>
      {schedule && !schedule.last_run_at.startsWith("0001") && (
        <p className="text-sm text-muted">
          {t("bak.last_run", {
            when: intl.formatDate(schedule.last_run_at, { dateStyle: "short", timeStyle: "short" }),
          })}
        </p>
      )}
      {error && <Alert>{error}</Alert>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary">
          {t("bak.schedule_save")}
        </Button>
        {schedule && <Button onPress={() => void remove()}>{t("bak.schedule_remove")}</Button>}
      </div>
    </form>
  );
}

export function BackupsPage() {
  const t = useT();
  const intl = useIntl();
  const bytes = useBytes();
  const guard = useGuard();
  const { search } = useLocation();
  const params = useMemo(() => new URLSearchParams(search), [search]);
  const c = params.get("c") ?? "";
  const d = params.get("d") ?? "";
  const [done, setDone] = useState("");
  const [error, setError] = useState("");
  const [restoring, setRestoring] = useState<Backup | null>(null);
  const [deleting, setDeleting] = useState<Backup | null>(null);
  const fetchAll = useCallback(async () => {
    if (!c || !d) return null;
    const [conn, list, dbs] = await Promise.all([
      call(api.GET("/connections/{id}", { params: { path: { id: c } } })),
      call(
        api.GET("/connections/{id}/backups", {
          params: { path: { id: c }, query: { database: d } },
        }),
      ),
      call(api.GET("/connections/{id}/databases", { params: { path: { id: c } } })),
    ]);
    return { conn, list, databases: dbs.databases.filter((x) => !x.system).map((x) => x.name) };
  }, [c, d]);
  const { data, error: loadError, reload } = useLoad(fetchAll);
  const busy =
    data?.list.backups.some(
      (b) => b.status === "running" || b.runs.some((r) => r.status === "running"),
    ) ?? false;
  // While something runs, the list refreshes every two seconds.
  useEffect(() => {
    if (!busy) return;
    const id = window.setInterval(() => void reload(), 2000);
    return () => window.clearInterval(id);
  }, [busy, reload]);
  if (!c || !d) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const act = async (fn: () => Promise<unknown>, message: string) => {
    setDone("");
    setError("");
    try {
      await fn();
      setDone(message);
      void reload();
    } catch (e) {
      setError(describe(t, e));
    }
  };
  const start = () =>
    act(
      () =>
        call(
          api.POST("/connections/{id}/backups", {
            params: { path: { id: c } },
            body: { database: d },
          }),
        ),
      t("bak.started"),
    );
  const download = (b: Backup) =>
    act(async () => {
      const url = `${apiBase}/connections/${encodeURIComponent(c)}/backups/${encodeURIComponent(b.id)}/download`;
      // A download needs a fresh confirmation; ask the server first, then
      // let the browser save the file.
      await guard(async () => {
        const res = await fetch(`${url}?check=1`, { credentials: "same-origin" });
        if (!res.ok) {
          const body = (await res.json().catch(() => ({}))) as {
            error?: { code: string; message: string };
          };
          throw new ApiError(
            res.status,
            body.error?.code ?? "unknown",
            body.error?.message ?? res.statusText,
          );
        }
      });
      const a = document.createElement("a");
      a.href = url;
      a.download = "";
      document.body.append(a);
      a.click();
      a.remove();
    }, t("bak.download_started"));
  const writable = data?.list.writable ?? false;
  const backups = data?.list.backups ?? [];
  return (
    <>
      <PageHeader
        title={t("bak.title")}
        description={t("bak.in", { connection: data?.conn.name ?? "…", database: d })}
        actions={
          writable && (
            <Button variant="primary" onPress={() => void start()}>
              {t("bak.start")}
            </Button>
          )
        }
      />
      <p className="mb-4 max-w-prose text-muted">{t("bak.intro")}</p>
      <Status>{done}</Status>
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      {error && (
        <div className="mb-4">
          <Alert>{error}</Alert>
        </div>
      )}
      {data && (
        <>
          <Section title={t("bak.list")}>
            {backups.length === 0 ? (
              <EmptyState title={t("bak.none")} />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <caption className="sr-only">{t("bak.list")}</caption>
                  <thead>
                    <tr className="border-b border-line">
                      <th scope="col" className={th}>
                        {t("bak.started_at")}
                      </th>
                      <th scope="col" className={th}>
                        {t("bak.status")}
                      </th>
                      <th scope="col" className={th}>
                        {t("bak.size")}
                      </th>
                      <th scope="col" className={th}>
                        {t("bak.by")}
                      </th>
                      <th scope="col" className={th}>
                        {t("ext.actions")}
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {backups.map((b) => {
                      const when = intl.formatDate(b.started_at, {
                        dateStyle: "short",
                        timeStyle: "medium",
                      });
                      return (
                        <tr key={b.id} className="border-b border-line">
                          <th
                            scope="row"
                            className={`${td} text-left font-normal whitespace-nowrap`}
                          >
                            {when}
                          </th>
                          <td className={td}>
                            <Badge tone={statusTones[b.status]}>{t(statusLabels[b.status])}</Badge>
                            {b.error && (
                              <span className="block text-muted break-words">{b.error}</span>
                            )}
                            {b.log && (
                              <details className="mt-1">
                                <summary>{t("bak.show_log")}</summary>
                                <pre className="mt-1 overflow-x-auto font-mono text-xs whitespace-pre-wrap">
                                  {b.log}
                                </pre>
                              </details>
                            )}
                            {b.runs.length > 0 && (
                              <ul className="mt-1 text-muted">
                                {b.runs.slice(0, 3).map((r) => (
                                  <RunLine
                                    key={r.id}
                                    run={r}
                                    onStop={(run) =>
                                      void act(
                                        () =>
                                          call(
                                            api.POST("/connections/{id}/backups/{backup}/cancel", {
                                              params: { path: { id: c, backup: b.id } },
                                              body: { run: run.id },
                                            }),
                                          ),
                                        t("bak.stopping"),
                                      )
                                    }
                                  />
                                ))}
                              </ul>
                            )}
                          </td>
                          <td className={`${td} whitespace-nowrap`}>
                            {b.status === "running" ? bytes(b.progress_bytes) : bytes(b.size_bytes)}
                          </td>
                          <td className={td}>
                            {b.schedule_id ? t("bak.by_schedule") : b.created_by}
                          </td>
                          <td className={td}>
                            <div className="flex flex-wrap gap-2">
                              {b.status === "running" && writable && (
                                <Button
                                  onPress={() =>
                                    void act(
                                      () =>
                                        call(
                                          api.POST("/connections/{id}/backups/{backup}/cancel", {
                                            params: { path: { id: c, backup: b.id } },
                                            body: {},
                                          }),
                                        ),
                                      t("bak.stopping"),
                                    )
                                  }
                                  aria-label={t("bak.stop_label", { when })}
                                >
                                  {t("bak.stop")}
                                </Button>
                              )}
                              {b.status === "done" && (
                                <Button
                                  onPress={() => void download(b)}
                                  aria-label={t("bak.download_label", { when })}
                                >
                                  {t("bak.download")}
                                </Button>
                              )}
                              {b.status === "done" && writable && (
                                <Button
                                  onPress={() => {
                                    setDone("");
                                    setRestoring(b);
                                  }}
                                  aria-label={t("bak.restore_label", { when })}
                                >
                                  {t("bak.restore")}
                                </Button>
                              )}
                              {b.status === "done" && data.list.can_test && (
                                <Button
                                  onPress={() =>
                                    void act(
                                      () =>
                                        call(
                                          api.POST("/connections/{id}/backups/{backup}/test", {
                                            params: { path: { id: c, backup: b.id } },
                                          }),
                                        ),
                                      t("bak.test_started"),
                                    )
                                  }
                                  aria-label={t("bak.test_label", { when })}
                                >
                                  {t("bak.test")}
                                </Button>
                              )}
                              {b.status !== "running" && writable && (
                                <Button
                                  variant="danger"
                                  onPress={() => setDeleting(b)}
                                  aria-label={t("bak.delete_label", { when })}
                                >
                                  {t("bak.delete")}
                                </Button>
                              )}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </Section>
          <Section title={t("bak.schedule")} description={t("bak.schedule_intro")}>
            {!writable ? (
              <p>{t("bak.schedule_read_only")}</p>
            ) : !data.list.can_schedule ? (
              <p>{t("error.schedule_needs_stored_account")}</p>
            ) : (
              <ScheduleForm
                key={data.list.schedule?.id ?? "new"}
                c={c}
                d={d}
                schedule={data.list.schedule}
                onSaved={(text) => {
                  setDone(text);
                  void reload();
                }}
              />
            )}
          </Section>
        </>
      )}
      {restoring && data && (
        <RestoreDialog
          c={c}
          backup={restoring}
          databases={data.databases}
          onClose={() => setRestoring(null)}
          onDone={() => {
            setRestoring(null);
            setDone(t("bak.restore_started"));
            void reload();
          }}
        />
      )}
      {deleting && (
        <DialogFrame
          isOpen
          onOpenChange={(o) => !o && setDeleting(null)}
          title={t("bak.delete_title")}
        >
          <div className="flex flex-col gap-4">
            <p>{t("bak.delete_text")}</p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                onPress={() => {
                  const b = deleting;
                  setDeleting(null);
                  void act(
                    () =>
                      call(
                        api.DELETE("/connections/{id}/backups/{backup}", {
                          params: { path: { id: c, backup: b.id } },
                        }),
                      ),
                    t("bak.deleted"),
                  );
                }}
              >
                {t("bak.delete")}
              </Button>
              <Button onPress={() => setDeleting(null)}>{t("common.cancel")}</Button>
            </div>
          </div>
        </DialogFrame>
      )}
    </>
  );
}
