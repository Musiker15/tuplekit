// SPDX-License-Identifier: AGPL-3.0-only
// Export and import of a table, and running an SQL file. Downloads stream
// from the server; uploads show their progress and can be stopped.
import { useId, useRef, useState } from "react";
import { ApiError, apiBase, api, call } from "../api/client";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";
import { query, type Upload, upload } from "../lib/upload";
import { Alert, Button, DialogFrame, SelectField, Status } from "./ui";

export type TableTarget = { c: string; d: string; s: string; table: string };

const delimiters = ["comma", "semicolon", "tab"] as const;

/** A labelled progress bar for an upload. */
function Progress({ sent, total, label }: { sent: number; total: number; label: string }) {
  const id = useId();
  const percent = total > 0 ? Math.round((sent / total) * 100) : 0;
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-sm">
        {label}
      </label>
      <progress id={id} max={100} value={percent} className="w-full">
        {percent} %
      </progress>
    </div>
  );
}

/** Describes an error; the database server's own message is shown as text. */
function describe(t: ReturnType<typeof useT>, e: unknown): string {
  const text = errorText(t, e);
  const own =
    e instanceof ApiError &&
    [
      "database_error",
      "import_invalid",
      "script_partly_applied",
      "script_unsupported",
      "statement_not_allowed",
      "confirm_unbounded",
    ].includes(e.code);
  return own && e instanceof ApiError ? `${text} ${e.message}` : text;
}

export function ExportDialog({ target, onClose }: { target: TableTarget; onClose: () => void }) {
  const t = useT();
  const [format, setFormat] = useState("csv");
  const [delimiter, setDelimiter] = useState("comma");
  const href = `${apiBase}/connections/${encodeURIComponent(target.c)}/export?${query({
    database: target.d,
    schema: target.s,
    table: target.table,
    format,
    delimiter: format === "csv" ? delimiter : undefined,
  })}`;
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && onClose()}
      title={t("transfer.export_title", { name: target.table })}
    >
      <div className="flex flex-col gap-4">
        <SelectField
          id="export-format"
          label={t("transfer.format")}
          value={format}
          onChange={setFormat}
          options={["csv", "json", "sql"].map((f) => ({
            value: f,
            label: t(`transfer.format_${f}` as "transfer.format_csv"),
          }))}
        />
        {format === "csv" && (
          <SelectField
            id="export-delimiter"
            label={t("transfer.delimiter")}
            value={delimiter}
            onChange={setDelimiter}
            options={delimiters.map((d) => ({ value: d, label: t(`transfer.delimiter_${d}`) }))}
          />
        )}
        <p className="text-sm text-muted">{t("transfer.export_hint")}</p>
        <div className="flex flex-wrap gap-2">
          <a
            href={href}
            download
            onClick={() => setTimeout(onClose, 0)}
            className="inline-flex min-h-10 items-center justify-center rounded-md border border-accent bg-accent px-4 py-2 text-sm font-medium text-on-accent hover:bg-accent-hover"
          >
            {t("transfer.download")}
          </a>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

