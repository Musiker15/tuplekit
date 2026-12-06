// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useState } from "react";
import { Form } from "react-aria-components";
import { api, call, type Connection, type Schemas } from "../api/client";
import { useGuard } from "../components/Reauth";
import { EnvironmentBadge } from "../components/Shell";
import {
  Alert,
  Button,
  DialogFrame,
  EmptyState,
  Field,
  PageHeader,
  SelectField,
  Status,
} from "../components/ui";
import { useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { useLoad } from "../lib/useLoad";
import { can, useSession } from "../session";

type Input = Schemas["ConnectionInput"];
type TestResult = Schemas["TestResult"];

const empty = {
  name: "",
  engine: "postgres",
  host: "",
  port: "",
  database: "",
  tls_mode: "verify-full",
  ca_cert: "",
  environment: "test",
  credential_mode: "stored",
  username: "",
  password: "",
};
type FormState = typeof empty;

function toInput(f: FormState, editing: boolean): Input {
  const input: Input = {
    name: f.name.trim(),
    engine: f.engine as Input["engine"],
    host: f.host.trim(),
    port: f.port ? Number(f.port) : 0,
    database: f.database.trim(),
    tls_mode: f.tls_mode as Input["tls_mode"],
    ca_cert: f.ca_cert,
    environment: f.environment as Input["environment"],
    credential_mode: f.credential_mode as Input["credential_mode"],
    username: f.username.trim(),
  };
  // When editing, an empty password field keeps the stored password.
  if (!editing || f.password !== "") input.password = f.password;
  return input;
}

function TestOutcome({ result }: { result: TestResult | null }) {
  const t = useT();
  if (!result) return <Status />;
  if (result.ok && result.info) {
    return (
      <Status>
        {t("connections.test_ok", {
          engine: result.info.engine === "postgres" ? "PostgreSQL" : "MariaDB",
          version: result.info.version,
          tls: result.info.tls ? "yes" : "no",
        })}
      </Status>
    );
  }
  return (
    <output aria-live="polite" className="block">
      <Alert>
        {t(`error.${result.code ?? "connection_failed"}` as "error.connection_failed")}
        {result.message && (
          <span className="mt-1 block font-mono text-sm break-all">{result.message}</span>
        )}
      </Alert>
    </output>
  );
}

function ConnectionForm({
  initial,
  onSaved,
  onCancel,
}: {
  initial: Connection | null;
  onSaved: () => void;
  onCancel: () => void;
}) {
  const t = useT();
  const editing = initial !== null;
  const [f, setF] = useState<FormState>(() =>
    initial
      ? { ...empty, ...initial, port: String(initial.port), ca_cert: "", password: "" }
      : empty,
  );
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [result, setResult] = useState<TestResult | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (k: keyof FormState) => (v: string) => setF((s) => ({ ...s, [k]: v }));

  const fail = (e: unknown) => {
    const fe = fieldErrors(t, e);
    if (Object.keys(fe).length) setErrors(fe);
    else setError(errorText(t, e));
  };

  const save = async () => {
    setBusy(true);
    setErrors({});
    setError("");
    try {
      const body = toInput(f, editing);
      if (editing && initial) {
        if (!initial.has_ca_cert || f.ca_cert !== "") body.ca_cert = f.ca_cert;
        else delete body.ca_cert;
        await call(api.PATCH("/connections/{id}", { params: { path: { id: initial.id } }, body }));
      } else {
        await call(api.POST("/connections", { body }));
      }
      onSaved();
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const test = async () => {
    setBusy(true);
    setErrors({});
    setError("");
    setResult(null);
    try {
      setResult(await call(api.POST("/connections/test", { body: toInput(f, false) })));
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
      className="flex flex-col gap-4"
    >
      {error && <Alert>{error}</Alert>}
      <Field
        label={t("connections.name")}
        name="name"
        value={f.name}
        onChange={set("name")}
        error={errors.name}
        required
        maxLength={100}
      />
      <SelectField
        id="engine"
        label={t("connections.engine")}
        value={f.engine}
        onChange={set("engine")}
        options={[
          { value: "postgres", label: "PostgreSQL" },
          { value: "mariadb", label: "MariaDB" },
        ]}
      />
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <div className="sm:col-span-2">
          <Field
            label={t("connections.host")}
            name="host"
            value={f.host}
            onChange={set("host")}
            error={errors.host}
            required
          />
        </div>
        <Field
          label={t("connections.port")}
          description={t("connections.port_hint")}
          name="port"
          value={f.port}
          onChange={set("port")}
          error={errors.port}
          inputMode="numeric"
        />
      </div>
      <Field
        label={t("connections.database")}
        description={t("connections.database_hint")}
        name="database"
        value={f.database}
        onChange={set("database")}
        error={errors.database}
      />
      <SelectField
        id="environment"
        label={t("connections.environment")}
        description={t("connections.environment_hint")}
        value={f.environment}
        onChange={set("environment")}
        options={[
          { value: "test", label: t("env.test") },
          { value: "production", label: t("env.production") },
        ]}
      />
      <SelectField
        id="credential_mode"
        label={t("connections.credential_mode")}
        description={
          f.credential_mode === "stored"
            ? t("connections.mode_stored_hint")
            : t("connections.mode_per_user_hint")
        }
        value={f.credential_mode}
        onChange={set("credential_mode")}
        options={[
          { value: "stored", label: t("connections.mode_stored") },
          { value: "per_user", label: t("connections.mode_per_user") },
        ]}
      />
      {f.credential_mode === "stored" && (
        <>
          <Field
            label={t("connections.username")}
            name="db-username"
            value={f.username}
            onChange={set("username")}
            error={errors.username}
            required
            autoComplete="off"
          />
          <Field
            label={t("connections.password")}
            description={
              editing && initial?.has_password ? t("connections.password_keep") : undefined
            }
            name="db-password"
            type="password"
            value={f.password}
            onChange={set("password")}
            error={errors.password}
            autoComplete="new-password"
          />
        </>
      )}
      <details className="rounded-md border border-line p-3">
        <summary className="cursor-pointer font-medium">{t("connections.advanced")}</summary>
        <div className="mt-4 flex flex-col gap-4">
          <SelectField
            id="tls_mode"
            label={t("connections.tls")}
            description={t(
              `connections.tls_${f.tls_mode.replace("-", "_")}_hint` as "connections.tls_verify_full_hint",
            )}
            value={f.tls_mode}
            onChange={set("tls_mode")}
            options={[
              { value: "verify-full", label: t("connections.tls_verify_full") },
              { value: "disable", label: t("connections.tls_disable") },
            ]}
          />
          <Field
            label={t("connections.ca_cert")}
            description={
              editing && initial?.has_ca_cert
                ? t("connections.ca_cert_keep")
                : t("connections.ca_cert_hint")
            }
            name="ca_cert"
            value={f.ca_cert}
            onChange={set("ca_cert")}
            error={errors.ca_cert}
            multiline
          />
        </div>
      </details>
      <TestOutcome result={result} />
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="quiet" onPress={onCancel}>
          {t("common.cancel")}
        </Button>
        {f.credential_mode === "stored" && (!editing || f.password !== "") && (
          <Button onPress={test} isDisabled={busy}>
            {t("connections.test")}
          </Button>
        )}
        <Button type="submit" variant="primary" isDisabled={busy}>
          {t("common.save")}
        </Button>
      </div>
    </Form>
  );
}

function DeleteConnection({
  conn,
  onDone,
  onCancel,
}: {
  conn: Connection;
  onDone: () => void;
  onCancel: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [typed, setTyped] = useState("");
  const [error, setError] = useState("");
  const production = conn.environment === "production";
  const remove = async () => {
    setError("");
    try {
      await guard(() =>
        call(api.DELETE("/connections/{id}", { params: { path: { id: conn.id } } })),
      );
      onDone();
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <div className="flex flex-col gap-4">
      <p>{t("connections.delete_consequence", { name: conn.name })}</p>
      {error && <Alert>{error}</Alert>}
      {production && (
        <Field
          label={t("connections.delete_type_name", { name: conn.name })}
          name="confirm-name"
          value={typed}
          onChange={setTyped}
          required
          autoComplete="off"
        />
      )}
      <div className="flex justify-end gap-2">
        <Button variant="quiet" onPress={onCancel}>
          {t("common.cancel")}
        </Button>
        <Button variant="danger" onPress={remove} isDisabled={production && typed !== conn.name}>
          {t("connections.delete")}
        </Button>
      </div>
    </div>
  );
}

function OwnAccount({
  conn,
  onDone,
  onCancel,
}: {
  conn: Connection;
  onDone: () => void;
  onCancel: () => void;
}) {
  const t = useT();
  const [username, setUsername] = useState(conn.own_username ?? "");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const save = async () => {
    setError("");
    try {
      await call(
        api.PUT("/connections/{id}/credentials", {
          params: { path: { id: conn.id } },
          body: { username, password },
        }),
      );
      onDone();
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
      className="flex flex-col gap-4"
    >
      <p className="text-muted">{t("connections.own_intro")}</p>
      {error && <Alert>{error}</Alert>}
      <Field
        label={t("connections.username")}
        name="own-username"
        value={username}
        onChange={setUsername}
        required
        autoComplete="off"
      />
      <Field
        label={t("connections.password")}
        name="own-password"
        type="password"
        value={password}
        onChange={setPassword}
        autoComplete="new-password"
      />
      <div className="flex justify-end gap-2">
        <Button variant="quiet" onPress={onCancel}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" variant="primary">
          {t("common.save")}
        </Button>
      </div>
    </Form>
  );
}

type Dialog =
  | { kind: "none" }
  | { kind: "create" }
  | { kind: "edit"; conn: Connection }
  | { kind: "delete"; conn: Connection }
  | { kind: "own"; conn: Connection };

export function ConnectionsPage({ onChanged }: { onChanged: () => void }) {
  const t = useT();
  const { session } = useSession();
  const manage = can(session, "connections.manage");
  const [dialog, setDialog] = useState<Dialog>({ kind: "none" });
  const [results, setResults] = useState<Record<string, TestResult>>({});
  const [notice, setNotice] = useState("");

  const fetchList = useCallback(() => call(api.GET("/connections")), []);
  const { data: list, error: loadError, reload: load } = useLoad(fetchList);

  const changed = (message: string) => {
    setDialog({ kind: "none" });
    setNotice(message);
    load();
    onChanged();
  };

  const test = async (c: Connection) => {
    try {
      const r = await call(api.POST("/connections/{id}/test", { params: { path: { id: c.id } } }));
      setResults((s) => ({ ...s, [c.id]: r }));
    } catch (e) {
      setResults((s) => ({ ...s, [c.id]: { ok: false, message: errorText(t, e) } }));
    }
  };

  const close = () => setDialog({ kind: "none" });

  return (
    <>
      <PageHeader
        title={t("connections.title")}
        description={t("connections.intro")}
        actions={
          manage && (
            <Button variant="primary" onPress={() => setDialog({ kind: "create" })}>
              {t("connections.add")}
            </Button>
          )
        }
      />
      <Status>{notice}</Status>
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      {list && list.length === 0 && (
        <EmptyState title={t("connections.empty_title")}>
          {manage ? t("connections.empty_manage") : t("connections.empty_user")}
        </EmptyState>
      )}
      {list && list.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left">
            <caption className="sr-only">{t("connections.title")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="p-2">
                  {t("connections.name")}
                </th>
                <th scope="col" className="p-2">
                  {t("connections.server")}
                </th>
                <th scope="col" className="p-2">
                  {t("connections.environment")}
                </th>
                <th scope="col" className="p-2">
                  {t("connections.credential_mode")}
                </th>
                <th scope="col" className="p-2">
                  {t("connections.level")}
                </th>
                <th scope="col" className="p-2">
                  {t("common.actions")}
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((c) => (
                <tr key={c.id} className="border-b border-line align-top">
                  <th scope="row" className="p-2 font-medium break-all">
                    {c.name}
                  </th>
                  <td className="p-2">
                    <span className="block">
                      {c.engine === "postgres" ? "PostgreSQL" : "MariaDB"}
                    </span>
                    <span className="font-mono text-sm break-all text-muted">
                      {c.host}:{c.port}
                      {c.database && ` / ${c.database}`}
                    </span>
                  </td>
                  <td className="p-2">
                    <EnvironmentBadge env={c.environment} />
                  </td>
                  <td className="p-2">
                    {c.credential_mode === "stored"
                      ? t("connections.mode_stored")
                      : t("connections.mode_per_user")}
                    {c.credential_mode === "per_user" && (
                      <span className="block text-sm text-muted">
                        {c.has_own_account
                          ? t("connections.own_set")
                          : t("connections.own_missing")}
                      </span>
                    )}
                  </td>
                  <td className="p-2">{t(`level.${c.level}` as "level.read")}</td>
                  <td className="p-2">
                    <div className="flex flex-wrap gap-2">
                      <Button
                        onPress={() => test(c)}
                        aria-label={t("connections.test_named", { name: c.name })}
                      >
                        {t("connections.test")}
                      </Button>
                      {c.credential_mode === "per_user" && (
                        <Button
                          onPress={() => setDialog({ kind: "own", conn: c })}
                          aria-label={t("connections.own_named", { name: c.name })}
                        >
                          {t("connections.own")}
                        </Button>
                      )}
                      {manage && (
                        <>
                          <Button
                            onPress={() => setDialog({ kind: "edit", conn: c })}
                            aria-label={t("connections.edit_named", { name: c.name })}
                          >
                            {t("common.edit")}
                          </Button>
                          <Button
                            variant="danger"
                            onPress={() => setDialog({ kind: "delete", conn: c })}
                            aria-label={t("connections.delete_named", { name: c.name })}
                          >
                            {t("connections.delete")}
                          </Button>
                        </>
                      )}
                    </div>
                    {results[c.id] && (
                      <div className="mt-2">
                        <TestOutcome result={results[c.id] ?? null} />
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <DialogFrame
        isOpen={dialog.kind === "create" || dialog.kind === "edit"}
        onOpenChange={(o) => !o && close()}
        title={dialog.kind === "edit" ? t("connections.edit_title") : t("connections.add")}
      >
        {(dialog.kind === "create" || dialog.kind === "edit") && (
          <ConnectionForm
            initial={dialog.kind === "edit" ? dialog.conn : null}
            onSaved={() => changed(t("connections.saved"))}
            onCancel={close}
          />
        )}
      </DialogFrame>
      <DialogFrame
        isOpen={dialog.kind === "delete"}
        onOpenChange={(o) => !o && close()}
        title={t("connections.delete_title")}
      >
        {dialog.kind === "delete" && (
          <DeleteConnection
            conn={dialog.conn}
            onDone={() => changed(t("connections.deleted"))}
            onCancel={close}
          />
        )}
      </DialogFrame>
      <DialogFrame
        isOpen={dialog.kind === "own"}
        onOpenChange={(o) => !o && close()}
        title={t("connections.own_title")}
      >
        {dialog.kind === "own" && (
          <OwnAccount
            conn={dialog.conn}
            onDone={() => changed(t("connections.own_saved"))}
            onCancel={close}
          />
        )}
      </DialogFrame>
    </>
  );
}
