// SPDX-License-Identifier: AGPL-3.0-only
// The rules of pg_hba.conf as the PostgreSQL server read them: who may
// connect from where, and how they sign in. Read-only; the file lives on
// the server's host.
import { useCallback } from "react";
import { api, call, type Schemas } from "../api/client";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";
import { useLoad } from "../lib/useLoad";
import { Alert, Section } from "./ui";

type Rules = { available: boolean; rules: Schemas["HBARule"][] };

const list = (l: string[]) => l.join(", ");

export function HBARules({ c }: { c: string }) {
  const t = useT();
  const fetchRules = useCallback(
    () => call(api.GET("/connections/{id}/config/hba", { params: { path: { id: c } } })),
    [c],
  );
  const { data, error } = useLoad<Rules>(fetchRules);
  const th = "py-2 pr-3 text-left font-semibold";
  const td = "py-2 pr-3 align-top";
  return (
    <Section title={t("hba.title")} description={t("hba.intro")}>
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      {data && !data.available && <Alert tone="warning">{t("hba.unavailable")}</Alert>}
      {data?.available && data.rules.length === 0 && <p className="text-muted">{t("hba.none")}</p>}
      {data?.available && data.rules.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <caption className="sr-only">{t("hba.title")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className={th}>
                  {t("hba.col_line")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_type")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_databases")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_users")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_address")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_method")}
                </th>
                <th scope="col" className={th}>
                  {t("hba.col_options")}
                </th>
              </tr>
            </thead>
            <tbody>
              {data.rules.map((r) => (
                <tr key={`${r.file}:${r.line}`} className="border-b border-line">
                  <th scope="row" className={`${td} text-left font-normal`}>
                    {r.line}
                    {r.error && (
                      <span className="block text-danger">
                        {t("hba.error", { error: r.error })}
                      </span>
                    )}
                  </th>
                  <td className={`${td} font-mono`}>{r.type}</td>
                  <td className={`${td} font-mono break-all`}>{list(r.databases)}</td>
                  <td className={`${td} font-mono break-all`}>{list(r.users)}</td>
                  <td className={`${td} font-mono break-all`}>
                    {r.netmask ? `${r.address} / ${r.netmask}` : r.address}
                  </td>
                  <td className={`${td} font-mono`}>{r.method}</td>
                  <td className={`${td} font-mono break-all`}>{list(r.options)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Section>
  );
}
