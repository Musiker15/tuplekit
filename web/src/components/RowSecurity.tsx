// SPDX-License-Identifier: AGPL-3.0-only
// Row-level security of a PostgreSQL table: whether it is on, whether the
// owner is held to it, and the policies. Switching and dropping go through
// a preview; new policies are written in the SQL editor, because their
// conditions are SQL.
import { useCallback, useState } from "react";
import { useNavigate } from "react-router";
import { api, call, type Schemas } from "../api/client";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { sqlHref, type ObjectRef } from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { canUseSqlEditor, useSession } from "../session";
import { SqlBlock } from "./DataView";
import { useGuard } from "./Reauth";
import { Alert, Button, DialogFrame, Field, Section, Status } from "./ui";

type Action = Schemas["RowSecurityChange"]["action"];
type State = {
  enabled: boolean;
  forced: boolean;
  policies: Schemas["Policy"][];
  writable: boolean;
};
type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  destructive: boolean;
};

const titles: Record<Action, MessageId> = {
  enable: "rls.enable",
  disable: "rls.disable",
  force: "rls.force",
  no_force: "rls.no_force",
  drop_policy: "rls.drop_title",
};

const explanations: Record<Action, MessageId> = {
  enable: "rls.explain.enable",
  disable: "rls.explain.disable",
  force: "rls.explain.force",
  no_force: "rls.explain.no_force",
  drop_policy: "rls.explain.drop_policy",
};

