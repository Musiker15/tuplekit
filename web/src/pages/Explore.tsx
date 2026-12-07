// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback } from "react";
import { Tab, TabList, TabPanel, Tabs } from "react-aria-components";
import { Link, useLocation } from "react-router";
import { api, call, type Schemas } from "../api/client";
import { DataView } from "../components/DataView";
import { Partitions } from "../components/Partitions";
import { StructureView } from "../components/StructureView";
import { Alert, PageHeader, Section } from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { objectHref, parseExplore, sqlHref } from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { canUseSqlEditor, useSession } from "../session";

export function ExplorePage() {
  const t = useT();
  const { session } = useSession();
  const { search } = useLocation();
  const ref = parseExplore(search);
  const fetchObject = useCallback(async () => {
    const r = parseExplore(search);
    if (!r) return null;
    const [conn, objects] = await Promise.all([
      call(api.GET("/connections/{id}", { params: { path: { id: r.c } } })),
      call(
        api.GET("/connections/{id}/objects", {
          params: { path: { id: r.c }, query: { database: r.d, schema: r.s, q: r.o } },
        }),
      ),
    ]);
    return { conn, object: objects.find((o) => o.name === r.o) ?? null };
  }, [search]);
  const { data, error } = useLoad(fetchObject);

  if (!ref) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const crumbs = [data?.conn.name ?? "…", ref.d, ...(ref.s ? [ref.s] : [])];
  return (
    <>
      <nav aria-label={t("explore.breadcrumb")} className="mb-2 text-sm text-muted">
        <ol className="flex flex-wrap gap-1">
          {crumbs.map((c, i) => (
            <li key={i} className="break-all">
              {i > 0 && <span aria-hidden="true">› </span>}
              {c}
            </li>
          ))}
        </ol>
      </nav>
      <PageHeader
        title={ref.o}
        description={data?.object?.comment || undefined}
        actions={
          <div className="flex flex-wrap gap-4">
            {(data?.object?.type === "view" || data?.object?.type === "materialized_view") && (
              <Link
                to={objectHref({
                  c: ref.c,
                  d: ref.d,
                  s: ref.s,
                  k: data.object.type,
                  o: ref.o,
                  g: "",
                })}
                className="text-accent underline"
              >
                {t("explore.view_definition")}
              </Link>
            )}
            {/* The SQL editor needs a role on the whole database, on MariaDB
                on the whole connection; without it the link is not shown. */}
            {data && ref && canUseSqlEditor(session, ref.c, data.conn.engine, ref.d) && (
              <Link to={sqlHref(ref)} className="text-accent underline">
                {t("explore.open_sql")}
              </Link>
            )}
          </div>
        }
      />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && !data.object && <Alert>{t("explore.not_found")}</Alert>}
      {data?.object && ref && (
        <Tabs className="mt-2">
          <TabList aria-label={t("explore.tabs")} className="mb-4 flex gap-1 border-b border-line">
            {(["data", "structure"] as const).map((id) => (
              <Tab
                key={id}
                id={id}
                className="-mb-px cursor-pointer border-b-2 border-transparent px-4 py-2 outline-none data-[focus-visible]:outline-3 data-[focus-visible]:outline-focus data-[selected]:border-accent data-[selected]:font-semibold"
              >
                {t(`explore.tab_${id}`)}
              </Tab>
            ))}
          </TabList>
          <TabPanel id="data">
            <DataView target={ref} production={data.conn.environment === "production"} />
          </TabPanel>
          <TabPanel id="structure">
            <Details object={data.object} />
            {data.conn.engine === "postgres" &&
              (data.object.type === "table" || data.object.type === "foreign_table") && (
                <Partitions target={ref} />
              )}
            <StructureView
              target={ref}
              kind={data.object.type}
              engine={data.conn.engine === "mariadb" ? "mariadb" : "postgres"}
            />
          </TabPanel>
        </Tabs>
      )}
    </>
  );
}

function Details({ object }: { object: Schemas["DbObject"] }) {
  const t = useT();
  return (
    <Section title={t("explore.details")}>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2">
        <dt className="text-muted">{t("explore.type")}</dt>
        <dd>{t(`object.type_${object.type}` as MessageId)}</dd>
        <dt className="text-muted">{t("explore.rows")}</dt>
        <dd>
          {object.estimated_rows >= 0
            ? t("explore.rows_estimate", { count: object.estimated_rows })
            : t("explore.rows_unknown")}
        </dd>
      </dl>
    </Section>
  );
}
