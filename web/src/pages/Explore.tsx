// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback } from "react";
import { useLocation } from "react-router";
import { api, call } from "../api/client";
import { Alert, PageHeader, Section } from "../components/ui";
import { type MessageId, useT } from "../i18n";
import { errorText } from "../lib/errors";
import { parseExplore } from "../lib/explore";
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
      <PageHeader title={ref.o} description={data?.object?.comment || undefined} />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && !data.object && <Alert>{t("explore.not_found")}</Alert>}
      {data?.object && (
        <Section title={t("explore.details")}>
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2">
            <dt className="text-muted">{t("explore.type")}</dt>
            <dd>{t(`object.type_${data.object.type}` as MessageId)}</dd>
            <dt className="text-muted">{t("explore.rows")}</dt>
            <dd>
              {data.object.estimated_rows >= 0
                ? t("explore.rows_estimate", { count: data.object.estimated_rows })
                : t("explore.rows_unknown")}
            </dd>
          </dl>
        </Section>
      )}
    </>
  );
}
