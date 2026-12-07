// SPDX-License-Identifier: AGPL-3.0-only
// How a PostgreSQL table is partitioned: its key and partitions, or the
// table it is a partition of. Partitions are left out of the object tree,
// so this is where they are found.
import { useCallback } from "react";
import { Link } from "react-router";
import { api, call } from "../api/client";
import { useT } from "../i18n";
import { useBytes } from "../lib/bytes";
import { errorText } from "../lib/errors";
import { exploreHref, type ObjectRef } from "../lib/explore";
import { useLoad } from "../lib/useLoad";
import { Alert, Badge, Code, EmptyState, Section } from "./ui";

const th = "py-2 pr-3 text-left font-semibold";
const td = "py-2 pr-3 align-top";

export function Partitions({ target }: { target: ObjectRef }) {
  const t = useT();
  const bytes = useBytes();
  const { c, d, s, o } = target;
  const fetchPartitions = useCallback(
    () =>
      call(
        api.GET("/connections/{id}/partitions", {
          params: { path: { id: c }, query: { database: d, schema: s, table: o } },
        }),
      ),
    [c, d, s, o],
  );
  const { data, error } = useLoad(fetchPartitions);
  if (error !== null) return <Alert>{errorText(t, error)}</Alert>;
  if (!data || (!data.key && !data.parent)) return null;
  const link = (schema: string, name: string) => exploreHref({ c, d, s: schema, o: name });
  return (
    <>
      {data.parent && (
        <Section title={t("part.partition")}>
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-2">
            <dt className="text-muted">{t("part.of")}</dt>
            <dd className="break-all">
              {/* Empty when the parent is in a schema the user may not see. */}
              {data.parent.name ? (
                <Link
                  to={link(data.parent.schema, data.parent.name)}
                  className="text-accent underline"
                >
                  {data.parent.schema}.{data.parent.name}
                </Link>
              ) : (
                t("part.parent_hidden")
              )}
            </dd>
            <dt className="text-muted">{t("part.bound")}</dt>
            <dd>
              <Code>{data.parent.bound}</Code>
            </dd>
          </dl>
        </Section>
      )}
      {data.key && (
        <Section title={t("part.title")}>
          <p className="mb-4">
            {t("part.key")} <Code>{data.key}</Code>
          </p>
          {data.partitions.length === 0 ? (
            <EmptyState title={t("part.none")}>{t("part.none_hint")}</EmptyState>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="border-b border-line">
                    <th scope="col" className={th}>
                      {t("part.name")}
                    </th>
                    <th scope="col" className={th}>
                      {t("part.bound")}
                    </th>
                    <th scope="col" className={th}>
                      {t("part.rows")}
                    </th>
                    <th scope="col" className={th}>
                      {t("part.size")}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {data.partitions.map((p) => (
                    <tr key={`${p.schema}.${p.name}`} className="border-b border-line">
                      <th scope="row" className={`${td} text-left font-normal break-all`}>
                        <Link to={link(p.schema, p.name)} className="text-accent underline">
                          {p.schema === s ? p.name : `${p.schema}.${p.name}`}
                        </Link>
                        {p.partitioned && (
                          <span className="ml-2">
                            <Badge>{t("part.partitioned")}</Badge>
                          </span>
                        )}
                      </th>
                      <td className={td}>
                        <Code>{p.bound}</Code>
                      </td>
                      <td className={`${td} whitespace-nowrap`}>
                        {p.estimated_rows >= 0
                          ? t("explore.rows_estimate", { count: p.estimated_rows })
                          : t("explore.rows_unknown")}
                      </td>
                      <td className={`${td} whitespace-nowrap`}>
                        {p.size_bytes >= 0 ? bytes(p.size_bytes) : t("part.size_unknown")}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {data.more && <p className="mt-3 text-muted">{t("part.more")}</p>}
            </div>
          )}
        </Section>
      )}
    </>
  );
}
