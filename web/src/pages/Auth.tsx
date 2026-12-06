// SPDX-License-Identifier: AGPL-3.0-only
// Pages shown before a full sign-in: setup, sign-in, invite and the second
// factor steps.
import { type ReactNode, useEffect, useState } from "react";
import { Form } from "react-aria-components";
import { useSearchParams } from "react-router";
import { ApiError, apiBase, api, call } from "../api/client";
import { AddPasskey, SetupTOTP } from "../components/SecondFactor";
import { Alert, Button, Field, Section } from "../components/ui";
import { LanguageSwitch } from "../components/LanguageSwitch";
import { useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { getPasskey, passkeysSupported } from "../lib/webauthn";
import { useSession } from "../session";

function AuthLayout({ title, children }: { title: string; children: ReactNode }) {
  const t = useT();
  const { meta } = useSession();
  return (
    <div className="flex min-h-screen flex-col bg-surface">
      <header className="flex items-center justify-between px-6 py-4">
        <span className="text-lg font-semibold">{t("app.name")}</span>
        <LanguageSwitch />
      </header>
      <main id="main" className="flex flex-1 items-start justify-center px-4 py-8 sm:items-center">
        <div className="w-full max-w-md rounded-lg border border-line bg-raised p-6 shadow-sm">
          <h1 className="mb-6 text-2xl font-semibold">{title}</h1>
          {children}
        </div>
      </main>
      <footer className="px-6 py-4 text-sm text-muted">
        <a href={meta.source_url} className="text-accent underline">
          {t("footer.source")}
        </a>{" "}
        · {t("footer.license")}
      </footer>
    </div>
  );
}

const passwordHint = (t: ReturnType<typeof useT>) => t("password.hint", { min: 12 });

export function SetupPage() {
  const t = useT();
  const { reload } = useSession();
  const [form, setForm] = useState({
    token: "",
    username: "",
    display_name: "",
    password: "",
    confirm: "",
  });
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const set = (k: keyof typeof form) => (v: string) => setForm((f) => ({ ...f, [k]: v }));

  const submit = async () => {
    setErrors({});
    setError("");
    if (form.password !== form.confirm) {
      setErrors({ confirm: t("password.mismatch") });
      return;
    }
    try {
      const { confirm: _confirm, ...body } = form;
      await call(api.POST("/setup", { body }));
      await reload();
    } catch (e) {
      const fe = fieldErrors(t, e);
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errorText(t, e));
    }
  };

  return (
    <AuthLayout title={t("setup.title")}>
      <p className="mb-4 text-muted">{t("setup.intro")}</p>
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
        className="flex flex-col gap-4"
      >
        {error && <Alert>{error}</Alert>}
        <Field
          label={t("setup.token")}
          description={t("setup.token_hint")}
          name="token"
          value={form.token}
          onChange={set("token")}
          required
        />
        <Field
          label={t("user.username")}
          name="username"
          value={form.username}
          onChange={set("username")}
          error={errors.username}
          required
          autoComplete="username"
        />
        <Field
          label={t("user.display_name")}
          name="display_name"
          value={form.display_name}
          onChange={set("display_name")}
          error={errors.display_name}
          required
          autoComplete="name"
        />
        <Field
          label={t("password.new")}
          description={passwordHint(t)}
          name="password"
          type="password"
          value={form.password}
          onChange={set("password")}
          error={errors.password}
          required
          autoComplete="new-password"
        />
        <Field
          label={t("password.confirm")}
          name="confirm"
          type="password"
          value={form.confirm}
          onChange={set("confirm")}
          error={errors.confirm}
          required
          autoComplete="new-password"
        />
        <Button type="submit" variant="primary">
          {t("setup.submit")}
        </Button>
      </Form>
    </AuthLayout>
  );
}

export function LoginPage() {
  const t = useT();
  const { session, reload } = useSession();
  const [params] = useSearchParams();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [step, setStep] = useState<"password" | "totp">("password");
  const [error, setError] = useState(() => {
    const errorCode = params.get("error");
    return errorCode ? errorText(t, new ApiError(0, errorCode, "")) : "";
  });
  const [busy, setBusy] = useState(false);
  const errorMessage = error;

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };

  const passwordLogin = () =>
    run(async () => {
      const res = await call(api.POST("/auth/login", { body: { username, password } }));
      if (res.status === "totp_required") {
        setStep("totp");
        return;
      }
      await reload();
    });

  const totpLogin = () =>
    run(async () => {
      await call(api.POST("/auth/login/totp", { body: { code: code.trim() } }));
      await reload();
    });

  const passkeyLogin = () =>
    run(async () => {
      const options = await call(api.POST("/auth/passkey/begin"));
      const credential = await getPasskey(options);
      await call(api.POST("/auth/passkey/finish", { body: credential }));
      await reload();
    });

  if (step === "totp") {
    return (
      <AuthLayout title={t("login.totp_title")}>
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            void totpLogin();
          }}
          className="flex flex-col gap-4"
        >
          {errorMessage && <Alert>{errorMessage}</Alert>}
          <Field
            label={t("login.totp_code")}
            description={t("reauth.code_hint")}
            name="code"
            value={code}
            onChange={setCode}
            autoComplete="one-time-code"
            required
          />
          <Button type="submit" variant="primary" isDisabled={busy}>
            {t("login.submit")}
          </Button>
          <Button variant="quiet" onPress={() => setStep("password")}>
            {t("common.back")}
          </Button>
        </Form>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title={t("login.title")}>
      <div className="flex flex-col gap-4">
        {errorMessage && <Alert>{errorMessage}</Alert>}
        {passkeysSupported() && (
          <Button variant="primary" onPress={passkeyLogin} isDisabled={busy}>
            {t("login.passkey")}
          </Button>
        )}
        {session.oidc.enabled && (
          <a
            href={`${apiBase}/auth/oidc/start`}
            className="inline-flex min-h-10 items-center justify-center rounded-md border border-control bg-raised px-4 py-2 text-sm font-medium text-fg hover:bg-surface"
          >
            {t("login.oidc", { provider: session.oidc.display_name ?? "" })}
          </a>
        )}
        <p className="text-center text-sm text-muted" aria-hidden="true">
          {t("login.or")}
        </p>
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            void passwordLogin();
          }}
          className="flex flex-col gap-4"
          aria-label={t("login.password_form")}
        >
          <Field
            label={t("user.username")}
            name="username"
            value={username}
            onChange={setUsername}
            required
            autoComplete="username webauthn"
          />
          <Field
            label={t("password.label")}
            name="password"
            type="password"
            value={password}
            onChange={setPassword}
            required
            autoComplete="current-password"
          />
          <Button type="submit" variant="secondary" isDisabled={busy}>
            {t("login.submit")}
          </Button>
        </Form>
      </div>
    </AuthLayout>
  );
}