function ChangeDialog({
  target,
  action,
  policy,
  onClose,
  onDone,
}: {
  target: ObjectRef;
  action: Action;
  policy?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const body = {
    database: target.d,
    schema: target.s ?? "",
    table: target.o,
    action,
    policy: policy ?? "",
  };
  const fetchPreview = useCallback(
    () =>
      call(
        api.POST("/connections/{id}/row-security/preview", {
          params: { path: { id: target.c } },
          body: {
            database: target.d,
            schema: target.s ?? "",
            table: target.o,
            action,
            policy: policy ?? "",
          },
        }),
      ),
    [target, action, policy],
  );
  const { data: preview, error: loadError } = useLoad<Preview>(fetchPreview);
  const run = async () => {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await guard(() =>
        call(
          api.POST("/connections/{id}/row-security/apply", {
            params: { path: { id: target.c } },
            body: { ...body, fingerprint: preview.fingerprint, confirm },
          }),
        ),
      );
      onDone();
    } catch (e) {
      setError(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <DialogFrame
      isOpen
      onOpenChange={(o) => !o && !busy && onClose()}
      title={t(titles[action], { name: policy ?? "" })}
    >
      <div className="flex flex-col gap-4">
        <p>{t(explanations[action])}</p>
        {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
        {preview && (
          <>
            <SqlBlock statements={preview.statements} />
            {preview.destructive && <Alert tone="warning">{t("rls.weaker")}</Alert>}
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
        <Status>{busy ? t("rls.running") : ""}</Status>
        {error && <Alert>{error}</Alert>}
        <div className="flex flex-wrap gap-2">
          <Button
            variant={preview?.destructive ? "danger" : "primary"}
            onPress={() => void run()}
            isDisabled={!preview || busy}
          >
            {t("rls.run")}
          </Button>
          <Button onPress={onClose} isDisabled={busy}>
            {t("common.cancel")}
          </Button>
        </div>
      </div>
    </DialogFrame>
  );
}

/** A name for the template, always quoted, so reserved words and upper case work. */
export function pgIdent(name: string): string {
  return `"${name.replaceAll('"', '""')}"`;
}

/** A policy name or role as plain text; "public" means every role. */
function roleText(t: ReturnType<typeof useT>, roles: string[]): string {
  return roles.map((r) => (r === "public" ? t("rls.all_roles") : r)).join(", ");
}

/** The row-level security section of a PostgreSQL table's Structure tab. */
export function RowSecurity({ target }: { target: ObjectRef }) {
  const t = useT();
  const navigate = useNavigate();
  const { session } = useSession();
  // New policies are written in the SQL editor, which needs a role on the
  // whole database.
  const editor = canUseSqlEditor(session, target.c, "postgres", target.d);
  const [dialog, setDialog] = useState<{ action: Action; policy?: string } | null>(null);
  const [done, setDone] = useState("");
  const fetchState = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/row-security", {
          params: {
            path: { id: target.c },
            query: { database: target.d, schema: target.s ?? "", table: target.o ?? "" },
          },
        }),
      ),
    [target],
  );
  const { data, error, reload } = useLoad<State>(fetchState);
  const th = "py-2 pr-3 text-left font-semibold";
  const td = "py-2 pr-3 align-top";
  const template = () => {
    const name = `${pgIdent(target.s ?? "public")}.${pgIdent(target.o ?? "")}`;
    return `-- ${t("rls.template_hint")}\nCREATE POLICY new_policy ON ${name}\n  FOR SELECT\n  TO PUBLIC\n  USING (false);\n`;
  };
  return (
    <Section title={t("rls.title")} description={t("rls.intro")}>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && (
        <>
          <p className="mb-2">
            {t(data.enabled ? "rls.status_on" : "rls.status_off")}{" "}
            {data.enabled && t(data.forced ? "rls.status_forced" : "rls.status_not_forced")}
          </p>
          {data.writable && (
            <div className="mb-4 flex flex-wrap gap-2">
              {data.enabled ? (
                <Button variant="danger" onPress={() => setDialog({ action: "disable" })}>
                  {t("rls.disable")}
                </Button>
              ) : (
                <Button onPress={() => setDialog({ action: "enable" })}>{t("rls.enable")}</Button>
              )}
              {data.forced ? (
                <Button onPress={() => setDialog({ action: "no_force" })}>
                  {t("rls.no_force")}
                </Button>
              ) : (
                <Button onPress={() => setDialog({ action: "force" })}>{t("rls.force")}</Button>
              )}
              {editor && (
                <Button
                  onPress={() =>
                    void navigate(sqlHref({ c: target.c, d: target.d, s: target.s }), {
                      state: { sql: template() },
                    })
                  }
                >
                  {t("rls.new")}
                </Button>
              )}
            </div>
          )}
          {data.policies.length === 0 ? (
            <p className="text-muted">
              {t(data.enabled ? "rls.no_policies_on" : "rls.no_policies")}
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <caption className="text-left font-medium">{t("rls.policies")}</caption>
                <thead>
                  <tr className="border-b border-line">
                    <th scope="col" className={th}>
                      {t("rls.col_name")}
                    </th>
                    <th scope="col" className={th}>
                      {t("rls.col_command")}
                    </th>
                    <th scope="col" className={th}>
                      {t("rls.col_kind")}
                    </th>
                    <th scope="col" className={th}>
                      {t("rls.col_roles")}
                    </th>
                    <th scope="col" className={th}>
                      {t("rls.col_using")}
                    </th>
                    <th scope="col" className={th}>
                      {t("rls.col_check")}
                    </th>
                    {data.writable && (
                      <th scope="col" className={th}>
                        <span className="sr-only">{t("common.actions")}</span>
                      </th>
                    )}
                  </tr>
                </thead>
                <tbody>
                  {data.policies.map((p) => (
                    <tr key={p.name} className="border-b border-line">
                      <th scope="row" className={`${td} text-left font-normal break-all`}>
                        {p.name}
                      </th>
                      <td className={`${td} font-mono`}>{p.command}</td>
                      <td className={td}>
                        {t(p.permissive ? "rls.permissive" : "rls.restrictive")}
                      </td>
                      <td className={`${td} break-all`}>{roleText(t, p.roles)}</td>
                      <td className={`${td} font-mono break-all`}>{p.using || "–"}</td>
                      <td className={`${td} font-mono break-all`}>{p.with_check || "–"}</td>
                      {data.writable && (
                        <td className={td}>
                          <Button
                            variant="danger"
                            onPress={() => setDialog({ action: "drop_policy", policy: p.name })}
                            aria-label={t("rls.drop", { name: p.name })}
                          >
                            {t("rls.drop_short")}
                          </Button>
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
      <Status>{done}</Status>
      {dialog && (
        <ChangeDialog
          target={target}
          action={dialog.action}
          policy={dialog.policy}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            setDone(t("rls.done"));
            reload();
          }}
        />
      )}
    </Section>
  );
}
