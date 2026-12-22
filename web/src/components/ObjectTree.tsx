// SPDX-License-Identifier: AGPL-3.0-only
// The object tree: connections, databases, schemas (PostgreSQL) and their
// tables and views. Children load when a node is expanded; the search field
// filters tables and views by name on the server.
import { useCallback, useEffect, useRef, useState } from "react";
import { Button, type Key, Tree, TreeItem, TreeItemContent } from "react-aria-components";
import { api, call, type Connection, type Schemas } from "../api/client";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import {
  accountsHref,
  backupsHref,
  configHref,
  extensionsHref,
  exploreHref,
  newObjectHref,
  newTableHref,
  objectHref,
  serverHref,
} from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { canManageAccounts, canReadConfig, useSession } from "../session";
import { EnvironmentBadge } from "./Shell";

type DbList = Schemas["DatabaseList"];
type DbObject = Schemas["DbObject"];
type SchemaObject = Schemas["SchemaObject"];

/** Order of the groups below the tables and views. */
const objectKinds = [
  "function",
  "procedure",
  "trigger",
  "sequence",
  "type",
  "domain",
  "event",
] as const;

const SEP = "\u0000";
const dbKey = (c: string, d: string) => `d:${c}${SEP}${d}`;
const schemaKey = (c: string, d: string, s: string) => `s:${c}${SEP}${d}${SEP}${s}`;

type State = {
  databases: Record<string, DbList>;
  schemas: Record<string, Schemas["Schema"][]>;
  objects: Record<string, DbObject[]>;
  others: Record<string, SchemaObject[]>;
  errors: Record<string, string>;
  loading: Record<string, boolean>;
};

const emptyState: State = {
  databases: {},
  schemas: {},
  objects: {},
  others: {},
  errors: {},
  loading: {},
};

function Chevron({ expanded }: { expanded: boolean }) {
  return (
    <Button
      slot="chevron"
      className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-muted"
    >
      <svg
        aria-hidden="true"
        viewBox="0 0 16 16"
        width="12"
        height="12"
        className={expanded ? "rotate-90" : ""}
      >
        <path d="M6 3l5 5-5 5" fill="none" stroke="currentColor" strokeWidth="2" />
      </svg>
    </Button>
  );
}

const itemClass =
  "group flex cursor-default items-center gap-1 rounded-md py-1 pr-2 text-sm outline-none data-[focus-visible]:outline-3 data-[focus-visible]:outline-focus data-[hovered]:bg-surface";

function indent(level: number) {
  return { paddingInlineStart: `${(level - 1) * 0.75 + 0.25}rem` };
}

function Status({ id, text }: { id: string; text: string }) {
  return (
    <TreeItem id={`status:${id}`} textValue={text} className={itemClass}>
      <TreeItemContent>
        {({ level: l }) => (
          <span style={indent(l)} className="pl-7 text-muted italic">
            {text}
          </span>
        )}
      </TreeItemContent>
    </TreeItem>
  );
}