export function InvitePage() {
  const t = useT();
  const { reload } = useSession();
  const [token] = useState(() => window.location.hash.slice(1));
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState("");

  useEffect(() => {
    // Remove the token from the address bar and the browser history.
    window.history.replaceState(null, "", window.location.pathname);
  }, []);

  const submit = async () => {
    setErrors({});
    setError("");
    if (password !== confirm) {
      setErrors({ confirm: t("password.mismatch") });
      return;
    }
    try {
      await call(api.POST("/auth/invite/accept", { body: { token, password } }));
      await reload();
    } catch (e) {
      const fe = fieldErrors(t, e);
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errorText(t, e));
    }
  };

  return (
    <AuthLayout title={t("invite.title")}>
      {!token ? (
        <Alert>{t("error.invite_invalid")}</Alert>
      ) : (
        <Form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
          className="flex flex-col gap-4"
        >
          <p className="text-muted">{t("invite.intro")}</p>
          {error && <Alert>{error}</Alert>}
          <Field
            label={t("password.new")}
            description={passwordHint(t)}
            name="password"
            type="password"
            value={password}
            onChange={setPassword}
            error={errors.password}
            required
            autoComplete="new-password"
          />
          <Field
            label={t("password.confirm")}
            name="confirm"
            type="password"
            value={confirm}
            onChange={setConfirm}
            error={errors.confirm}
            required
            autoComplete="new-password"
          />
          <Button type="submit" variant="primary">
            {t("invite.submit")}
          </Button>
        </Form>
      )}
    </AuthLayout>
  );
}

function SignOut() {
  const t = useT();
  const { reload } = useSession();
  return (
    <Button
      variant="quiet"
      onPress={async () => {
        await call(api.POST("/auth/logout")).catch(() => undefined);
        await reload();
      }}
    >
      {t("nav.sign_out")}
    </Button>
  );
}

export function SecondFactorSetupPage() {
  const t = useT();
  const { reload } = useSession();
  return (
    <AuthLayout title={t("mfa.setup_title")}>
      <p className="mb-6 text-muted">{t("mfa.setup_intro")}</p>
      <Section title={t("passkey.title")} description={t("passkey.intro")}>
        <AddPasskey onDone={() => void reload()} />
      </Section>
      <Section title={t("totp.title")} description={t("totp.intro")}>
        <SetupTOTP onDone={() => void reload()} />
      </Section>
      <SignOut />
    </AuthLayout>
  );
}

export function SecondFactorConfirmPage() {
  const t = useT();
  const { session, reload } = useSession();
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const user = session.user;

  const run = async (fn: () => Promise<void>) => {
    setError("");
    try {
      await fn();
      await reload();
    } catch (e) {
      setError(errorText(t, e));
    }
  };

  return (
    <AuthLayout title={t("mfa.confirm_title")}>
      <p className="mb-4 text-muted">{t("mfa.confirm_intro")}</p>
      <div className="flex flex-col gap-4">
        {error && <Alert>{error}</Alert>}
        {(user?.passkeys ?? 0) > 0 && passkeysSupported() && (
          <Button
            variant="primary"
            onPress={() =>
              run(async () => {
                const options = await call(api.POST("/auth/reauth/passkey/begin"));
                const credential = await getPasskey(options);
                await call(api.POST("/auth/reauth/passkey/finish", { body: credential }));
              })
            }
          >
            {t("reauth.passkey")}
          </Button>
        )}
        {user?.has_totp && (
          <Form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await call(api.POST("/auth/reauth/totp", { body: { code: code.trim() } }));
              });
            }}
            className="flex flex-col gap-3"
          >
            <Field
              label={t("reauth.code")}
              description={t("reauth.code_hint")}
              name="code"
              value={code}
              onChange={setCode}
              autoComplete="one-time-code"
              required
            />
            <Button type="submit">{t("reauth.confirm")}</Button>
          </Form>
        )}
        <SignOut />
      </div>
    </AuthLayout>
  );
}
