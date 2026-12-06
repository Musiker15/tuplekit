// SPDX-License-Identifier: AGPL-3.0-only
// Creates a table: name, columns, primary key and comment. Like every change
// of the designer, the SQL is shown before it runs.
import { useCallback, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { api, call } from "../api/client";
import { DesignDialog } from "../components/DesignDialog";
import {
  type ColumnSpec,
  ColumnFields,
  emptyColumn,
  type Engine,
} from "../components/StructureView";
import { Alert, Button, Field, PageHeader, Section } from "../components/ui";
import { useT } from "../i18n";
import { errorText } from "../lib/errors";
import { exploreHref, parseSchemaRef } from "../lib/explore";
import { useTreeRefresh } from "../lib/tree";
import { useLoad } from "../lib/useLoad";

export function NewTablePage() {
  const t = useT();
  const { search } = useLocation();
  const ref = parseSchemaRef(search);
  const navigate = useNavigate();
  const refreshTree = useTreeRefresh();
  const connId = ref?.c ?? "";
  const fetchConn = useCallback(
    () =>
      connId
        ? call(api.GET("/connections/{id}", { params: { path: { id: connId } } }))
        : Promise.resolve(null),
    [connId],
  );
  const { data: conn, error } = useLoad(fetchConn);
  const [name, setName] = useState("");
  const [comment, setComment] = useState("");
  const [columns, setColumns] = useState<ColumnSpec[]>([
    { ...emptyColumn(), name: "id", type: "bigint", nullable: false, identity: true },
  ]);
  const [primaryKey, setPrimaryKey] = useState<string[]>(["id"]);
  const [open, setOpen] = useState(false);

  if (!ref) return <PageHeader title={t("notfound.title")} description={t("notfound.intro")} />;
  const engine: Engine = conn?.engine === "mariadb" ? "mariadb" : "postgres";
  const where = [conn?.name ?? "…", ref.d, ...(ref.s ? [ref.s] : [])].join(" › ");

  const setColumn = (i: number, c: ColumnSpec) => {
    const old = columns[i]?.name ?? "";
    setColumns((list) => list.map((x, j) => (j === i ? c : x)));
    if (old !== c.name) setPrimaryKey((pk) => pk.map((p) => (p === old ? c.name : p)));
  };
  const togglePk = (col: string, on: boolean) =>
    setPrimaryKey((pk) =>
      on
        ? columns.map((c) => c.name).filter((n) => n === col || pk.includes(n))
        : pk.filter((n) => n !== col),
    );

  return (
    <>
      <PageHeader
        title={t("design.new_table")}
        description={t("design.new_table_intro", { where })}
      />
      {error !== null && <Alert>{errorText(t, error)}</Alert>}
      <Section title={t("design.table")}>
        <div className="flex flex-col gap-3">
          <Field
            label={t("design.table_name")}
            name="table-name"
            value={name}
            onChange={setName}
            required
          />
          <Field
            label={t("design.comment")}
            name="table-comment"
            value={comment}
            onChange={setComment}
          />
        </div>
      </Section>
      {columns.map((c, i) => (
        <Section key={i} title={t("design.column_n", { n: i + 1, name: c.name || "…" })}>
          <ColumnFields value={c} onChange={(v) => setColumn(i, v)} engine={engine} isNew />
          <label className="mt-3 flex items-center gap-2">
            <input
              type="checkbox"
              checked={primaryKey.includes(c.name)}
              disabled={!c.name}
              onChange={(e) => togglePk(c.name, e.target.checked)}
            />
            {t("design.in_primary_key")}
          </label>
          <Button
            variant="quiet"
            className="mt-2"
            isDisabled={columns.length === 1}
            onPress={() => {
              setColumns((list) => list.filter((_, j) => j !== i));
              setPrimaryKey((pk) => pk.filter((p) => p !== c.name));
            }}
          >
            {t("design.remove_column")}
          </Button>
        </Section>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button onPress={() => setColumns((list) => [...list, emptyColumn()])}>
          {t("design.add_column")}
        </Button>
        <Button variant="primary" onPress={() => setOpen(true)}>
          {t("design.create_table")}
        </Button>
      </div>
      {open && (
        <DesignDialog
          isOpen
          onOpenChange={setOpen}
          title={t("design.create_table")}
          target={{ c: ref.c, d: ref.d, s: ref.s, table: "" }}
          makeChange={() => ({ create: { name, comment, columns, primary_key: primaryKey } })}
          onApplied={(table) => {
            refreshTree();
            navigate(exploreHref({ c: ref.c, d: ref.d, s: ref.s, o: table }));
          }}
        >
          <p>{t("design.create_intro", { name })}</p>
        </DesignDialog>
      )}
    </>
  );
}
