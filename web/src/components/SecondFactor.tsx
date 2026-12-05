// SPDX-License-Identifier: AGPL-3.0-only
// Setting up a passkey or TOTP, used on the account page and right after
// sign-in when an owner or admin has no second factor yet.
import QRCode from "qrcode";
import { useEffect, useState } from "react";
import { Form } from "react-aria-components";
import { api, call } from "../api/client";
import { useT } from "../i18n";
import { errorText, fieldErrors } from "../lib/errors";
import { createPasskey, passkeysSupported } from "../lib/webauthn";
import { Alert, Button, Code, Field, Status } from "./ui";

export function AddPasskey({ onDone }: { onDone: () => void }) {
  const t = useT();
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  if (!passkeysSupported()) {
    return <Alert tone="warning">{t("passkey.unsupported")}</Alert>;
  }
  const add = async () => {
    setBusy(true);
    setError("");
    try {
      const options = await call(api.POST("/account/passkeys/begin"));
      const credential = await createPasskey(options);
      await call(api.POST("/account/passkeys/finish", { body: { name: name.trim(), credential } }));
      setName("");
      onDone();
    } catch (e) {
      setError(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        void add();
      }}
      className="flex flex-col gap-3"
    >
      {error && <Alert>{error}</Alert>}
      <Field
        label={t("passkey.name")}
        description={t("passkey.name_hint")}
        name="passkey-name"
        value={name}
        onChange={setName}
        required
        maxLength={100}
      />
      <div>
        <Button type="submit" variant="primary" isDisabled={busy || name.trim() === ""}>
          {t("passkey.add")}
        </Button>
      </div>
    </Form>
  );
}

export function RecoveryCodes({ codes }: { codes: string[] }) {
  const t = useT();
  return (
    <div>
      <p className="mb-2">{t("recovery.intro")}</p>
      <ul aria-label={t("recovery.list")} className="mb-2 grid grid-cols-2 gap-2 font-mono">
        {codes.map((c) => (
          <li key={c} className="rounded border border-line bg-surface px-2 py-1 text-center">
            {c}
          </li>
        ))}
      </ul>
      <p className="text-sm text-muted">{t("recovery.once")}</p>
    </div>
  );
}

export function SetupTOTP({ onDone }: { onDone: () => void }) {
  const t = useT();
  const [secret, setSecret] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [qr, setQr] = useState("");
  const [code, setCode] = useState("");
  const [codes, setCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});

  useEffect(() => {
    if (!secret) return;
    let active = true;
    QRCode.toDataURL(secret.otpauth_url, { margin: 1, width: 200 })
      .then((url) => active && setQr(url))
      .catch(() => active && setQr(""));
    return () => {
      active = false;
    };
  }, [secret]);

  const begin = async () => {
    setError("");
    try {
      setSecret(await call(api.POST("/account/totp/begin")));
    } catch (e) {
      setError(errorText(t, e));
    }
  };
  const enable = async () => {
    setErrors({});
    setError("");
    try {
      const res = await call(api.POST("/account/totp/enable", { body: { code: code.trim() } }));
      setCodes(res.recovery_codes);
    } catch (e) {
      const fe = fieldErrors(t, e);
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errorText(t, e));
    }
  };

  if (codes) {
    return (
      <div className="flex flex-col gap-4">
        <Status>{t("totp.enabled")}</Status>
        <RecoveryCodes codes={codes} />
        <div>
          <Button variant="primary" onPress={onDone}>
            {t("recovery.saved")}
          </Button>
        </div>
      </div>
    );
  }
  if (!secret) {
    return (
      <div className="flex flex-col gap-3">
        {error && <Alert>{error}</Alert>}
        <div>
          <Button onPress={begin}>{t("totp.start")}</Button>
        </div>
      </div>
    );
  }
  return (
    <Form
      onSubmit={(e) => {
        e.preventDefault();
        void enable();
      }}
      className="flex flex-col gap-4"
    >
      {error && <Alert>{error}</Alert>}
      <p>{t("totp.scan")}</p>
      {qr && (
        <img
          src={qr}
          alt={t("totp.qr_alt")}
          width={200}
          height={200}
          className="rounded bg-white p-2"
        />
      )}
      <p>
        {t("totp.manual")} <Code>{secret.secret}</Code>
      </p>
      <Field
        label={t("totp.code")}
        name="totp-code"
        value={code}
        onChange={setCode}
        inputMode="numeric"
        autoComplete="one-time-code"
        error={errors.code}
        required
        maxLength={6}
      />
      <div>
        <Button type="submit" variant="primary">
          {t("totp.enable")}
        </Button>
      </div>
    </Form>
  );
}
