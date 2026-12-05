// SPDX-License-Identifier: AGPL-3.0-only
import { createContext, useContext } from "react";
import type { Session } from "./api/client";
import type { Locale } from "./i18n";

export type SessionContextValue = {
  session: Session;
  reload: () => Promise<void>;
  locale: Locale;
  setLocale: (l: Locale) => void;
  meta: { version: string; source_url: string };
};

export const SessionContext = createContext<SessionContextValue | null>(null);

export function useSession(): SessionContextValue {
  const ctx = useContext(SessionContext);
  if (!ctx) throw new Error("useSession outside of SessionContext");
  return ctx;
}

export function can(
  session: Session,
  permission: "users.manage" | "connections.manage" | "audit.read",
) {
  return session.permissions.includes(permission);
}
