// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useState } from "react";
import { Form } from "react-aria-components";
import {
  api,
  call,
  type Assignment,
  type Connection,
  type Role,
  type RoleInput,
  type User,
} from "../api/client";
import { useGuard } from "../components/Reauth";
import {
  Alert,
  Badge,
  Button,
  Code,
  DialogFrame,
  Field,
  PageHeader,
  SelectField,
  Status,
} from "../components/ui";
import { useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { useLoad } from "../lib/useLoad";
import { useSession } from "../session";

const allRoles: Role[] = ["owner", "admin", "developer", "editor", "viewer", "auditor"];
const instanceRoles: Role[] = ["owner", "admin", "auditor"];

function RoleLabel({ a, connections }: { a: Assignment | RoleInput; connections: Connection[] }) {
  const t = useT();
  const conn = connections.find((c) => c.id === a.connection_id);
  let scope = t("roles.scope_all");
  if (a.connection_id) {
    scope = conn?.name ?? a.connection_id;
    if (a.database) scope += ` / ${a.database}`;
    if (a.schema) scope += ` / ${a.schema}`;
  }
  return (
    <span>
      {t(`role.${a.role}` as "role.viewer")}
      {!instanceRoles.includes(a.role) && <span className="text-muted"> · {scope}</span>}
      {"source" in a && a.source === "oidc" && (
        <span className="text-muted"> · {t("roles.from_oidc")}</span>
      )}
    </span>
  );
}

function RolesEditor({
  value,
  onChange,
  connections,
  canGrantOwner,
}: {
  value: RoleInput[];
  onChange: (v: RoleInput[]) => void;
  connections: Connection[];
  canGrantOwner: boolean;
}) {
  const t = useT();
  const update = (i: number, patch: Partial<RoleInput>) =>
    onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const roles = allRoles.filter((r) => r !== "owner" || canGrantOwner);
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-1 text-sm font-medium">{t("roles.title")}</legend>
      <p className="text-sm text-muted">{t("roles.hint")}</p>
      {value.map((r, i) => {
        const scoped = !instanceRoles.includes(r.role);
        return (
          <div key={i} className="flex flex-col gap-2 rounded-md border border-line p-3">
            <SelectField
              id={`role-${i}`}
              label={t("roles.role")}
              description={t(`role.${r.role}_hint` as "role.viewer_hint")}
              value={r.role}
              onChange={(v) =>
                update(i, {
                  role: v as Role,
                  ...(instanceRoles.includes(v as Role)
                    ? { connection_id: "", database: "", schema: "" }
                    : {}),
                })
              }
              options={roles.map((x) => ({ value: x, label: t(`role.${x}` as "role.viewer") }))}
            />
            {scoped && (
              <SelectField
                id={`scope-${i}`}
                label={t("roles.scope")}
                value={r.connection_id ?? ""}
                onChange={(v) => update(i, { connection_id: v, database: "", schema: "" })}
                options={[
                  { value: "", label: t("roles.scope_all") },
                  ...connections.map((c) => ({ value: c.id, label: c.name })),
                ]}
              />
            )}
            {scoped && r.connection_id && (
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                <Field
                  label={t("roles.database")}
                  description={t("roles.optional")}
                  name={`db-${i}`}
                  value={r.database ?? ""}
                  onChange={(v) => update(i, { database: v, ...(v ? {} : { schema: "" }) })}
                />
                {r.database && (
                  <Field
                    label={t("roles.schema")}
                    description={t("roles.optional")}
                    name={`schema-${i}`}
                    value={r.schema ?? ""}
                    onChange={(v) => update(i, { schema: v })}
                  />
                )}
              </div>
            )}
            <div>
              <Button variant="quiet" onPress={() => onChange(value.filter((_, j) => j !== i))}>
                {t("roles.remove")}
              </Button>
            </div>
          </div>
        );
      })}
      <div>
        <Button onPress={() => onChange([...value, { role: "viewer" }])}>{t("roles.add")}</Button>
      </div>
    </fieldset>
  );
}

