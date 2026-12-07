// SPDX-License-Identifier: AGPL-3.0-only
// Addresses of database objects. Names go into the query string, because
// they can contain any character, slashes included.

export type ObjectRef = { c: string; d: string; s: string; o: string };

export function exploreHref(ref: ObjectRef): string {
  const p = new URLSearchParams({ c: ref.c, d: ref.d, o: ref.o });
  if (ref.s) p.set("s", ref.s);
  return `/explore?${p.toString()}`;
}

export function parseExplore(search: string): ObjectRef | null {
  const p = new URLSearchParams(search);
  const c = p.get("c");
  const d = p.get("d");
  const o = p.get("o");
  if (!c || !d || !o) return null;
  return { c, d, s: p.get("s") ?? "", o };
}

/** A schema (PostgreSQL) or database (MariaDB) as the place for a new table. */
export type SchemaRef = { c: string; d: string; s: string };

export function newTableHref(ref: SchemaRef): string {
  const p = new URLSearchParams({ c: ref.c, d: ref.d });
  if (ref.s) p.set("s", ref.s);
  return `/tables/new?${p.toString()}`;
}

export function parseSchemaRef(search: string): SchemaRef | null {
  const p = new URLSearchParams(search);
  const c = p.get("c");
  const d = p.get("d");
  if (!c || !d) return null;
  return { c, d, s: p.get("s") ?? "" };
}

/** The server overview of a connection. */
export function serverHref(connectionId: string): string {
  return `/server?${new URLSearchParams({ c: connectionId }).toString()}`;
}

/** The settings of a connection's database server. */
export function configHref(connectionId: string): string {
  return `/config?${new URLSearchParams({ c: connectionId }).toString()}`;
}

/** The page with the database users and roles of a connection's server. */
export function accountsHref(connectionId: string): string {
  return `/accounts?${new URLSearchParams({ c: connectionId }).toString()}`;
}

/** The backups of a database. */
export function backupsHref(connectionId: string, database: string): string {
  return `/backups?${new URLSearchParams({ c: connectionId, d: database }).toString()}`;
}

/** The extensions of a PostgreSQL database. */
export function extensionsHref(connectionId: string, database: string): string {
  return `/extensions?${new URLSearchParams({ c: connectionId, d: database }).toString()}`;
}

/** A function, trigger, sequence or other schema object. */
export type SchemaObjectRef = { c: string; d: string; s: string; k: string; o: string; g: string };

export function objectHref(ref: SchemaObjectRef): string {
  const p = new URLSearchParams({ c: ref.c, d: ref.d, k: ref.k, o: ref.o });
  if (ref.s) p.set("s", ref.s);
  if (ref.g) p.set("g", ref.g);
  return `/object?${p.toString()}`;
}

export function parseObjectRef(search: string): SchemaObjectRef | null {
  const p = new URLSearchParams(search);
  const c = p.get("c");
  const d = p.get("d");
  const k = p.get("k");
  const o = p.get("o");
  if (!c || !d || !k || !o) return null;
  return { c, d, s: p.get("s") ?? "", k, o, g: p.get("g") ?? "" };
}

/** The definition editor for an existing view, function, trigger or event. */
export function objectEditHref(ref: SchemaObjectRef): string {
  return objectHref(ref).replace(/^\/object\?/, "/object/edit?");
}

/** The definition editor for a new object in a schema or database. */
export function newObjectHref(ref: SchemaRef): string {
  return newTableHref(ref).replace(/^\/tables\/new\?/, "/object/new?");
}

/** The SQL editor on a schema or database. */
export function sqlHref(ref: SchemaRef): string {
  const p = new URLSearchParams({ c: ref.c, d: ref.d });
  if (ref.s) p.set("s", ref.s);
  return `/sql?${p.toString()}`;
}

/** Router state that opens the SQL editor with a statement in its first tab. */
export type SqlStart = { sql: string };
