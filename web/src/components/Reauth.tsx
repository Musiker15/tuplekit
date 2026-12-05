// SPDX-License-Identifier: AGPL-3.0-only
// Dangerous actions need a fresh confirmation with a passkey or a TOTP code.
// useGuard runs an action and, if the server asks for it, shows this dialog
// and repeats the action once.
import { createContext, type ReactNode, useCallback, useContext, useRef, useState } from "react";
import { Form } from "react-aria-components";
import { ApiError, api, call } from "../api/client";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";
import { getPasskey, passkeysSupported } from "../lib/webauthn";
import { useSession } from "../session";
import { Alert, Button, DialogFrame, Field } from "./ui";

type Confirm = () => Promise<boolean>;

const ReauthContext = createContext<Confirm | null>(null);

export function ReauthProvider({ children }: { children: ReactNode }) {
  const t = useT();
  const { session, reload } = useSession();
  const [open, setOpen] = useState(false);
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const resolver = useRef<((ok: boolean) => void) | null>(null);

  const confirm = useCallback<Confirm>(() => {
    setCode("");
    setError("");
    setOpen(true);
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve;
    });
  }, []);

  const finish = (ok: boolean) => {
    setOpen(false);
    resolver.current?.(ok);
    resolver.current = null;
  };

  const withPasskey = async () => {
    setBusy(true);
    setError("");
    try {
      const options = await call(api.POST("/auth/reauth/passkey/begin"));
      const credential = await getPasskey(options);
      await call(api.POST("/auth/reauth/passkey/finish", { body: credential }));
      await reload();
      finish(true);
    } catch (e) {
      setError(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };

  const withCode = async () => {
    setBusy(true);
    setError("");
    try {
      await call(api.POST("/auth/reauth/totp", { body: { code } }));
      await reload();
      finish(true);
    } catch (e) {
      setError(errorText(t, e));
    } finally {
      setBusy(false);
    }
  };

  const user = session.user;
  const hasPasskey = (user?.passkeys ?? 0) > 0 && passkeysSupported();
  return (
    <ReauthContext.Provider value={confirm}>
      {children}
      <DialogFrame
        isOpen={open}
        onOpenChange={(o) => !o && finish(false)}
        title={t("reauth.title")}
      >
        <p className="mb-4 text-muted">{t("reauth.description")}</p>
        {error && (
          <div className="mb-4">
            <Alert>{error}</Alert>
          </div>
        )}
        {hasPasskey && (
          <Button variant="primary" onPress={withPasskey} isDisabled={busy} className="mb-4 w-full">
            {t("reauth.passkey")}
          </Button>
        )}
        {user?.has_totp && (
          <Form
            onSubmit={(e) => {
              e.preventDefault();
              void withCode();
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
            <Button type="submit" variant={hasPasskey ? "secondary" : "primary"} isDisabled={busy}>
              {t("reauth.confirm")}
            </Button>
          </Form>
        )}
        {!hasPasskey && !user?.has_totp && <Alert tone="warning">{t("reauth.no_factor")}</Alert>}
        <div className="mt-4 flex justify-end">
          <Button variant="quiet" onPress={() => finish(false)}>
            {t("common.cancel")}
          </Button>
        </div>
      </DialogFrame>
    </ReauthContext.Provider>
  );
}

/** Returns a runner that confirms the user's identity when the server asks for it. */
export function useGuard() {
  const confirm = useContext(ReauthContext);
  return useCallback(
    async <R,>(action: () => Promise<R>): Promise<R> => {
      try {
        return await action();
      } catch (e) {
        if (e instanceof ApiError && e.code === "reauth_required" && confirm && (await confirm())) {
          return action();
        }
        throw e;
      }
    },
    [confirm],
  );
}
