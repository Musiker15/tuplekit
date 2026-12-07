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

/** Server settings: any data role on the whole connection may read them. */
export function canReadConfig(session: Session, connectionId: string) {
  return (session.user?.roles ?? []).some(
    (r) =>
      ["owner", "admin", "developer", "editor", "viewer"].includes(r.role) &&
      (!r.connection_id || r.connection_id === connectionId) &&
      !r.database,
  );
}

/**
 * Database users belong to the whole server, so managing them needs a role
 * with structure rights on the whole connection. The server checks this too.
 */
export function canManageAccounts(session: Session, connectionId: string) {
  return (session.user?.roles ?? []).some(
    (r) =>
      (r.role === "owner" || r.role === "admin" || r.role === "developer") &&
      (!r.connection_id || r.connection_id === connectionId) &&
      !r.database,
  );
}
