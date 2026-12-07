// SPDX-License-Identifier: AGPL-3.0-only
// A query plan as a tree with bars for where cost or time goes, and the
// same steps as a table, which screen readers and keyboards read easily.
import { useId, useState } from "react";
import { useIntl } from "react-intl";
import { Tab, TabList, TabPanel, Tabs } from "react-aria-components";
import { useT } from "../i18n";
import { flatten, type PlanNode } from "../lib/plan";

/**
 * The share of the whole that a step takes, for its bar: of the measured
 * time, else of the root's estimated cost, else (MariaDB before 11 reports
 * no cost) of the estimated rows.
 */
function shareOf(node: PlanNode, root: PlanNode, totalTime: number, totalRows: number): number {
  if (totalTime > 0) return (node.time ?? 0) / totalTime;
  if (root.cost) return (node.cost ?? 0) / root.cost;
  if (totalRows > 0) return (node.rows ?? 0) / totalRows;
  return 0;
}

function Bar({ share }: { share: number }) {
  return (
    <span aria-hidden="true" className="inline-block h-2 w-24 rounded bg-surface align-middle">
      <span
        className="block h-2 rounded bg-accent"
        // A width from data cannot be a Tailwind class. React sets it
        // through the CSSOM, which the content security policy allows.
        style={{ width: `${Math.round(Math.min(1, share) * 100)}%` }}
      />
    </span>
  );
}

function Node({
  node,
  root,
  totalTime,
  totalRows,
}: {
  node: PlanNode;
  root: PlanNode;
  totalTime: number;
  totalRows: number;
}) {
  const t = useT();
  const intl = useIntl();
  const n = (v: number | null, digits = 2) =>
    v === null ? "" : intl.formatNumber(v, { maximumFractionDigits: digits });
  const share = shareOf(node, root, totalTime, totalRows);
  return (
    <li className="mt-1">
      <details open>
        <summary className="cursor-pointer">
          <span className="font-semibold">{node.operation}</span>
          {node.object && <span className="ml-2 font-mono break-all">{node.object}</span>}
          <span className="ml-2 text-sm text-muted">
            {[
              node.cost !== null ? t("plan.cost", { value: n(node.cost) }) : "",
              node.rows !== null ? t("plan.rows", { value: n(node.rows, 0) }) : "",
              node.actualRows !== null
                ? t("plan.actual_rows", { value: n(node.actualRows, 0) })
                : "",
              node.time !== null ? t("plan.time", { value: n(node.time, 3) }) : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
          <span className="ml-2">
            <Bar share={share} />
          </span>
          <span className="ml-1 text-sm text-muted">
            {intl.formatNumber(share, { style: "percent", maximumFractionDigits: 0 })}
          </span>
        </summary>
        {node.details.length > 0 && (
          <dl className="ml-6 grid grid-cols-[max-content_1fr] gap-x-4 text-sm">
            {node.details.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-muted">{k}</dt>
                <dd className="font-mono break-all">{v}</dd>
              </div>
            ))}
          </dl>
        )}
        {node.children.length > 0 && (
          <ul className="ml-4 border-l border-line pl-3">
            {node.children.map((c, i) => (
              <Node key={i} node={c} root={root} totalTime={totalTime} totalRows={totalRows} />
            ))}
          </ul>
        )}
      </details>
    </li>
  );
}

export function PlanView({ plan, analyzed }: { plan: PlanNode; analyzed: boolean }) {
  const t = useT();
  const intl = useIntl();
  const uid = useId();
  const [tab, setTab] = useState<string>("tree");
  const steps = flatten(plan);
  const totalTime = steps.reduce((s, x) => s + (x.node.time ?? 0), 0);
  const totalRows = steps.reduce((s, x) => s + (x.node.rows ?? 0), 0);
  const n = (v: number | null, digits = 2) =>
    v === null ? "" : intl.formatNumber(v, { maximumFractionDigits: digits });
  const th = "py-2 pr-3 text-left font-semibold";
  const td = "py-2 pr-3 align-top";
  return (
    <section aria-labelledby={`${uid}-title`} className="rounded-lg border border-line p-4">
      <h2 id={`${uid}-title`} className="mb-1 font-semibold">
        {t("plan.title")}
      </h2>
      <p className="mb-3 text-sm text-muted">
        {analyzed ? t("plan.intro_analyzed") : t("plan.intro_estimated")}
      </p>
      <Tabs selectedKey={tab} onSelectionChange={(k) => setTab(String(k))}>
        <TabList aria-label={t("plan.views")} className="mb-3 flex gap-1 border-b border-line">
          {(["tree", "table"] as const).map((id) => (
            <Tab
              key={id}
              id={id}
              className="-mb-px cursor-pointer border-b-2 border-transparent px-4 py-2 outline-none data-[focus-visible]:outline-3 data-[focus-visible]:outline-focus data-[selected]:border-accent data-[selected]:font-semibold"
            >
              {t(id === "tree" ? "plan.tree" : "plan.table")}
            </Tab>
          ))}
        </TabList>
        <TabPanel id="tree">
          <ul>
            <Node node={plan} root={plan} totalTime={totalTime} totalRows={totalRows} />
          </ul>
        </TabPanel>
        <TabPanel id="table">
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <caption className="sr-only">{t("plan.title")}</caption>
              <thead>
                <tr className="border-b border-line">
                  <th scope="col" className={th}>
                    {t("plan.step")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.object")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_cost")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_rows")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_actual_rows")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_time")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_share")}
                  </th>
                  <th scope="col" className={th}>
                    {t("plan.col_details")}
                  </th>
                </tr>
              </thead>
              <tbody>
                {steps.map(({ node, depth }, i) => (
                  <tr key={i} className="border-b border-line">
                    <th scope="row" className={`${td} text-left font-normal`}>
                      <span className="text-muted">{t("plan.level", { level: depth + 1 })} </span>
                      {node.operation}
                    </th>
                    <td className={`${td} font-mono break-all`}>{node.object}</td>
                    <td className={td}>{n(node.cost)}</td>
                    <td className={td}>{n(node.rows, 0)}</td>
                    <td className={td}>{n(node.actualRows, 0)}</td>
                    <td className={td}>{n(node.time, 3)}</td>
                    <td className={td}>
                      {intl.formatNumber(shareOf(node, plan, totalTime, totalRows), {
                        style: "percent",
                        maximumFractionDigits: 0,
                      })}
                    </td>
                    <td className={`${td} font-mono break-all`}>
                      {node.details.map(([k, v]) => `${k}: ${v}`).join("; ")}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </TabPanel>
      </Tabs>
    </section>
  );
}