function clean(roles: RoleInput[]): RoleInput[] {
  return roles.map((r) => {
    const out: RoleInput = { role: r.role };
    if (r.connection_id) out.connection_id = r.connection_id;
    if (r.connection_id && r.database) out.database = r.database.trim();
    if (r.connection_id && r.database && r.schema) out.schema = r.schema.trim();
    return out;
  });
}

function InviteLink({ url, expires }: { url: string; expires: string }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <p>{t("users.invite_intro")}</p>
      <Code>{url}</Code>
      <p className="text-sm text-muted">{t("users.invite_expires", { date: new Date(expires) })}</p>
      <div>
        <Button onPress={() => void navigator.clipboard?.writeText(url)}>{t("common.copy")}</Button>
      </div>
    </div>
  );
}

type Dialog =
  | { kind: "none" }
  | { kind: "create" }
  | { kind: "roles"; user: User }
  | { kind: "invite"; url: string; expires: string }
  | { kind: "delete"; user: User };

export function UsersPage() {
  const t = useT();
  const { session } = useSession();
  const guard = useGuard();
  const [dialog, setDialog] = useState<Dialog>({ kind: "none" });
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const isOwner = session.user?.roles.some((r) => r.role === "owner") ?? false;

  const fetchAll = useCallback(
    () => Promise.all([call(api.GET("/users")), call(api.GET("/connections"))]),
    [],
  );
  const { data, error: loadError, reload: load } = useLoad(fetchAll);
  const users = data?.[0] ?? null;
  const connections = data?.[1] ?? [];

  const act = async (fn: () => Promise<unknown>, message: string) => {
    setError("");
    setNotice("");
    try {
      await guard(fn);
      setNotice(message);
      load();
    } catch (e) {
      setError(errorText(t, e));
    }
  };

  const close = () => setDialog({ kind: "none" });

  return (
    <>
      <PageHeader
        title={t("users.title")}
        description={t("users.intro")}
        actions={
          <Button variant="primary" onPress={() => setDialog({ kind: "create" })}>
            {t("users.add")}
          </Button>
        }
      />
      <Status>{notice}</Status>
      {error && <Alert>{error}</Alert>}
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      {users && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left">
            <caption className="sr-only">{t("users.title")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="p-2">
                  {t("user.username")}
                </th>
                <th scope="col" className="p-2">
                  {t("roles.title")}
                </th>
                <th scope="col" className="p-2">
                  {t("users.sign_in")}
                </th>
                <th scope="col" className="p-2">
                  {t("common.actions")}
                </th>
              </tr>
            </thead>
            <tbody>
              {users.map((u) => {
                const self = u.id === session.user?.id;
                return (
                  <tr key={u.id} className="border-b border-line align-top">
                    <th scope="row" className="p-2 font-medium">
                      <span className="block break-all">{u.username}</span>
                      <span className="block text-sm font-normal text-muted">{u.display_name}</span>
                      {u.disabled && <Badge tone="warning">{t("users.disabled")}</Badge>}
                    </th>
                    <td className="p-2">
                      {u.roles.length === 0 ? (
                        <span className="text-muted">{t("roles.none")}</span>
                      ) : (
                        <ul>
                          {u.roles.map((r) => (
                            <li key={r.id}>
                              <RoleLabel a={r} connections={connections} />
                            </li>
                          ))}
                        </ul>
                      )}
                    </td>
                    <td className="p-2 text-sm">
                      <ul>
                        {u.oidc && <li>{t("users.via_oidc")}</li>}
                        {u.has_password && <li>{t("users.via_password")}</li>}
                        {u.passkeys > 0 && <li>{t("users.passkeys", { count: u.passkeys })}</li>}
                        {u.has_totp && <li>{t("users.via_totp")}</li>}
                      </ul>
                    </td>
                    <td className="p-2">
                      <div className="flex flex-wrap gap-2">
                        <Button
                          onPress={() => setDialog({ kind: "roles", user: u })}
                          aria-label={t("users.roles_named", { name: u.username })}
                        >
                          {t("users.roles")}
                        </Button>
                        {!self && (
                          <Button
                            onPress={() =>
                              act(
                                () =>
                                  call(
                                    api.PATCH("/users/{id}", {
                                      params: { path: { id: u.id } },
                                      body: { disabled: !u.disabled },
                                    }),
                                  ),
                                u.disabled ? t("users.enabled_done") : t("users.disabled_done"),
                              )
                            }
                            aria-label={
                              u.disabled
                                ? t("users.enable_named", { name: u.username })
                                : t("users.disable_named", { name: u.username })
                            }
                          >
                            {u.disabled ? t("users.enable") : t("users.disable")}
                          </Button>
                        )}
                        {!u.oidc && (
                          <Button
                            onPress={async () => {
                              setError("");
                              try {
                                const inv = await guard(() =>
                                  call(
                                    api.POST("/users/{id}/invite", {
                                      params: { path: { id: u.id } },
                                    }),
                                  ),
                                );
                                setDialog({
                                  kind: "invite",
                                  url: inv.invite_url,
                                  expires: inv.expires_at,
                                });
                              } catch (e) {
                                setError(errorText(t, e));
                              }
                            }}
                            aria-label={t("users.invite_named", { name: u.username })}
                          >
                            {t("users.invite")}
                          </Button>
                        )}
                        {!self && (u.passkeys > 0 || u.has_totp) && (
                          <Button
                            onPress={() =>
                              act(
                                () =>
                                  call(
                                    api.POST("/users/{id}/reset-second-factor", {
                                      params: { path: { id: u.id } },
                                    }),
                                  ),
                                t("users.reset_done"),
                              )
                            }
                            aria-label={t("users.reset_named", { name: u.username })}
                          >
                            {t("users.reset")}
                          </Button>
                        )}
                        {!self && (
                          <Button
                            variant="danger"
                            onPress={() => setDialog({ kind: "delete", user: u })}
                            aria-label={t("users.delete_named", { name: u.username })}
                          >
                            {t("users.delete")}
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

      <DialogFrame
        isOpen={dialog.kind === "create"}
        onOpenChange={(o) => !o && close()}
        title={t("users.add")}
      >
        {dialog.kind === "create" && (
          <CreateUser
            connections={connections}
            canGrantOwner={isOwner}
            onCancel={close}
            onCreated={(url, expires) => {
              setDialog({ kind: "invite", url, expires });
              load();
            }}
          />
        )}
      </DialogFrame>
      <DialogFrame
        isOpen={dialog.kind === "roles"}
        onOpenChange={(o) => !o && close()}
        title={dialog.kind === "roles" ? t("users.roles_for", { name: dialog.user.username }) : ""}
      >
        {dialog.kind === "roles" && (
          <EditRoles
            user={dialog.user}
            connections={connections}
            canGrantOwner={isOwner}
            onCancel={close}
            onSaved={() => {
              close();
              setNotice(t("users.roles_saved"));
              load();
            }}
          />
        )}
      </DialogFrame>
      <DialogFrame
        isOpen={dialog.kind === "invite"}
        onOpenChange={(o) => !o && close()}
        title={t("users.invite_title")}
      >
        {dialog.kind === "invite" && (
          <>
            <InviteLink url={dialog.url} expires={dialog.expires} />
            <div className="mt-4 flex justify-end">
              <Button variant="primary" onPress={close}>
                {t("common.done")}
              </Button>
            </div>
          </>
        )}
      </DialogFrame>
      <DialogFrame
        isOpen={dialog.kind === "delete"}
        onOpenChange={(o) => !o && close()}
        title={t("users.delete_title")}
      >
        {dialog.kind === "delete" && (
          <div className="flex flex-col gap-4">
            <p>{t("users.delete_consequence", { name: dialog.user.username })}</p>
            <div className="flex justify-end gap-2">
              <Button variant="quiet" onPress={close}>
                {t("common.cancel")}
              </Button>
              <Button
                variant="danger"
                onPress={() => {
                  const id = dialog.user.id;
                  close();
                  void act(
                    () => call(api.DELETE("/users/{id}", { params: { path: { id } } })),
                    t("users.deleted"),
                  );
                }}
              >
                {t("users.delete")}
              </Button>
            </div>
          </div>
        )}
      </DialogFrame>
    </>
  );
}

function CreateUser({
  connections,
  canGrantOwner,
  onCancel,
  onCreated,
}: {
  connections: Connection[];
  canGrantOwner: boolean;
  onCancel: () => void;
  onCreated: (url: string, expires: string) => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [f, setF] = useState({ username: "", display_name: "", email: "" });
  const [roles, setRoles] = useState<RoleInput[]>([{ role: "viewer" }]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const set = (k: keyof typeof f) => (v: string) => setF((s) => ({ ...s, [k]: v }));
  const save = async () => {
    setErrors({});
    setError("");
    try {
      const res = await guard(() =>
        call(api.POST("/users", { body: { ...f, roles: clean(roles) } })),
      );
      onCreated(res.invite_url, res.expires_at);
    } catch (e) {
      const fe = fieldErrors(t, e);
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errorText(t, e));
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
        label={t("user.username")}
        description={t("user.username_hint")}
        name="new-username"
        value={f.username}
        onChange={set("username")}
        error={errors.username}
        required
      />
      <Field
        label={t("user.display_name")}
        name="new-display-name"
        value={f.display_name}
        onChange={set("display_name")}
        error={errors.display_name}
        required
      />
      <Field
        label={t("user.email")}
        name="new-email"
        type="email"
        value={f.email}
        onChange={set("email")}
        error={errors.email}
      />
      <RolesEditor
        value={roles}
        onChange={setRoles}
        connections={connections}
        canGrantOwner={canGrantOwner}
      />
      {errors.roles && <Alert>{errors.roles}</Alert>}
      <div className="flex justify-end gap-2">
        <Button variant="quiet" onPress={onCancel}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" variant="primary">
          {t("users.create")}
        </Button>
      </div>
    </Form>
  );
}

function EditRoles({
  user,
  connections,
  canGrantOwner,
  onCancel,
  onSaved,
}: {
  user: User;
  connections: Connection[];
  canGrantOwner: boolean;
  onCancel: () => void;
  onSaved: () => void;
}) {
  const t = useT();
  const guard = useGuard();
  const [roles, setRoles] = useState<RoleInput[]>(() =>
    user.roles
      .filter((r) => r.source === "local")
      .map((r) => ({
        role: r.role,
        connection_id: r.connection_id ?? "",
        database: r.database ?? "",
        schema: r.schema ?? "",
      })),
  );
  const oidcRoles = user.roles.filter((r) => r.source === "oidc");
  const [error, setError] = useState("");
  const save = async () => {
    setError("");
    try {
      await guard(() =>
        call(
          api.PUT("/users/{id}/roles", {
            params: { path: { id: user.id } },
            body: { roles: clean(roles) },
          }),
        ),
      );
      onSaved();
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
      {error && <Alert>{error}</Alert>}
      {oidcRoles.length > 0 && (
        <div>
          <p className="text-sm font-medium">{t("roles.from_oidc_title")}</p>
          <ul className="text-sm">
            {oidcRoles.map((r) => (
              <li key={r.id}>
                <RoleLabel a={r} connections={connections} />
              </li>
            ))}
          </ul>
        </div>
      )}
      <RolesEditor
        value={roles}
        onChange={setRoles}
        connections={connections}
        canGrantOwner={canGrantOwner}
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
