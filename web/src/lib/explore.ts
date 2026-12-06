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
