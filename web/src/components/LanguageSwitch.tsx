// SPDX-License-Identifier: AGPL-3.0-only
import { api, call } from "../api/client";
import { type Locale, supportedLocales, useT } from "../i18n";
import { useSession } from "../session";

const names: Record<Locale, string> = { en: "English", de: "Deutsch" };

/** Switches the language; for signed-in users it is stored in the account. */
export function LanguageSwitch() {
  const t = useT();
  const { locale, setLocale, session } = useSession();
  const change = async (l: Locale) => {
    setLocale(l);
    const u = session.user;
    if (u && session.state === "active") {
      await call(
        api.PATCH("/account", {
          body: { display_name: u.display_name, email: u.email, locale: l },
        }),
      ).catch(() => undefined);
    }
  };
  return (
    <div className="flex items-center gap-2 text-sm">
      <label htmlFor="language" className="sr-only">
        {t("nav.language")}
      </label>
      <select
        id="language"
        value={locale}
        onChange={(e) => void change(e.target.value as Locale)}
        className="rounded-md border border-control bg-raised px-2 py-1 text-fg"
      >
        {supportedLocales.map((l) => (
          <option key={l} value={l} lang={l}>
            {names[l]}
          </option>
        ))}
      </select>
    </div>
  );
}