export function ObjectTree() {
  const t = useT();
  const { session } = useSession();
  const fetchConnections = useCallback(() => call(api.GET("/connections")), []);
  const { data: connections } = useLoad(fetchConnections);
  const [expanded, setExpanded] = useState<Set<Key>>(new Set());
  const [state, setState] = useState<State>(emptyState);
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const searchTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const patch = useCallback((fn: (s: State) => State) => setState(fn), []);

  // Tables and views are needed; the other objects load on their own, so a
  // failure there leaves the tables in place and only shows a note.
  const store = useCallback(
    (
      key: string,
      res: PromiseSettledResult<DbObject[]>,
      others: PromiseSettledResult<SchemaObject[]>,
    ) => {
      if (res.status === "rejected") throw res.reason;
      setState((st) => ({
        ...st,
        objects: { ...st.objects, [key]: res.value },
        others: { ...st.others, [key]: others.status === "fulfilled" ? others.value : [] },
        errors: {
          ...st.errors,
          [`o:${key}`]: others.status === "rejected" ? errorText(t, others.reason) : "",
        },
      }));
    },
    [t],
  );

  const load = useCallback(
    async (key: string, q: string) => {
      const [kind, rest = ""] = [key.slice(0, 1), key.slice(2)];
      const [c = "", d = "", s = ""] = rest.split(SEP);
      patch((st) => ({
        ...st,
        loading: { ...st.loading, [key]: true },
        errors: { ...st.errors, [key]: "" },
      }));
      try {
        if (kind === "c") {
          const res = await call(
            api.GET("/connections/{id}/databases", { params: { path: { id: c } } }),
          );
          patch((st) => ({ ...st, databases: { ...st.databases, [c]: res } }));
        } else if (kind === "d") {
          const hasSchemas = state.databases[c]?.has_schemas ?? true;
          if (hasSchemas) {
            const res = await call(
              api.GET("/connections/{id}/schemas", {
                params: { path: { id: c }, query: { database: d } },
              }),
            );
            patch((st) => ({ ...st, schemas: { ...st.schemas, [key]: res } }));
          } else {
            const [res, others] = await Promise.allSettled([
              call(
                api.GET("/connections/{id}/objects", {
                  params: { path: { id: c }, query: { database: d, q } },
                }),
              ),
              call(
                api.GET("/connections/{id}/schema-objects", {
                  params: { path: { id: c }, query: { database: d, q } },
                }),
              ),
            ]);
            store(key, res, others);
          }
        } else if (kind === "s") {
          const [res, others] = await Promise.allSettled([
            call(
              api.GET("/connections/{id}/objects", {
                params: { path: { id: c }, query: { database: d, schema: s, q } },
              }),
            ),
            call(
              api.GET("/connections/{id}/schema-objects", {
                params: { path: { id: c }, query: { database: d, schema: s, q } },
              }),
            ),
          ]);
          store(key, res, others);
        }
      } catch (e) {
        patch((st) => ({ ...st, errors: { ...st.errors, [key]: errorText(t, e) } }));
      } finally {
        patch((st) => ({ ...st, loading: { ...st.loading, [key]: false } }));
      }
    },
    [state.databases, t, store, patch],
  );

  const onExpandedChange = (keys: Set<Key>) => {
    for (const k of keys) {
      // Groups of functions and the like are loaded with their schema.
      if (!expanded.has(k) && !String(k).startsWith("g:")) void load(String(k), query);
    }
    setExpanded(keys);
  };

  // A new search reloads the object lists of all expanded nodes.
  const onSearch = (value: string) => {
    setSearch(value);
    if (searchTimer.current) clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(() => {
      const q = value.trim();
      setQuery(q);
      for (const k of expanded) {
        const key = String(k);
        if (key.startsWith("s:") || (key.startsWith("d:") && state.objects[key])) void load(key, q);
      }
    }, 300);
  };

  useEffect(
    () => () => {
      if (searchTimer.current) clearTimeout(searchTimer.current);
    },
    [],
  );

  // Functions, triggers, sequences and the other objects, one group per kind.
  const groupItems = (c: Connection, d: string, s: string, key: string) => {
    const others = state.others[key] ?? [];
    return objectKinds.flatMap((kind) => {
      const list = others.filter((o) => o.kind === kind);
      if (list.length === 0) return [];
      const gk = `g:${key}${SEP}${kind}`;
      const label = t(`tree.group.${kind}`);
      return [
        <TreeItem key={gk} id={gk} textValue={label} hasChildItems className={itemClass}>
          <TreeItemContent>
            {({ isExpanded, level }) => (
              <span style={indent(level)} className="flex min-w-0 items-center gap-1">
                <Chevron expanded={isExpanded} />
                <span className="truncate">{label}</span>
                <span className="shrink-0 text-xs text-muted">{list.length}</span>
              </span>
            )}
          </TreeItemContent>
          {list.map((o) => {
            const ok = `${gk}${SEP}${o.table ?? ""}${SEP}${o.name}${SEP}${o.signature}`;
            return (
              <TreeItem
                key={ok}
                id={ok}
                textValue={o.name}
                // A PostgreSQL trigger is named per table, so the table tells it apart.
                href={objectHref({
                  c: c.id,
                  d,
                  s,
                  k: kind,
                  o: o.name,
                  g: kind === "trigger" ? (o.table ?? "") : o.signature,
                })}
                className={itemClass}
              >
                <TreeItemContent>
                  {({ level }) => (
                    <span style={indent(level)} className="flex min-w-0 items-center gap-2 pl-7">
                      <span className="truncate" title={o.name}>
                        {o.name}
                      </span>
                      {(o.signature || o.table) && (
                        <span
                          className="truncate text-xs text-muted"
                          title={o.signature || o.table}
                        >
                          {o.signature ? `(${o.signature})` : o.table}
                        </span>
                      )}
                    </span>
                  )}
                </TreeItemContent>
              </TreeItem>
            );
          })}
        </TreeItem>,
      ];
    });
  };

  const objectItems = (c: Connection, d: string, s: string, key: string) => {
    if (state.loading[key] && !state.objects[key])
      return [<Status key="l" id={key} text={t("tree.loading")} />];
    if (state.errors[key]) return [<Status key="e" id={key} text={state.errors[key] ?? ""} />];
    const list = state.objects[key] ?? [];
    // The last entries of every schema open the table designer for a new
    // table and, on PostgreSQL, the definition editor for a new function,
    // procedure or trigger.
    const create = (
      [
        ["n", t("tree.new_table"), newTableHref({ c: c.id, d, s })],
        ...(c.engine === "postgres"
          ? ([["m", t("tree.new_object"), newObjectHref({ c: c.id, d, s })]] as const)
          : ([["b", t("tree.backups"), backupsHref(c.id, d)]] as const)),
      ] as const
    ).map(([prefix, label, href]) => (
      <TreeItem
        key={`${prefix}:${key}`}
        id={`${prefix}:${key}`}
        textValue={label}
        href={href}
        className={itemClass}
      >
        <TreeItemContent>
          {({ level }) => (
            <span
              style={indent(level)}
              className="flex min-w-0 items-center gap-2 pl-7 text-accent"
            >
              {label}
            </span>
          )}
        </TreeItemContent>
      </TreeItem>
    ));
    const groups = groupItems(c, d, s, key);
    const groupError = state.errors[`o:${key}`]
      ? [<Status key="oe" id={`o:${key}`} text={state.errors[`o:${key}`] ?? ""} />]
      : [];
    if (list.length === 0)
      return [
        ...(groups.length === 0 || !query
          ? [<Status key="n" id={key} text={query ? t("tree.no_match") : t("tree.empty")} />]
          : []),
        ...create,
        ...groups,
        ...groupError,
      ];
    const items = list.map((o) => (
      <TreeItem
        key={`o:${key}${SEP}${o.name}`}
        id={`o:${key}${SEP}${o.name}`}
        textValue={o.name}
        href={exploreHref({ c: c.id, d, s, o: o.name })}
        className={itemClass}
      >
        <TreeItemContent>
          {({ level }) => (
            <span style={indent(level)} className="flex min-w-0 items-center gap-2 pl-7">
              <span className="truncate" title={o.name}>
                {o.name}
              </span>
              {o.type !== "table" && (
                <span className="shrink-0 text-xs text-muted">
                  {t(`object.type_${o.type}` as MessageId)}
                </span>
              )}
            </span>
          )}
        </TreeItemContent>
      </TreeItem>
    ));
    return [...items, ...create, ...groups, ...groupError];
  };

  return (
    <div className="flex flex-col gap-2">
      {/* A native search input: React Aria's SearchField made Firefox 159 crash during the axe checks. */}
      <div className="flex flex-col gap-1 px-1">
        <label htmlFor="tree-search" className="text-sm font-semibold text-muted">
          {t("tree.search")}
        </label>
        <input
          id="tree-search"
          type="search"
          value={search}
          onChange={(e) => onSearch(e.target.value)}
          className="w-full rounded-md border border-control bg-raised px-2 py-1 text-sm text-fg"
        />
      </div>
      {connections && connections.length === 0 ? (
        <p className="px-3 text-sm text-muted">{t("nav.no_connections")}</p>
      ) : (
        <Tree
          aria-label={t("tree.title")}
          expandedKeys={expanded}
          onExpandedChange={onExpandedChange}
          className="flex flex-col outline-none"
        >
          {(connections ?? []).map((c) => {
            const ck = `c:${c.id}`;
            const dbs = state.databases[c.id];
            return (
              <TreeItem key={ck} id={ck} textValue={c.name} hasChildItems className={itemClass}>
                <TreeItemContent>
                  {({ isExpanded, level }) => (
                    <span style={indent(level)} className="flex min-w-0 flex-1 items-center gap-1">
                      <Chevron expanded={isExpanded} />
                      <span className="truncate font-medium" title={c.name}>
                        {c.name}
                      </span>
                      <span className="ml-auto shrink-0">
                        <EnvironmentBadge env={c.environment} />
                      </span>
                    </span>
                  )}
                </TreeItemContent>
                {state.errors[ck] && <Status id={ck} text={state.errors[ck] ?? ""} />}
                {!dbs && !state.errors[ck] && <Status id={ck} text={t("tree.loading")} />}
                {(dbs?.databases ?? []).map((db) => {
                  const dk = dbKey(c.id, db.name);
                  const schemas = state.schemas[dk];
                  return (
                    <TreeItem
                      key={dk}
                      id={dk}
                      textValue={db.name}
                      hasChildItems
                      className={itemClass}
                    >
                      <TreeItemContent>
                        {({ isExpanded, level }) => (
                          <span style={indent(level)} className="flex min-w-0 items-center gap-1">
                            <Chevron expanded={isExpanded} />
                            <span className="truncate" title={db.name}>
                              {db.name}
                            </span>
                            {db.system && (
                              <span className="shrink-0 text-xs text-muted">
                                {t("tree.system")}
                              </span>
                            )}
                          </span>
                        )}
                      </TreeItemContent>
                      {dbs?.has_schemas
                        ? [
                            ...(state.errors[dk]
                              ? [<Status key="e" id={dk} text={state.errors[dk] ?? ""} />]
                              : []),
                            ...(!schemas && !state.errors[dk]
                              ? [<Status key="l" id={dk} text={t("tree.loading")} />]
                              : []),
                            ...(schemas ?? []).map((s) => {
                              const sk = schemaKey(c.id, db.name, s.name);
                              return (
                                <TreeItem
                                  key={sk}
                                  id={sk}
                                  textValue={s.name}
                                  hasChildItems
                                  className={itemClass}
                                >
                                  <TreeItemContent>
                                    {({ isExpanded, level }) => (
                                      <span
                                        style={indent(level)}
                                        className="flex min-w-0 items-center gap-1"
                                      >
                                        <Chevron expanded={isExpanded} />
                                        <span className="truncate" title={s.name}>
                                          {s.name}
                                        </span>
                                        {s.system && (
                                          <span className="shrink-0 text-xs text-muted">
                                            {t("tree.system")}
                                          </span>
                                        )}
                                      </span>
                                    )}
                                  </TreeItemContent>
                                  {objectItems(c, db.name, s.name, sk)}
                                </TreeItem>
                              );
                            }),
                            ...(schemas
                              ? (
                                  [
                                    ...(c.engine === "postgres"
                                      ? [["x", t("tree.extensions"), extensionsHref(c.id, db.name)]]
                                      : []),
                                    ["b", t("tree.backups"), backupsHref(c.id, db.name)],
                                  ] as [string, string, string][]
                                ).map(([prefix, label, href]) => (
                                  <TreeItem
                                    key={`${prefix}:${dk}`}
                                    id={`${prefix}:${dk}`}
                                    textValue={label}
                                    href={href}
                                    className={itemClass}
                                  >
                                    <TreeItemContent>
                                      {({ level }) => (
                                        <span
                                          style={indent(level)}
                                          className="flex min-w-0 items-center gap-2 pl-7 text-accent"
                                        >
                                          {label}
                                        </span>
                                      )}
                                    </TreeItemContent>
                                  </TreeItem>
                                ))
                              : []),
                          ]
                        : objectItems(c, db.name, "", dk)}
                    </TreeItem>
                  );
                })}
                <TreeItem
                  key={`v:${c.id}`}
                  id={`v:${c.id}`}
                  textValue={t("tree.server")}
                  href={serverHref(c.id)}
                  className={itemClass}
                >
                  <TreeItemContent>
                    {({ level }) => (
                      <span
                        style={indent(level)}
                        className="flex min-w-0 items-center gap-2 pl-5 text-accent"
                      >
                        {t("tree.server")}
                      </span>
                    )}
                  </TreeItemContent>
                </TreeItem>
                {canReadConfig(session, c.id) && (
                  <TreeItem
                    key={`g:${c.id}`}
                    id={`g:${c.id}`}
                    textValue={t("tree.config")}
                    href={configHref(c.id)}
                    className={itemClass}
                  >
                    <TreeItemContent>
                      {({ level }) => (
                        <span
                          style={indent(level)}
                          className="flex min-w-0 items-center gap-2 pl-5 text-accent"
                        >
                          {t("tree.config")}
                        </span>
                      )}
                    </TreeItemContent>
                  </TreeItem>
                )}
                {canManageAccounts(session, c.id) && (
                  <TreeItem
                    key={`u:${c.id}`}
                    id={`u:${c.id}`}
                    textValue={t("tree.accounts")}
                    href={accountsHref(c.id)}
                    className={itemClass}
                  >
                    <TreeItemContent>
                      {({ level }) => (
                        <span
                          style={indent(level)}
                          className="flex min-w-0 items-center gap-2 pl-5 text-accent"
                        >
                          {t("tree.accounts")}
                        </span>
                      )}
                    </TreeItemContent>
                  </TreeItem>
                )}
              </TreeItem>
            );
          })}
        </Tree>
      )}
    </div>
  );
}
