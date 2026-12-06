// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback } from "react";
import { Tab, TabList, TabPanel, Tabs } from "react-aria-components";
import { Link, useLocation } from "react-router";
import { api, call, type Schemas } from "../api/client";
import { DataView } from "../components/DataView";
import { Alert, PageHeader, Section } from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { type ObjectRef, parseExplore } from "../lib/explore";
import { useLoad } from "../lib/useLoad";

export function ExplorePage() {
  const t = useT();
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
          <Link to={sqlHref(ref)} className="text-accent underline">
            {t("explore.open_sql")}
          </Link>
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
            <Structure target={ref} object={data.object} />
          </TabPanel>
        </Tabs>
      )}
    </>
  );
}

function sqlHref(ref: ObjectRef): string {
  const p = new URLSearchParams({ c: ref.c, d: ref.d });
  if (ref.s) p.set("s", ref.s);
  return `/sql?${p.toString()}`;
}

function Structure({ target, object }: { target: ObjectRef; object: Schemas["DbObject"] }) {
  const t = useT();
  const fetchColumns = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/columns", {
          params: {
            path: { id: target.c },
            query: { database: target.d, schema: target.s, table: target.o },
          },
        }),
      ),
    [target.c, target.d, target.s, target.o],
  );
  const { data, error } = useLoad(fetchColumns);
  return (
    <>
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
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-sm">
            <caption className="mb-2 text-left font-semibold">{t("structure.columns")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="p-2">
                  {t("structure.name")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.type")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.nullable")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.default")}
                </th>
                <th scope="col" className="p-2">
                  {t("structure.comment")}
                </th>
              </tr>
            </thead>
            <tbody>
              {data.columns.map((c) => (
                <tr key={c.name} className="border-b border-line">
                  <th scope="row" className="p-2 font-mono font-normal break-all">
                    {c.name}
                    {c.primary_key && (
                      <span className="ml-2 text-xs text-muted">{t("data.pk")}</span>
                    )}
                  </th>
                  <td className="p-2 font-mono">{c.type}</td>
                  <td className="p-2">{c.nullable ? t("structure.yes") : t("structure.no")}</td>
                  <td className="p-2 font-mono break-all">
                    {c.generated ? t("data.generated") : c.default}
                  </td>
                  <td className="p-2 break-all">{c.comment}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
