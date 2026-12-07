// SPDX-License-Identifier: AGPL-3.0-only
// Table maintenance: VACUUM, ANALYZE and REINDEX on PostgreSQL, ANALYZE,
// CHECK, OPTIMIZE and REPAIR on MariaDB, each with an SQL preview, a stop
// button and the server's messages.
import { useCallback, useState } from "react";
import { useIntl } from "react-intl";
import { ApiError, api, call, type Schemas } from "../api/client";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import type { ObjectRef } from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { SqlBlock } from "./DataView";
import { Alert, Button, DialogFrame, Field, Section, Status } from "./ui";

type Operation = Schemas["Maintenance"]["operation"];

const operations: Record<"postgres" | "mariadb", Operation[]> = {
  postgres: ["vacuum", "vacuum_analyze", "analyze", "vacuum_full", "reindex", "reindex_online"],
  mariadb: ["analyze", "check", "optimize", "repair"],
};

const labels: Record<Operation, MessageId> = {
  vacuum: "maint.op.vacuum",
  vacuum_analyze: "maint.op.vacuum_analyze",
  analyze: "maint.op.analyze",
  vacuum_full: "maint.op.vacuum_full",
  reindex: "maint.op.reindex",
  reindex_online: "maint.op.reindex_online",
  check: "maint.op.check",
  optimize: "maint.op.optimize",
  repair: "maint.op.repair",
};

const explanations: Record<Operation, MessageId> = {
  vacuum: "maint.explain.vacuum",
  vacuum_analyze: "maint.explain.vacuum_analyze",
  analyze: "maint.explain.analyze",
  vacuum_full: "maint.explain.vacuum_full",
  reindex: "maint.explain.reindex",
  reindex_online: "maint.explain.reindex_online",
  check: "maint.explain.check",
  optimize: "maint.explain.optimize",
  repair: "maint.explain.repair",
};

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  heavy: boolean;
};

type Outcome = Schemas["MaintenanceResult"];

function MaintenanceDialog({
  target,
  engine,
  operation,
  onClose,
  onDone,
}: {
  target: ObjectRef;
  engine: "postgres" | "mariadb";
  operation: Operation;
  onClose: () => void;
  onDone: (o: Outcome) => void;
}) {
  const t = useT();
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [running, setRunning] = useState("");
  const body = {
    database: target.d,
    schema: engine === "postgres" ? target.s : undefined,
    table: target.o,
    operation,
  };
  const fetchPreview = useCallback(
    () =>
      call(
        api.POST("/connections/{id}/maintenance/preview", {
          params: { path: { id: target.c } },
          body: {
            database: target.d,
            schema: engine === "postgres" ? target.s : undefined,
            table: target.o,
            operation,
          },
        }),
      ),
    [target, engine, operation],
  );
  const { data: preview, error: loadError } = useLoad<Preview>(fetchPreview);
  const run = async () => {
    if (!preview) return;
    const queryId = `maint-${Date.now()}`;
    setRunning(queryId);
    setError("");
    try {
      const out = await call(
        api.POST("/connections/{id}/maintenance/apply", {
          params: { path: { id: target.c } },
          body: { ...body, fingerprint: preview.fingerprint, confirm, query_id: queryId },
        }),
      );
      onDone(out);
    } catch (e) {
      const text = errorText(t, e);
      setError(
        e instanceof ApiError && e.code === "database_error" ? `${text} ${e.message}` : text,
      );
    } finally {
      setRunning("");
    }
  };
  const [stopError, setStopError] = useState("");
  // The server registers the run only after it checked the preview again,
  // so a stop right after "Run" is retried a few times.
  const stop = async () => {
    if (!running) return;
    setStopError("");
    for (let i = 0; i < 5; i++) {
      try {
        await call(api.POST("/sql/cancel", { body: { query_id: running } }));
        return;
      } catch {
        await new Promise((r) => window.setTimeout(r, 400));
      }
    }
    setStopError(t("maint.stop_failed"));
  };
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && !running && onClose()}
      title={t("maint.title", { op: t(labels[operation]), name: target.o })}
    >
      <div className="flex flex-col gap-4">
        <p>
          {t(
            engine === "mariadb" && operation === "analyze"
              ? "maint.explain.analyze_mariadb"
              : explanations[operation],
          )}
        </p>
        {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
        {preview && (
          <>
            <SqlBlock statements={preview.statements} />
            {preview.heavy && <Alert tone="warning">{t("maint.heavy")}</Alert>}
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
        <Status>{running ? t("maint.running") : ""}</Status>
        {error && <Alert>{error}</Alert>}
        {stopError && <Alert tone="warning">{stopError}</Alert>}
        <div className="flex flex-wrap gap-2">
          {running ? (
            <Button variant="danger" onPress={() => void stop()}>
              {t("maint.stop")}
            </Button>
          ) : (
            <Button variant="primary" onPress={() => void run()} isDisabled={!preview}>
              {t("maint.run")}
            </Button>
          )}
          <Button onPress={onClose} isDisabled={!!running}>
            {t("common.cancel")}
          </Button>
        </div>
      </div>
    </DialogFrame>
  );
}

/** The maintenance section of a table's Structure tab, for designers. */
export function Maintenance({
  target,
  engine,
  kind,
}: {
  target: ObjectRef;
  engine: "postgres" | "mariadb";
  /** A foreign table only offers ANALYZE. */
  kind: string;
}) {
  const t = useT();
  const intl = useIntl();
  const offered = operations[engine].filter((o) => kind !== "foreign_table" || o === "analyze");
  const [op, setOp] = useState<Operation | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [done, setDone] = useState("");
  return (
    <Section title={t("maint.section")} description={t("maint.intro")}>
      <div className="flex flex-wrap gap-2">
        {offered.map((o) => (
          <Button
            key={o}
            onPress={() => {
              setDone("");
              setOutcome(null);
              setOp(o);
            }}
          >
            {t(labels[o])}
          </Button>
        ))}
      </div>
      <Status>{done}</Status>
      {outcome?.failed && (
        <div className="mt-4">
          <Alert>{t("maint.failed")}</Alert>
        </div>
      )}
      {outcome && outcome.messages.length > 0 && (
        <div className="mt-4 overflow-x-auto">
          <table className="w-full text-sm">
            <caption className="text-left font-medium">{t("maint.messages")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="py-2 pr-3 text-left font-semibold">
                  {t("maint.msg_type")}
                </th>
                <th scope="col" className="py-2 pr-3 text-left font-semibold">
                  {t("maint.msg_text")}
                </th>
              </tr>
            </thead>
            <tbody>
              {outcome.messages.map((m, i) => (
                <tr key={i} className="border-b border-line">
                  <td className="py-2 pr-3 align-top font-mono">{m.type}</td>
                  <td className="py-2 pr-3 align-top break-words">{m.text}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {op && (
        <MaintenanceDialog
          target={target}
          engine={engine}
          operation={op}
          onClose={() => setOp(null)}
          onDone={(o) => {
            setOp(null);
            setOutcome(o);
            setDone(
              o.failed
                ? ""
                : t("maint.done", {
                    seconds: intl.formatNumber(o.duration_ms / 1000, { maximumFractionDigits: 1 }),
                  }),
            );
          }}
        />
      )}
    </Section>
  );
}
