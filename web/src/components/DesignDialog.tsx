// SPDX-License-Identifier: AGPL-3.0-only
// Every change of the table designer goes through this dialog: the form
// builds an intent, the server returns the statements, the user reads them
// and only then runs exactly these statements.
import { type ReactNode, useState } from "react";
import { Form } from "react-aria-components";
import { ApiError, api, call, type Schemas } from "../api/client";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";
import { SqlBlock } from "./DataView";
import { Alert, Button, DialogFrame, Field } from "./ui";

export type DesignTarget = { c: string; d: string; s: string; table: string };
export type DesignChange = Schemas["DesignerChange"]["change"];
type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  transactional: boolean;
};

export function DesignDialog({
  isOpen,
  onOpenChange,
  title,
  target,
  makeChange,
  onApplied,
  children,
}: {
  isOpen: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  target: DesignTarget;
  /** Builds the change from the form; a string is a message for the user. */
  makeChange: () => DesignChange | string;
  onApplied: (table: string) => void;
  children?: ReactNode;
}) {
  const t = useT();
  const [preview, setPreview] = useState<{ change: DesignChange; data: Preview } | null>(null);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);

  // Errors of the database server come with its own message, shown as text.
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    const server =
      e instanceof ApiError && (e.code === "database_error" || e.code === "ddl_partly_applied");
    return server ? `${text} ${e.message}` : text;
  };
  const close = (open: boolean) => {
    if (!open) {
      setPreview(null);
      setError("");
      setConfirm("");
    }
    onOpenChange(open);
  };
  const body = (change: DesignChange) => ({
    database: target.d,
    schema: target.s || undefined,
    table: target.table || undefined,
    change,
  });

  const showPreview = async () => {
    const change = makeChange();
    if (typeof change === "string") {
      setError(change);
      return;
    }
    setBusy(true);
    try {
      const data = await call(
        api.POST("/connections/{id}/ddl/preview", {
          params: { path: { id: target.c } },
          body: body(change),
        }),
      );
      setPreview({ change, data });
      setError("");
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const apply = async () => {
    if (!preview) return;
    setBusy(true);
    try {
      const r = await call(
        api.POST("/connections/{id}/ddl/apply", {
          params: { path: { id: target.c } },
          body: { ...body(preview.change), fingerprint: preview.data.fingerprint, confirm },
        }),
      );
      close(false);
      onApplied(r.table);
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <DialogFrame isOpen={isOpen} onOpenChange={close} title={title}>
      {preview === null ? (
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            void showPreview();
          }}
          className="flex flex-col gap-4"
        >
          {children}
          {error && <Alert>{error}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" isDisabled={busy}>
              {t("design.show_sql")}
            </Button>
            <Button onPress={() => close(false)}>{t("common.cancel")}</Button>
          </div>
        </Form>
      ) : (
        <div className="flex flex-col gap-4">
          <p>{t("design.preview_intro")}</p>
          <SqlBlock statements={preview.data.statements} />
          {!preview.data.transactional && (
            <Alert tone="warning">{t("design.not_transactional")}</Alert>
          )}
          {preview.data.confirm_required && (
            <Field
              label={t("design.confirm_label", { name: target.table })}
              name="confirm"
              value={confirm}
              onChange={setConfirm}
              autoComplete="off"
            />
          )}
          {error && <Alert>{error}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button variant="primary" onPress={() => void apply()} isDisabled={busy}>
              {t("design.apply")}
            </Button>
            <Button onPress={() => setPreview(null)}>{t("common.back")}</Button>
          </div>
        </div>
      )}
    </DialogFrame>
  );
}
