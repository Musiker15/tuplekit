// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useEffect, useState } from "react";
import { Form } from "react-aria-components";
import { apiBase, api, call, type AuditEntry, type Schemas } from "../api/client";
import {
  Alert,
  Badge,
  Button,
  EmptyState,
  Field,
  PageHeader,
  SelectField,
  Status,
} from "../components/ui";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";

const pageSize = 50;

function ResultBadge({ result }: { result: AuditEntry["result"] }) {
  const t = useT();
  const tone = result === "success" ? "success" : result === "denied" ? "warning" : "danger";
  return <Badge tone={tone}>{t(`audit.result_${result}`)}</Badge>;
}

export function AuditPage() {
  const t = useT();
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [more, setMore] = useState(false);
  const [action, setAction] = useState("");
  const [result, setResult] = useState("");
  const [applied, setApplied] = useState({ action: "", result: "" });
  const [error, setError] = useState("");
  const [verify, setVerify] = useState<Schemas["VerifyResult"] | null>(null);

  const fetchPage = useCallback(
    async (before?: number) => {
      const query: Record<string, string | number> = { limit: pageSize };
      if (before) query.before = before;
      if (applied.action) query.action = applied.action;
      if (applied.result) query.result = applied.result;
      return call(api.GET("/audit", { params: { query } }));
    },
    [applied],
  );

  useEffect(() => {
    let active = true;
    fetchPage()
      .then((list) => {
        if (!active) return;
        setEntries(list);
        setMore(list.length === pageSize);
      })
      .catch((e) => active && setError(errorText(t, e)));
    return () => {
      active = false;
    };
  }, [fetchPage, t]);

  const loadMore = async () => {
    const last = entries.at(-1);
    if (!last) return;
    try {
      const list = await fetchPage(last.seq);
      setEntries((s) => [...s, ...list]);
      setMore(list.length === pageSize);
    } catch (e) {
      setError(errorText(t, e));
    }
  };

  const runVerify = async () => {
    setVerify(null);
    try {
      setVerify(await call(api.GET("/audit/verify")));
    } catch (e) {
      setError(errorText(t, e));
    }
  };

  return (
    <>
      <PageHeader
        title={t("audit.title")}
        description={t("audit.intro")}
        actions={
          <>
            <Button onPress={runVerify}>{t("audit.verify")}</Button>
            <a
              href={`${apiBase}/audit/export`}
              className="inline-flex min-h-10 items-center rounded-md border border-control bg-raised px-4 py-2 text-sm font-medium text-fg hover:bg-surface"
              download
            >
              {t("audit.export")}
            </a>
          </>
        }
      />
      {verify &&
        (verify.ok ? (
          <Status>{t("audit.verify_ok", { count: verify.checked })}</Status>
        ) : (
          <Alert>{t("audit.verify_broken", { seq: verify.broken_at })}</Alert>
        ))}
      {error && <Alert>{error}</Alert>}
      <Form
        onSubmit={(e) => {
          e.preventDefault();
          setApplied({ action: action.trim(), result });
        }}
        className="mb-6 flex flex-wrap items-end gap-4"
        aria-label={t("audit.filter")}
      >
        <Field
          label={t("audit.action")}
          description={t("audit.action_hint")}
          name="action"
          value={action}
          onChange={setAction}
        />
        <SelectField
          id="result"
          label={t("audit.result")}
          value={result}
          onChange={setResult}
          options={[
            { value: "", label: t("audit.result_all") },
            { value: "success", label: t("audit.result_success") },
            { value: "denied", label: t("audit.result_denied") },
            { value: "error", label: t("audit.result_error") },
          ]}
        />
        <Button type="submit">{t("audit.apply")}</Button>
      </Form>
      {entries.length === 0 ? (
        <EmptyState title={t("audit.empty")} />
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-sm">
            <caption className="sr-only">{t("audit.title")}</caption>
            <thead>
              <tr className="border-b border-line">
                <th scope="col" className="p-2">
                  {t("audit.time")}
                </th>
                <th scope="col" className="p-2">
                  {t("audit.user")}
                </th>
                <th scope="col" className="p-2">
                  {t("audit.action")}
                </th>
                <th scope="col" className="p-2">
                  {t("audit.target")}
                </th>
                <th scope="col" className="p-2">
                  {t("audit.result")}
                </th>
                <th scope="col" className="p-2">
                  {t("audit.ip")}
                </th>
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={e.seq} className="border-b border-line align-top">
                  <td className="p-2 whitespace-nowrap">
                    <time dateTime={e.time}>{new Date(e.time).toLocaleString()}</time>
                  </td>
                  <td className="p-2 break-all">{e.username || "–"}</td>
                  <th scope="row" className="p-2 font-mono font-normal">
                    {e.action}
                  </th>
                  <td className="p-2 break-all">
                    {e.target}
                    {e.statement && (
                      <span className="block font-mono text-muted">{e.statement}</span>
                    )}
                  </td>
                  <td className="p-2">
                    <ResultBadge result={e.result} />
                  </td>
                  <td className="p-2 font-mono">{e.ip}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {more && (
        <div className="mt-4">
          <Button onPress={loadMore}>{t("audit.more")}</Button>
        </div>
      )}
    </>
  );
}
