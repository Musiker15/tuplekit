// SPDX-License-Identifier: AGPL-3.0-only
// Helpers for the definition editor and for changing objects in the SQL editor.

/** The kinds the forms of the definition editor write (PostgreSQL). */
export type FormKind = "function" | "procedure" | "trigger";

export const formKinds: FormKind[] = ["function", "procedure", "trigger"];

/**
 * Turns the server's CREATE statement into one that replaces the object:
 * MariaDB and PostgreSQL triggers come without OR REPLACE. A constraint
 * trigger cannot be replaced; its statement stays as it is.
 */
export function orReplace(sql: string): string {
  return sql.replace(/^(\s*CREATE\s+)(?!OR\s+REPLACE\b|CONSTRAINT\b)/i, "$1OR REPLACE ");
}

/** A first body for a new function or procedure in a language. */
export function bodyTemplate(kind: "function" | "procedure", language: string): string {
  if (language === "sql") return kind === "function" ? "SELECT 1" : "SELECT 1;";
  if (language !== "plpgsql") return "";
  return kind === "function" ? "BEGIN\n  RETURN NULL;\nEND" : "BEGIN\nEND";
}

/** The arguments of a trigger function, one per line. */
export function linesToArguments(text: string): string[] {
  return text === "" ? [] : text.split("\n");
}
