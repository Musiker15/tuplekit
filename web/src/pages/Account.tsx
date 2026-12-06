// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useState } from "react";
import { Form } from "react-aria-components";
import { api, call, type Schemas } from "../api/client";
import { useGuard } from "../components/Reauth";
import { AddPasskey, RecoveryCodes, SetupTOTP } from "../components/SecondFactor";
import {
  Alert,
  Badge,
  Button,
  Field,
  PageHeader,
  Section,
  SelectField,
  Status,
} from "../components/ui";
import { useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { useLoad } from "../lib/useLoad";
import { applyTheme, storedTheme, type Theme, themes } from "../lib/theme";
import { useSession } from "../session";

function Profile() {
  const t = useT();
  const { session, reload, locale } = useSession();
  const user = session.user;
  const [name, setName] = useState(user?.display_name ?? "");
  const [email, setEmail] = useState(user?.email ?? "");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [notice, setNotice] = useState("");
  const [theme, setTheme] = useState<Theme>(storedTheme());
  const save = async () => {
    setErrors({});
    setNotice("");
    try {
      await call(
        api.PATCH("/account", {
          body: { display_name: name, email, locale: user?.locale ? locale : "" },
        }),
      );
      await reload();
      setNotice(t("account.saved"));
    } catch (e) {
      const fe = fieldErrors(t, e);
      setErrors(Object.keys(fe).length ? fe : { display_name: errorText(t, e) });
    }
  };
  return (
    <Section title={t("account.profile")}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
        className="flex max-w-md flex-col gap-4"
      >
        <Status>{notice}</Status>
        <p>
          {t("user.username")}: <strong className="break-all">{user?.username}</strong>
        </p>
        <Field
          label={t("user.display_name")}
          name="display_name"
          value={name}
          onChange={setName}
          error={errors.display_name}
          required
          autoComplete="name"
        />
        <Field
          label={t("user.email")}
          name="email"
          type="email"
          value={email}
          onChange={setEmail}
          error={errors.email}
          autoComplete="email"
        />
        <SelectField
          id="theme"
          label={t("account.theme")}
          description={t("account.theme_hint")}
          value={theme}
          onChange={(v) => {
            setTheme(v as Theme);
            applyTheme(v as Theme);
          }}
          options={themes.map((x) => ({ value: x, label: t(`theme.${x}`) }))}
        />
        <div>
          <Button type="submit" variant="primary">
            {t("common.save")}
          </Button>
        </div>
      </Form>
    </Section>
  );
}

function Password() {
  const t = useT();
  const { session } = useSession();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [notice, setNotice] = useState("");
  if (session.user?.oidc) {
    return (
      <Section title={t("password.title")}>
        <p className="text-muted">{t("password.oidc")}</p>
      </Section>
    );
  }
  const save = async () => {
    setErrors({});
    setNotice("");
    if (next !== confirm) {
      setErrors({ confirm: t("password.mismatch") });
      return;
    }
    try {
      await call(
        api.POST("/account/password", { body: { current_password: current, new_password: next } }),
      );
      setCurrent("");
      setNext("");
      setConfirm("");
      setNotice(t("password.changed"));
    } catch (e) {
      const fe = fieldErrors(t, e);
      setErrors(Object.keys(fe).length ? fe : { current_password: errorText(t, e) });
    }
  };
  return (
    <Section title={t("password.title")} description={t("password.change_intro")}>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
        className="flex max-w-md flex-col gap-4"
      >
        <Status>{notice}</Status>
        {session.user?.has_password && (
          <Field
            label={t("password.current")}
            name="current_password"
            type="password"
            value={current}
            onChange={setCurrent}
            error={errors.current_password}
            required
            autoComplete="current-password"
          />
        )}
        <Field
          label={t("password.new")}
          description={t("password.hint", { min: 12 })}
          name="new_password"
          type="password"
          value={next}
          onChange={setNext}
          error={errors.new_password}
          required
          autoComplete="new-password"
        />
        <Field
          label={t("password.confirm")}
          name="confirm_password"
          type="password"
          value={confirm}
          onChange={setConfirm}
          error={errors.confirm}
          required
          autoComplete="new-password"
        />
        <div>
          <Button type="submit" variant="primary">
            {t("password.change")}
          </Button>
        </div>
      </Form>
    </Section>
  );
}

function Passkeys() {
  const t = useT();
  const { reload } = useSession();
  const guard = useGuard();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const fetchList = useCallback(() => call(api.GET("/account/passkeys")), []);
  const { data, error: loadError, reload: load } = useLoad(fetchList);
  const list = data ?? [];
  const remove = async (id: string) => {
    setError("");
    setNotice("");
    try {
      await guard(() => call(api.DELETE("/account/passkeys/{id}", { params: { path: { id } } })));
      setNotice(t("passkey.removed"));
      load();
      await reload();
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <Section title={t("passkey.title")} description={t("passkey.intro")}>
      <Status>{notice}</Status>
      {error && <Alert>{error}</Alert>}
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      {list.length > 0 ? (
        <ul className="mb-4 flex flex-col gap-2">
          {list.map((p) => (
            <li
              key={p.id}
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-line p-3"
            >
              <span>
                <span className="font-medium break-all">{p.name}</span>
                <span className="block text-sm text-muted">
                  {t("passkey.added", { date: new Date(p.created_at) })}
                  {p.last_used_at && ` · ${t("passkey.used", { date: new Date(p.last_used_at) })}`}
                </span>
              </span>
              <Button
                variant="danger"
                onPress={() => remove(p.id)}
                aria-label={t("passkey.remove_named", { name: p.name })}
              >
                {t("passkey.remove")}
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="mb-4 text-muted">{t("passkey.none")}</p>
      )}
      <AddPasskey
        onDone={() => {
          setNotice(t("passkey.added_notice"));
          void load();
          void reload();
        }}
      />
    </Section>
  );
}

function TOTP() {
  const t = useT();
  const { session, reload } = useSession();
  const guard = useGuard();
  const [codes, setCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const has = session.user?.has_totp ?? false;
  const disable = async () => {
    setError("");
    try {
      await guard(() => call(api.DELETE("/account/totp")));
      await reload();
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  const regenerate = async () => {
    setError("");
    try {
      const res = await guard(() => call(api.POST("/account/recovery-codes")));
      setCodes(res.recovery_codes);
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <Section title={t("totp.title")} description={t("totp.intro")}>
      {error && <Alert>{error}</Alert>}
      {has ? (
        <div className="flex flex-col gap-4">
          <p>
            <Badge tone="success">{t("totp.on")}</Badge>
          </p>
          {codes && <RecoveryCodes codes={codes} />}
          <div className="flex flex-wrap gap-2">
            <Button onPress={regenerate}>{t("recovery.regenerate")}</Button>
            <Button variant="danger" onPress={disable}>
              {t("totp.disable")}
            </Button>
          </div>
        </div>
      ) : (
        <SetupTOTP onDone={() => void reload()} />
      )}
    </Section>
  );
}

function Sessions() {
  const t = useT();
  const { reload } = useSession();
  const [error, setError] = useState("");
  const fetchList = useCallback(() => call(api.GET("/account/sessions")), []);
  const { data, error: loadError, reload: load } = useLoad(fetchList);
  const list = data ?? [];
  const end = async (s: Schemas["SessionInfo"]) => {
    try {
      await call(api.DELETE("/account/sessions/{id}", { params: { path: { id: s.id } } }));
      if (s.current) await reload();
      else load();
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  return (
    <Section title={t("sessions.title")} description={t("sessions.intro")}>
      {error && <Alert>{error}</Alert>}
      {loadError !== null && <Alert>{errorText(t, loadError)}</Alert>}
      <ul className="flex flex-col gap-2">
        {list.map((s) => (
          <li
            key={s.id}
            className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-line p-3"
          >
            <span>
              <span className="font-medium">
                {t(`sessions.method_${s.auth_method}`)} · {s.ip}
              </span>
              {s.current && (
                <span className="ml-2">
                  <Badge tone="success">{t("sessions.current")}</Badge>
                </span>
              )}
              <span className="block text-sm break-all text-muted">{s.user_agent}</span>
              <span className="block text-sm text-muted">
                {t("sessions.last_seen", { date: new Date(s.last_seen_at) })}
              </span>
            </span>
            <Button onPress={() => end(s)} aria-label={t("sessions.end_named", { ip: s.ip })}>
              {t("sessions.end")}
            </Button>
          </li>
        ))}
      </ul>
    </Section>
  );
}

export function AccountPage() {
  const t = useT();
  return (
    <>
      <PageHeader title={t("account.title")} />
      <Profile />
      <Password />
      <Passkeys />
      <TOTP />
      <Sessions />
    </>
  );
}
