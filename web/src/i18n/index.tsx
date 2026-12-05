// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback } from "react";
import { useIntl } from "react-intl";
import de from "./messages/de.json";
import en from "./messages/en.json";

/** Every message id. English is the source catalog, so a typo fails the type check. */
export type MessageId = keyof typeof en;

export const catalogs: Record<Locale, Record<MessageId, string>> = { en, de };

export const supportedLocales = ["en", "de"] as const;
export type Locale = (typeof supportedLocales)[number];

export function isLocale(value: unknown): value is Locale {
  return typeof value === "string" && (supportedLocales as readonly string[]).includes(value);
}

/** Picks the first supported language from the browser preferences. */
export function detectLocale(preferred: readonly string[] = navigator.languages): Locale {
  for (const tag of preferred) {
    const base = tag.toLowerCase().split("-")[0];
    if (isLocale(base)) return base;
  }
  return "en";
}

export type MessageValues = Record<string, string | number | Date>;

/** Returns a translate function bound to the current locale. */
export function useT() {
  const intl = useIntl();
  return useCallback(
    (id: MessageId, values?: MessageValues) => intl.formatMessage({ id }, values),
    [intl],
  );
}
