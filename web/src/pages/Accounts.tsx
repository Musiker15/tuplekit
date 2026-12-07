// SPDX-License-Identifier: AGPL-3.0-only
// Database users and roles of a connection's server: properties, passwords,
// memberships and privileges. Every change is previewed as SQL and confirmed
// with a passkey or TOTP code; powerful rights also need the account name.
import { useCallback, useMemo, useState } from "react";
import { Form } from "react-aria-components";
import { useLocation, useNavigate } from "react-router";
import { ApiError, api, call, type Schemas } from "../api/client";
import { SqlBlock } from "../components/DataView";
import { useGuard } from "../components/Reauth";
import {
  Alert,
  Badge,
  Button,
  Code,
  DialogFrame,
  EmptyState,
  Field,
  PageHeader,
  Section,
  SelectField,
  Status,
} from "../components/ui";
import { catalogs, type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { useLoad } from "../lib/useLoad";

type Account = Schemas["Account"];
type Grant = Schemas["Grant"];
type Catalog = Schemas["AccountCatalog"];
type ObjectRef = Schemas["ObjectRef"];
type Change = Schemas["AccountChange"]["change"];
type Engine = "postgres" | "mariadb";
type T = ReturnType<typeof useT>;

const sameAccount = (a: { name: string; host: string }, b: { name: string; host: string }) =>
  a.name === b.name && a.host === b.host;

const accountLabel = (a: { name: string; host: string }) =>
  a.host ? `${a.name}@${a.host}` : a.name;

function known(id: string): id is MessageId {
  return id in catalogs.en;
}

/** The kinds whose privileges share their explanations with another kind. */
const privilegeGroups: Record<string, string> = {
  all_tables: "table",
  all_sequences: "sequence",
  default_tables: "table",
  default_sequences: "sequence",
  default_functions: "function",
  default_types: "type",
  default_schemas: "schema",
};

/** Default privileges: objects a role creates from now on. */
const isDefault = (kind: string) => kind.startsWith("default_");

/** The plain-language explanation of a privilege. */
export function privilegeText(t: T, engine: Engine, kind: string, privilege: string): string {
  const slug = privilege.toLowerCase().replaceAll(" ", "_");
  const group = privilegeGroups[kind] ?? kind;
  const id =
    engine === "postgres" ? `acc.priv.postgres.${group}.${slug}` : `acc.priv.mariadb.${slug}`;
  return known(id) ? t(id) : t("acc.priv.unknown");
}

function attributeLabel(t: T, engine: Engine, name: string): string {
  const id = `acc.attr_label.${engine}.${name}`;
  return known(id) ? t(id) : name;
}

function attributeText(t: T, engine: Engine, name: string): string {
  const id = `acc.attr.${engine}.${name}`;
  return known(id) ? t(id) : "";
}

/** How an object is written in the lists, as plain text. */
const q = (s?: string) => s ?? "";

function objectText(engine: Engine, o: ObjectRef): string {
  switch (o.kind) {
    case "global":
      return "*.*";
    case "database":
      return engine === "mariadb" ? `${q(o.database)}.*` : q(o.database);
    case "schema":
      return q(o.schema);
    case "all_tables":
    case "all_sequences":
      return `${q(o.schema)}.*`;
    default:
      if (isDefault(o.kind)) return `${q(o.name)} (${o.schema ? `${q(o.schema)}.*` : "*"})`;
      return engine === "mariadb" ? `${q(o.database)}.${q(o.name)}` : `${q(o.schema)}.${q(o.name)}`;
  }
}

type Preview = {
  statements: Schemas["Statement"][];
  fingerprint: string;
  confirm_required: boolean;
  powerful: {
    kind: "attribute" | "privilege" | "role" | "takeover" | "current";
    name: string;
    object?: ObjectRef;
  }[];
  transactional: boolean;
};

/** Shows the statements of a change, then runs exactly these after a fresh confirmation. */
function ChangeDialog({
  connection,
  database,
  engine,
  pending,
  onClose,
  onApplied,
}: {
  connection: string;
  database: string;
  engine: Engine;
  pending: { title: string; change: Change };
  onClose: () => void;
  onApplied: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const body = useMemo(
    () => ({ database: database || undefined, change: pending.change }),
    [database, pending.change],
  );
  const fetchPreview = useCallback(
    () =>
      call(
        api.POST("/connections/{id}/accounts/preview", {
          params: { path: { id: connection } },
          body,
        }),
      ) as Promise<Preview>,
    [connection, body],
  );
  const { data: preview, error: loadError } = useLoad(fetchPreview);
  const describe = (e: unknown) => {
    const text = errorText(t, e);
    const server =
      e instanceof ApiError && (e.code === "database_error" || e.code === "ddl_partly_applied");
    return server ? `${text} ${e.message}` : text;
  };
  const apply = async () => {
    if (!preview) return;
    setBusy(true);
    setError("");
    try {
      await guard(() =>
        call(
          api.POST("/connections/{id}/accounts/apply", {
            params: { path: { id: connection } },
            body: { ...body, fingerprint: preview.fingerprint, confirm },
          }),
        ),
      );
      onApplied();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  };
  const name = pending.change.account.name;
  return (
    <DialogFrame isOpen onOpenChange={(o) => !o && onClose()} title={pending.title}>
      <div className="flex flex-col gap-4">
        {loadError !== null && <Alert>{describe(loadError)}</Alert>}
        {!preview && loadError === null && <p>{t("data.loading")}</p>}
        {preview && (
          <>
            <p>{t("design.preview_intro")}</p>
            <SqlBlock statements={preview.statements} />
            {!preview.transactional && <Alert tone="warning">{t("acc.not_transactional")}</Alert>}
            {preview.powerful.length > 0 && (
              <Alert tone="warning">
                <p>{t("acc.powerful_warning")}</p>
                <ul className="mt-2 list-disc pl-5">
                  {preview.powerful.map((p, i) => (
                    <li key={i}>
                      {p.kind === "privilege"
                        ? t("acc.powerful.privilege", {
                            name: p.name,
                            object: p.object ? objectText(engine, p.object) : "",
                          })
                        : t(`acc.powerful.${p.kind}`, { name: p.name })}
                    </li>
                  ))}
                </ul>
              </Alert>
            )}
            {preview.confirm_required && (
              <Field
                label={t("acc.confirm_label", { name })}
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
            {t("design.apply")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </div>
    </DialogFrame>
  );
}

type Open = (title: string, change: Change) => void;

function Checkbox({
  label,
  description,
  checked,
  onChange,
  id,
}: {
  label: string;
  description?: string;
  checked: boolean;
  onChange: (v: boolean) => void;
  id: string;
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={checked}
          onChange={(e) => onChange(e.target.checked)}
          aria-describedby={description ? `${id}-desc` : undefined}
        />
        {label}
      </label>
      {description && (
        <p id={`${id}-desc`} className="pl-6 text-sm text-muted">
          {description}
        </p>
      )}
    </div>
  );
}

/** Form fields for a new user or role. */
function CreateDialog({
  engine,
  role,
  open,
  onClose,
}: {
  engine: Engine;
  role: boolean;
  open: Open;
  onClose: () => void;
}) {
  const t = useT();
  const [name, setName] = useState("");
  const [host, setHost] = useState("%");
  const [password, setPassword] = useState("");
  const [attrs, setAttrs] = useState<string[]>(engine === "postgres" ? ["inherit"] : []);
  const [limit, setLimit] = useState("");
  const pgAttrs = ["inherit", "createdb", "createrole", "superuser", "replication", "bypassrls"];
  const mariaAttrs = ["locked", "password_expired"];
  const offered = engine === "postgres" ? pgAttrs : role ? [] : mariaAttrs;
  const title = t(role ? "acc.new_role_title" : "acc.new_user_title");
  const submit = () => {
    const limitNum = limit.trim() === "" ? undefined : Number(limit);
    open(title, {
      account: { name, host: engine === "mariadb" && !role ? host : "" },
      create: {
        role,
        password: password || undefined,
        attributes: attrs,
        connection_limit:
          limitNum === undefined || Number.isNaN(limitNum) ? undefined : Math.trunc(limitNum),
      },
    });
  };
  return (
    <DialogFrame isOpen onOpenChange={(o) => !o && onClose()} title={title}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className="flex flex-col gap-4"
      >
        {role && <p className="text-muted">{t(`acc.role_intro_${engine}`)}</p>}
        <Field label={t("acc.name")} name="name" value={name} onChange={setName} required />
        {engine === "mariadb" && !role && (
          <Field
            label={t("acc.host")}
            description={t("acc.host_hint")}
            name="host"
            value={host}
            onChange={setHost}
            required
          />
        )}
        {!(engine === "mariadb" && role) && (
          <Field
            label={t("acc.password")}
            description={t(
              engine === "mariadb" ? "acc.password_hint_mariadb" : "acc.password_hint",
            )}
            name="password"
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={setPassword}
          />
        )}
        {offered.length > 0 && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1 text-sm font-medium">{t("acc.properties")}</legend>
            {offered.map((a) => (
              <Checkbox
                key={a}
                id={`create-${a}`}
                label={attributeLabel(t, engine, a)}
                description={attributeText(t, engine, a)}
                checked={attrs.includes(a)}
                onChange={(on) => setAttrs((l) => (on ? [...l, a] : l.filter((x) => x !== a)))}
              />
            ))}
          </fieldset>
        )}
        {!(engine === "mariadb" && role) && (
          <Field
            label={t("acc.connection_limit")}
            description={t("acc.connection_limit_hint")}
            name="connection_limit"
            inputMode="numeric"
            value={limit}
            onChange={setLimit}
          />
        )}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" variant="primary">
            {t("design.show_sql")}
          </Button>
          <Button onPress={onClose}>{t("common.cancel")}</Button>
        </div>
      </Form>
    </DialogFrame>
  );
}

function Properties({
  engine,
  account,
  catalog,
  open,
}: {
  engine: Engine;
  account: Account;
  catalog: Catalog;
  open: Open;
}) {
  const t = useT();
  const mariaRole = engine === "mariadb" && account.role;
  const [attrs, setAttrs] = useState<string[]>(account.attributes);
  const [limit, setLimit] = useState(
    account.connection_limit >= 0 ? String(account.connection_limit) : "",
  );
  const [validUntil, setValidUntil] = useState(account.valid_until ?? "");
  if (mariaRole) return null;
  const offered = catalog.attributes.filter(
    // An expired password ends with a new one; it cannot be switched off.
    (a) => !(a.name === "password_expired" && account.attributes.includes(a.name)),
  );
  const changed: Record<string, boolean> = {};
  for (const a of offered) {
    const on = attrs.includes(a.name);
    if (on !== account.attributes.includes(a.name)) changed[a.name] = on;
  }
  const limitValid = /^\s*\d*\s*$/.test(limit);
  const newLimit = limit.trim() === "" ? -1 : Number(limit);
  const validChanged = engine === "postgres" && validUntil !== (account.valid_until ?? "");
  const dirty =
    Object.keys(changed).length > 0 || newLimit !== account.connection_limit || validChanged;
  const submit = () => {
    if (!limitValid || !dirty) return;
    open(t("acc.properties"), {
      account: { name: account.name, host: account.host },
      actions: [
        {
          kind: "set_attributes",
          attributes: changed,
          connection_limit: newLimit !== account.connection_limit ? newLimit : undefined,
          valid_until: validChanged ? validUntil : undefined,
        },
      ],
    });
  };
  return (
    <Section title={t("acc.properties")}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
        className="flex flex-col gap-4"
      >
        <fieldset className="flex flex-col gap-2">
          <legend className="sr-only">{t("acc.properties")}</legend>
          {offered.map((a) => (
            <Checkbox
              key={a.name}
              id={`attr-${a.name}`}
              label={attributeLabel(t, engine, a.name)}
              description={attributeText(t, engine, a.name)}
              checked={attrs.includes(a.name)}
              onChange={(on) =>
                setAttrs((l) => (on ? [...l, a.name] : l.filter((x) => x !== a.name)))
              }
            />
          ))}
        </fieldset>
        <Field
          label={t("acc.connection_limit")}
          description={t("acc.connection_limit_hint")}
          name="connection_limit"
          inputMode="numeric"
          value={limit}
          onChange={setLimit}
          error={limitValid ? undefined : t("acc.connection_limit_invalid")}
        />
        {engine === "postgres" && (
          <Field
            label={t("acc.valid_until")}
            description={t("acc.valid_until_hint")}
            name="valid_until"
            value={validUntil}
            onChange={setValidUntil}
          />
        )}
        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" isDisabled={!limitValid || !dirty}>
            {t("acc.save_properties")}
          </Button>
          {!dirty && <span className="text-sm text-muted">{t("acc.nothing_changed")}</span>}
        </div>
      </Form>
    </Section>
  );
}

function Password({ engine, account, open }: { engine: Engine; account: Account; open: Open }) {
  const t = useT();
  const [password, setPassword] = useState("");
  if (engine === "mariadb" && account.role) return null;
  return (
    <Section title={t("acc.password")}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          open(t("acc.set_password"), {
            account: { name: account.name, host: account.host },
            actions: [{ kind: "set_password", password }],
          });
        }}
        className="flex flex-col gap-4"
      >
        <Field
          label={t("acc.password_new")}
          description={t(engine === "mariadb" ? "acc.password_hint_mariadb" : "acc.password_hint")}
          name="new-password"
          type="password"
          autoComplete="new-password"
          value={password}
          onChange={setPassword}
          required
        />
        <div>
          <Button type="submit">{t("acc.set_password")}</Button>
        </div>
      </Form>
    </Section>
  );
}

function Memberships({
  engine,
  account,
  accounts,
  open,
}: {
  engine: Engine;
  account: Account;
  accounts: Account[];
  open: Open;
}) {
  const t = useT();
  const target = { name: account.name, host: account.host };
  const candidates = accounts.filter(
    (a) =>
      !sameAccount(a, account) &&
      !account.member_of.some((m) => m.role === a.name) &&
      (engine === "postgres" || a.role),
  );
  const [role, setRole] = useState("");
  const [admin, setAdmin] = useState(false);
  const chosen = role || candidates[0]?.name || "";
  const [defaultRole, setDefaultRole] = useState(account.default_role ?? "");
  const members = accounts.filter((a) => a.member_of.some((m) => m.role === account.name));
  return (
    <Section title={t("acc.memberships")} description={t("acc.memberships_intro")}>
      {account.member_of.length === 0 ? (
        <p className="mb-4 text-muted">{t("acc.no_memberships")}</p>
      ) : (
        <ul className="mb-4 flex flex-col gap-2">
          {account.member_of.map((m) => (
            <li key={m.role} className="flex flex-wrap items-center gap-2">
              <Code>{m.role}</Code>
              {m.admin_option && <Badge>{t("acc.admin_option")}</Badge>}
              <Button
                className="ml-auto"
                onPress={() =>
                  open(t("acc.remove_membership"), {
                    account: target,
                    actions: [{ kind: "revoke_role", role: m.role }],
                  })
                }
              >
                {t("acc.remove_membership")}
              </Button>
              {m.admin_option && (
                <Button
                  onPress={() =>
                    open(t("acc.remove_admin_option"), {
                      account: target,
                      actions: [{ kind: "revoke_role", role: m.role, admin_option: true }],
                    })
                  }
                >
                  {t("acc.remove_admin_option")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {candidates.length > 0 && (
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            open(t("acc.add_membership"), {
              account: target,
              actions: [{ kind: "grant_role", role: chosen, admin_option: admin }],
            });
          }}
          className="flex flex-col gap-3"
        >
          <SelectField
            id="membership-role"
            label={t("acc.role")}
            value={chosen}
            onChange={setRole}
            options={candidates.map((a) => ({ value: a.name, label: a.name }))}
          />
          <Checkbox
            id="membership-admin"
            label={t("acc.admin_option")}
            description={t("acc.admin_option_hint")}
            checked={admin}
            onChange={setAdmin}
          />
          <div>
            <Button type="submit">{t("acc.add_membership")}</Button>
          </div>
        </Form>
      )}
      {engine === "mariadb" && !account.role && (
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            open(t("acc.set_default_role"), {
              account: target,
              actions: [{ kind: "set_default_role", role: defaultRole }],
            });
          }}
          className="mt-6 flex flex-col gap-3"
        >
          <SelectField
            id="default-role"
            label={t("acc.default_role")}
            description={t("acc.default_role_hint")}
            value={defaultRole}
            onChange={setDefaultRole}
            options={[
              { value: "", label: t("acc.no_default_role") },
              ...account.member_of.map((m) => ({ value: m.role, label: m.role })),
            ]}
          />
          <div>
            <Button type="submit">{t("acc.set_default_role")}</Button>
          </div>
        </Form>
      )}
      {account.role && (
        <div className="mt-6">
          <h3 className="font-semibold">{t("acc.members")}</h3>
          <p className="mb-2 text-muted">{t("acc.members_intro")}</p>
          {members.length === 0 ? (
            <p className="text-muted">{t("acc.no_members")}</p>
          ) : (
            <ul className="flex flex-wrap gap-2">
              {members.map((a) => (
                <li key={accountLabel(a)}>
                  <Code>{accountLabel(a)}</Code>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </Section>
  );
}

function GrantForm({
  engine,
  account,
  catalog,
  database,
  open,
}: {
  engine: Engine;
  account: Account;
  catalog: Catalog;
  database: string;
  open: Open;
}) {
  const t = useT();
  const kinds = Object.keys(catalog.objects);
  const order = [
    "global",
    "database",
    "schema",
    "all_tables",
    "table",
    "all_sequences",
    "sequence",
    "default_tables",
    "default_sequences",
    "default_functions",
    "default_types",
    "default_schemas",
  ];
  kinds.sort((a, b) => order.indexOf(a) - order.indexOf(b));
  const [kind, setKind] = useState(kinds[0] ?? "database");
  const [db, setDb] = useState(engine === "postgres" ? database : "");
  const [schema, setSchema] = useState("public");
  const [name, setName] = useState("");
  const [privs, setPrivs] = useState<string[]>([]);
  const [grantOption, setGrantOption] = useState(false);
  const offered = catalog.objects[kind] ?? [];
  const needsDb = kind === "database" || (engine === "mariadb" && kind === "table");
  const needsSchema = engine === "postgres" && kind !== "database" && kind !== "default_schemas";
  const needsName = kind === "table" || kind === "sequence";
  const defaults = isDefault(kind);
  const [owner, setOwner] = useState("");
  const submit = () => {
    const object: ObjectRef = { kind: kind as ObjectRef["kind"] };
    if (needsDb) object.database = db;
    if (needsSchema && (!defaults || schema !== "")) object.schema = schema;
    if (needsName) object.name = name;
    if (defaults) object.name = owner;
    open(t("acc.grant"), {
      account: { name: account.name, host: account.host },
      actions: [{ kind: "grant", privileges: privs, object, grant_option: grantOption }],
    });
  };
  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
      className="mt-6 flex flex-col gap-4 border-t border-line pt-4"
    >
      <h3 className="font-semibold">{t("acc.grant")}</h3>
      <SelectField
        id="grant-kind"
        label={t("acc.object_kind")}
        value={kind}
        onChange={(k) => {
          setKind(k);
          setPrivs([]);
        }}
        description={
          kind === "all_tables" || kind === "all_sequences"
            ? t("acc.obj.all_tables_hint")
            : defaults
              ? t("acc.obj.default_hint")
              : undefined
        }
        options={kinds.map((k) => ({
          value: k,
          label: known(`acc.obj.${k}`) ? t(`acc.obj.${k}` as MessageId) : k,
        }))}
      />
      {needsDb && (
        <Field
          label={t("acc.object_database")}
          description={engine === "mariadb" ? t("acc.object_database_hint_mariadb") : undefined}
          name="grant-database"
          value={db}
          onChange={setDb}
          required
        />
      )}
      {defaults && (
        <Field
          label={t("acc.object_owner")}
          description={t("acc.object_owner_hint")}
          name="grant-owner"
          value={owner}
          onChange={setOwner}
          required
        />
      )}
      {needsSchema && (
        <Field
          label={defaults ? t("acc.object_schema_optional") : t("acc.object_schema")}
          name="grant-schema"
          value={schema}
          onChange={setSchema}
          required={!defaults}
        />
      )}
      {needsName && (
        <Field
          label={t("acc.object_name")}
          name="grant-name"
          value={name}
          onChange={setName}
          required
        />
      )}
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-sm font-medium">{t("acc.choose_privileges")}</legend>
        {offered.map((p) => (
          <Checkbox
            key={p.name}
            id={`grant-${kind}-${p.name.replaceAll(" ", "-")}`}
            label={p.powerful ? `${p.name} (${t("acc.powerful")})` : p.name}
            description={privilegeText(t, engine, kind, p.name)}
            checked={privs.includes(p.name)}
            onChange={(on) =>
              setPrivs((l) => (on ? [...l, p.name] : l.filter((x) => x !== p.name)))
            }
          />
        ))}
      </fieldset>
      <Checkbox
        id="grant-option"
        label={t("acc.grant_option")}
        description={t(
          engine === "mariadb" ? "acc.grant_option_hint_mariadb" : "acc.grant_option_hint",
        )}
        checked={grantOption}
        onChange={setGrantOption}
      />
      <div>
        <Button type="submit" variant="primary" isDisabled={privs.length === 0}>
          {t("acc.grant")}
        </Button>
      </div>
    </Form>
  );
}

function Privileges({
  connection,
  engine,
  account,
  catalog,
  database,
  open,
}: {
  connection: string;
  engine: Engine;
  account: Account;
  catalog: Catalog;
  database: string;
  open: Open;
}) {
  const t = useT();
  // The parent remounts this list after every change, which loads it again.
  const fetchGrants = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/accounts/grants", {
          params: {
            path: { id: connection },
            query: {
              name: account.name,
              host: account.host || undefined,
              database: database || undefined,
            },
          },
        }),
      ),
    [connection, account.name, account.host, database],
  );
  const { data, error } = useLoad(fetchGrants);
  const target = { name: account.name, host: account.host };
  const revoke = (g: Grant, grantOption: boolean) =>
    open(grantOption ? t("acc.revoke_grant_option") : t("acc.revoke"), {
      account: target,
      actions: [
        {
          kind: "revoke",
          // MariaDB takes the grant option back for the whole object.
          privileges: grantOption && engine === "mariadb" ? [] : [g.privilege],
          object: g.object,
          grant_option: grantOption,
        },
      ],
    });
  return (
    <Section title={t("acc.privileges")} description={t(`acc.privileges_intro_${engine}`)}>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && data.grants.length === 0 && <p className="text-muted">{t("acc.no_privileges")}</p>}
      {data && data.truncated && (
        <Alert tone="warning">{t("acc.truncated", { count: data.grants.length })}</Alert>
      )}
      {data && data.grants.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="py-2 pr-3">
                  {t("acc.object")}
                </th>
                <th scope="col" className="py-2 pr-3">
                  {t("acc.privilege")}
                </th>
                <th scope="col" className="py-2 pr-3">
                  {t("acc.explanation")}
                </th>
                <th scope="col" className="py-2 pr-3">
                  {t("acc.grant_option")}
                </th>
                <th scope="col" className="py-2">
                  {t("common.actions")}
                </th>
              </tr>
            </thead>
            <tbody>
              {data.grants.map((g, i) => (
                <tr key={i} className="border-b border-line align-top">
                  <td className="py-2 pr-3">
                    <Code>{objectText(engine, g.object)}</Code>
                  </td>
                  <td className="py-2 pr-3">
                    <span className="font-mono">{g.privilege}</span>{" "}
                    {data.powerful[i] && <Badge tone="warning">{t("acc.powerful")}</Badge>}
                  </td>
                  <td className="py-2 pr-3 text-muted">
                    {privilegeText(t, engine, g.object.kind, g.privilege)}
                  </td>
                  <td className="py-2 pr-3">
                    {g.grant_option ? t("structure.yes") : t("structure.no")}
                  </td>
                  <td className="py-2">
                    <div className="flex flex-wrap gap-2">
                      {/* MariaDB's USAGE on *.* only means "no privileges"; other
                          default privileges than the offered kinds cannot be
                          revoked here. */}
                      {!account.system &&
                        !(g.object.kind === "global" && g.privilege === "USAGE") &&
                        g.object.kind !== "default_other" && (
                          <Button onPress={() => revoke(g, false)}>
                            {t("acc.revoke")}
                            <span className="sr-only">
                              {" "}
                              {g.privilege} {objectText(engine, g.object)}
                            </span>
                          </Button>
                        )}
                      {!account.system && g.grant_option && (
                        <Button onPress={() => revoke(g, true)}>
                          {t("acc.revoke_grant_option")}
                          <span className="sr-only">
                            {" "}
                            {g.privilege} {objectText(engine, g.object)}
                          </span>
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {!account.system && (
        <GrantForm
          engine={engine}
          account={account}
          catalog={catalog}
          database={database}
          open={open}
        />
      )}
    </Section>
  );
}

const param = (search: string, key: string) => new URLSearchParams(search).get(key);

export function AccountsPage() {
  const t = useT();
  const { search } = useLocation();
  const navigate = useNavigate();
  const connId = param(search, "c") ?? "";
  const chosenDb = param(search, "d") ?? "";
  const selectedName = param(search, "a");
  const selectedHost = param(search, "h") ?? "";
  const [version, setVersion] = useState(0);
  const [pending, setPending] = useState<{ title: string; change: Change } | null>(null);
  const [creating, setCreating] = useState<"user" | "role" | null>(null);
  const [saved, setSaved] = useState(false);

  const fetchConn = useCallback(
    () => call(api.GET("/connections/{id}", { params: { path: { id: connId } } })),
    [connId],
  );
  const { data: conn, error: connError } = useLoad(fetchConn);
  const fetchAccounts = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/accounts", {
          params: { path: { id: connId }, query: { database: chosenDb || undefined } },
        }),
      ),
    [connId, chosenDb],
  );
  const { data, error, reload } = useLoad(fetchAccounts);
  const engine: Engine = conn?.engine === "mariadb" ? "mariadb" : "postgres";
  const fetchDatabases = useCallback(
    () =>
      engine === "postgres" && connId
        ? call(api.GET("/connections/{id}/databases", { params: { path: { id: connId } } }))
        : Promise.resolve(null),
    [engine, connId],
  );
  const { data: dbs } = useLoad(fetchDatabases);

  const go = (patch: Record<string, string | null>) => {
    const p = new URLSearchParams(search);
    for (const [k, v] of Object.entries(patch)) {
      if (v === null) p.delete(k);
      else p.set(k, v);
    }
    void navigate(`/accounts?${p.toString()}`, { replace: true });
  };
  const open: Open = (title, change) => {
    setSaved(false);
    setPending({ title, change });
  };

  if (!connId) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const database = data?.database ?? chosenDb;
  const selected = selectedName === null ? null : { name: selectedName, host: selectedHost };
  const account =
    selected && data ? data.accounts.find((a) => sameAccount(a, selected)) : undefined;

  return (
    <>
      <PageHeader
        title={t("acc.title")}
        description={t("acc.intro", { connection: conn?.name ?? "…" })}
        actions={
          data && (
            <>
              <Button onPress={() => setCreating("user")}>{t("acc.new_user")}</Button>
              <Button onPress={() => setCreating("role")}>{t("acc.new_role")}</Button>
            </>
          )
        }
      />
      {connError !== null && <Alert>{errorText(t, connError)}</Alert>}
      {error !== null && (
        <Alert>
          {errorText(t, error)}
          {error instanceof ApiError && error.code === "database_error" && ` ${error.message}`}
        </Alert>
      )}
      <Status>{saved ? t("acc.saved") : null}</Status>
      {engine === "postgres" && dbs && (
        <div className="mb-6 max-w-md">
          <SelectField
            id="accounts-database"
            label={t("acc.database")}
            description={t("acc.database_hint")}
            value={database}
            onChange={(d) => go({ d })}
            options={dbs.databases.map((d) => ({ value: d.name, label: d.name }))}
          />
        </div>
      )}
      {data && (
        <div className="grid gap-6 lg:grid-cols-[minmax(14rem,20rem)_1fr]">
          <Section title={t("acc.list")}>
            {data.accounts.length === 0 ? (
              <p className="text-muted">{t("acc.none")}</p>
            ) : (
              <ul className="flex flex-col gap-1">
                {data.accounts.map((a) => {
                  const current = selected !== null && sameAccount(a, selected);
                  return (
                    <li key={accountLabel(a)}>
                      <Button
                        variant={current ? "primary" : "quiet"}
                        className="w-full !justify-start text-left"
                        aria-current={current ? "true" : undefined}
                        onPress={() => go({ a: a.name, h: a.host || null })}
                      >
                        <span className="min-w-0 flex-1 truncate font-mono" title={accountLabel(a)}>
                          {accountLabel(a)}
                        </span>
                        <span className="shrink-0 text-xs">
                          {a.role ? t("acc.kind_role") : t("acc.kind_user")}
                          {a.system && ` · ${t("acc.system")}`}
                          {a.current && ` · ${t("acc.current")}`}
                        </span>
                      </Button>
                    </li>
                  );
                })}
              </ul>
            )}
          </Section>
          <div>
            {!account ? (
              <EmptyState title={t("acc.select_hint")} />
            ) : (
              <div key={`${JSON.stringify(account)}:${version}`}>
                <h2 className="mb-4 text-xl font-semibold">
                  <span className="font-mono">{accountLabel(account)}</span>{" "}
                  <Badge>{account.role ? t("acc.kind_role") : t("acc.kind_user")}</Badge>
                </h2>
                {account.system && (
                  <div className="mb-4">
                    <Alert tone="warning">{t("acc.system_note")}</Alert>
                  </div>
                )}
                {account.current && (
                  <div className="mb-4">
                    <Alert tone="warning">{t("acc.current_note")}</Alert>
                  </div>
                )}
                {!account.system && (
                  <>
                    <Properties
                      engine={engine}
                      account={account}
                      catalog={data.catalog}
                      open={open}
                    />
                    <Password engine={engine} account={account} open={open} />
                    <Memberships
                      engine={engine}
                      account={account}
                      accounts={data.accounts}
                      open={open}
                    />
                  </>
                )}
                <Privileges
                  connection={connId}
                  engine={engine}
                  account={account}
                  catalog={data.catalog}
                  database={database}
                  open={open}
                />
                {!account.system && (
                  <Section
                    title={t("acc.drop")}
                    description={t(
                      engine === "postgres" ? "acc.drop_intro_postgres" : "acc.drop_intro",
                    )}
                  >
                    <Button
                      variant="danger"
                      onPress={() =>
                        open(t("acc.drop"), {
                          account: { name: account.name, host: account.host },
                          drop: true,
                        })
                      }
                    >
                      {t("acc.drop")}
                    </Button>
                  </Section>
                )}
              </div>
            )}
          </div>
        </div>
      )}
      {creating && (
        <CreateDialog
          engine={engine}
          role={creating === "role"}
          open={(title, change) => {
            setCreating(null);
            open(title, change);
          }}
          onClose={() => setCreating(null)}
        />
      )}
      {pending && (
        <ChangeDialog
          connection={connId}
          database={database}
          engine={engine}
          pending={pending}
          onClose={() => setPending(null)}
          onApplied={() => {
            const ch = pending.change;
            setPending(null);
            setSaved(true);
            reload();
            // A dropped account is no longer shown, so its privileges are not
            // loaded again; every other change reloads the details.
            if (ch.drop) go({ a: null, h: null });
            else {
              setVersion((v) => v + 1);
              if (ch.create) go({ a: ch.account.name, h: ch.account.host || null });
            }
          }}
        />
      )}
    </>
  );
}