export function ImportDialog({
  target,
  onClose,
  onImported,
}: {
  target: TableTarget;
  onClose: () => void;
  onImported: (rows: number) => void;
}) {
  const t = useT();
  const fileId = useId();
  const [file, setFile] = useState<File | null>(null);
  const [format, setFormat] = useState("csv");
  const [delimiter, setDelimiter] = useState("comma");
  const [header, setHeader] = useState(true);
  const [emptyNull, setEmptyNull] = useState(true);
  const [progress, setProgress] = useState<{ sent: number; total: number } | null>(null);
  const [error, setError] = useState("");
  const running = useRef<Upload<{ rows: number }> | null>(null);

  const pick = (f: File | null) => {
    setFile(f);
    if (f && /\.json$/i.test(f.name)) setFormat("json");
    if (f && /\.csv$/i.test(f.name)) setFormat("csv");
  };
  const start = async () => {
    if (!file) {
      setError(t("transfer.choose_file"));
      return;
    }
    setError("");
    setProgress({ sent: 0, total: file.size });
    const path = `/connections/${encodeURIComponent(target.c)}/import?${query({
      database: target.d,
      schema: target.s,
      table: target.table,
      format,
      delimiter: format === "csv" ? delimiter : undefined,
      header: format === "csv" ? String(header) : undefined,
      empty: format === "csv" && !emptyNull ? "text" : undefined,
    })}`;
    const up = upload<{ rows: number }>(path, file, (sent, total) => setProgress({ sent, total }));
    running.current = up;
    try {
      const r = await up.done;
      onImported(r.rows);
      onClose();
    } catch (e) {
      setError(describe(t, e));
    } finally {
      running.current = null;
      setProgress(null);
    }
  };

  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && !progress && onClose()}
      title={t("transfer.import_title", { name: target.table })}
      dismissable={!progress}
    >
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-1">
          <label htmlFor={fileId} className="text-sm font-medium">
            {t("transfer.file")}
          </label>
          <input
            id={fileId}
            type="file"
            accept=".csv,.json,.ndjson,.txt"
            onChange={(e) => pick(e.target.files?.[0] ?? null)}
          />
        </div>
        <SelectField
          id="import-format"
          label={t("transfer.format")}
          value={format}
          onChange={setFormat}
          options={["csv", "json"].map((f) => ({
            value: f,
            label: t(`transfer.format_${f}` as "transfer.format_csv"),
          }))}
        />
        {format === "csv" && (
          <>
            <SelectField
              id="import-delimiter"
              label={t("transfer.delimiter")}
              value={delimiter}
              onChange={setDelimiter}
              options={delimiters.map((d) => ({ value: d, label: t(`transfer.delimiter_${d}`) }))}
            />
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={header}
                onChange={(e) => setHeader(e.target.checked)}
              />
              {t("transfer.header")}
            </label>
            <label className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={emptyNull}
                onChange={(e) => setEmptyNull(e.target.checked)}
              />
              {t("transfer.empty_null")}
            </label>
          </>
        )}
        <p className="text-sm text-muted">{t("transfer.import_hint")}</p>
        {progress && (
          <Progress sent={progress.sent} total={progress.total} label={t("transfer.uploading")} />
        )}
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap gap-2">
          {progress ? (
            <Button onPress={() => running.current?.abort()}>{t("transfer.stop")}</Button>
          ) : (
            <>
              <Button variant="primary" onPress={() => void start()}>
                {t("transfer.import")}
              </Button>
              <Button onPress={onClose}>{t("common.cancel")}</Button>
            </>
          )}
        </div>
      </div>
    </DialogFrame>
  );
}

/** Runs an SQL file against a database; shown on the SQL editor page. */
export function ScriptRunner({
  target,
  ready,
}: {
  target: { c: string; d: string; s: string };
  ready: boolean;
}) {
  const t = useT();
  const fileId = useId();
  const [file, setFile] = useState<File | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [progress, setProgress] = useState<{ sent: number; total: number } | null>(null);
  const [result, setResult] = useState("");
  const [error, setError] = useState("");
  const running = useRef<{
    up: Upload<{ statements: number; executed: number }>;
    id: string;
  } | null>(null);

  const start = async () => {
    if (!file) {
      setError(t("transfer.choose_file"));
      return;
    }
    setError("");
    setResult("");
    setProgress({ sent: 0, total: file.size });
    const id = crypto.randomUUID();
    const path = `/connections/${encodeURIComponent(target.c)}/sql/script?${query({
      database: target.d,
      schema: target.s,
      confirm_unbounded: confirm ? "true" : undefined,
      query_id: id,
    })}`;
    const up = upload<{ statements: number; executed: number }>(path, file, (sent, total) =>
      setProgress({ sent, total }),
    );
    running.current = { up, id };
    try {
      const r = await up.done;
      setResult(t("transfer.script_done", { n: r.executed }));
    } catch (e) {
      setError(describe(t, e));
    } finally {
      running.current = null;
      setProgress(null);
    }
  };
  const stop = async () => {
    const cur = running.current;
    if (!cur) return;
    await call(api.POST("/sql/cancel", { body: { query_id: cur.id } })).catch(() => undefined);
    cur.up.abort();
  };

  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-muted">{t("transfer.script_hint")}</p>
      <div className="flex flex-col gap-1">
        <label htmlFor={fileId} className="text-sm font-medium">
          {t("transfer.sql_file")}
        </label>
        <input
          id={fileId}
          type="file"
          accept=".sql,.txt"
          onChange={(e) => setFile(e.target.files?.[0] ?? null)}
        />
      </div>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />
        {t("transfer.script_confirm")}
      </label>
      {progress && (
        <Progress sent={progress.sent} total={progress.total} label={t("transfer.uploading")} />
      )}
      <Status>{result}</Status>
      {error && <Alert>{error}</Alert>}
      <div className="flex flex-wrap gap-2">
        {progress ? (
          <Button onPress={() => void stop()}>{t("transfer.stop")}</Button>
        ) : (
          <Button variant="primary" isDisabled={!ready} onPress={() => void start()}>
            {t("transfer.run_file")}
          </Button>
        )}
      </div>
    </div>
  );
}
