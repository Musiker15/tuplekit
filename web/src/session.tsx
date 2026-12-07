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

/** The roles that give access to data; auditor only reads the audit log. */
const dataRoles = ["owner", "admin", "developer", "editor", "viewer"];

/** Server settings: any data role on the whole connection may read them. */
export function canReadConfig(session: Session, connectionId: string) {
  return (session.user?.roles ?? []).some(
    (r) =>
      dataRoles.includes(r.role) &&
      (!r.connection_id || r.connection_id === connectionId) &&
      !r.database,
  );
}

/**
 * The SQL editor can name any schema of a PostgreSQL database and any
 * database of a MariaDB server, so it needs a data role on the whole
 * database (PostgreSQL) or the whole connection (MariaDB), as the server
 * checks it (ADR 0004).
 */
export function canUseSqlEditor(
  session: Session,
  connectionId: string,
  engine: string,
  database: string,
) {
  return (session.user?.roles ?? []).some(
    (r) =>
      dataRoles.includes(r.role) &&
      (!r.connection_id || r.connection_id === connectionId) &&
      !r.schema &&
      (!r.database || (engine === "postgres" && r.database === database)),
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
