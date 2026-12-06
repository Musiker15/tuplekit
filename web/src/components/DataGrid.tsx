// SPDX-License-Identifier: AGPL-3.0-only
// oxlint-disable jsx-a11y/prefer-tag-over-role -- a virtualized grid needs positioned rows; <tr> elements lose their table semantics when positioned, so the ARIA grid pattern uses divs with roles (see the WAI-ARIA APG grid examples).
// The data grid follows the ARIA grid pattern: one tab stop, arrow keys move
// between cells, Enter opens the row. Rows are virtualized, and every row and
// cell carries its position (aria-rowindex, aria-colindex), so screen readers
// announce row, column and sorting even for rows that are not rendered.
// Without onSort the grid shows a result that cannot be sorted on the server
// (SQL editor), and the headers are plain text.
import { type ColumnDef, createColumnHelper, tableFeatures, useTable } from "@tanstack/react-table";
import { useVirtualizer } from "@tanstack/react-virtual";
import { type KeyboardEvent, useEffect, useMemo, useRef, useState } from "react";
import { useT } from "../i18n";

/** A column as the grid needs it; table columns and SQL results both fit. */
export type GridColumn = { name: string; type: string; primary_key?: boolean };
export type GridRow = { index: number; cells: (string | null)[] };

const features = tableFeatures({});
const helper = createColumnHelper<typeof features, GridRow>();

const ROW_HEIGHT = 36;

function CellValue({ value, cut }: { value: string | null; cut: boolean }) {
  const t = useT();
  if (value === null) return <span className="text-muted italic">NULL</span>;
  return (
    <>
      {value}
      {cut && <span className="text-muted"> {t("data.truncated")}</span>}
    </>
  );
}

export function DataGrid({
  label,
  columns,
  rows,
  offset,
  hasMore,
  truncated,
  sorts,
  onSort,
  onOpenRow,
}: {
  label: string;
  columns: GridColumn[];
  rows: GridRow[];
  offset: number;
  hasMore: boolean;
  truncated: Set<string>;
  sorts?: { column: string; desc?: boolean }[];
  onSort?: (column: string) => void;
  onOpenRow?: (row: GridRow) => void;
}) {
  const t = useT();
  // Focus position; row -1 is the header row.
  const [pos, setPos] = useState({ r: -1, c: 0 });
  const [focusInside, setFocusInside] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const gridRef = useRef<HTMLDivElement>(null);

  const defs = useMemo<ColumnDef<typeof features, GridRow, unknown>[]>(
    () =>
      columns.map(
        (col, i) =>
          helper.accessor((row) => row.cells[i] ?? null, {
            id: String(i),
            header: col.name,
          }) as ColumnDef<typeof features, GridRow, unknown>,
      ),
    [columns],
  );
  const table = useTable<typeof features, GridRow>({ features, columns: defs, data: rows });

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => ROW_HEIGHT,
    overscan: 10,
  });

  // Move DOM focus to the active cell after it was rendered.
  useEffect(() => {
    if (!focusInside) return;
    const el = gridRef.current?.querySelector<HTMLElement>(`[data-cell="${pos.r}:${pos.c}"]`);
    el?.focus();
  }, [pos, focusInside]);

  const move = (r: number, c: number) => {
    const nr = Math.max(-1, Math.min(rows.length - 1, r));
    const nc = Math.max(0, Math.min(columns.length - 1, c));
    if (nr >= 0) virtualizer.scrollToIndex(nr, { align: "auto" });
    setPos({ r: nr, c: nc });
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const page = Math.max(1, Math.floor((scrollRef.current?.clientHeight ?? 360) / ROW_HEIGHT) - 1);
    const keys: Record<string, () => void> = {
      ArrowDown: () => move(pos.r + 1, pos.c),
      ArrowUp: () => move(pos.r - 1, pos.c),
      ArrowRight: () => move(pos.r, pos.c + 1),
      ArrowLeft: () => move(pos.r, pos.c - 1),
      Home: () => (e.ctrlKey ? move(0, 0) : move(pos.r, 0)),
      End: () =>
        e.ctrlKey ? move(rows.length - 1, columns.length - 1) : move(pos.r, columns.length - 1),
      PageDown: () => move(pos.r + page, pos.c),
      PageUp: () => move(pos.r - page, pos.c),
      Enter: () => {
        const col = columns[pos.c];
        if (pos.r === -1 && col) onSort?.(col.name);
        else if (pos.r >= 0 && onOpenRow && rows[pos.r]) onOpenRow(rows[pos.r] as GridRow);
      },
      " ": () => {
        const col = columns[pos.c];
        if (pos.r === -1 && col) onSort?.(col.name);
      },
    };
    const action = keys[e.key];
    if (action) {
      e.preventDefault();
      action();
    }
  };

  const sortOf = (name: string) => sorts?.find((s) => s.column === name);
  const template = `repeat(${columns.length}, minmax(10rem, 1fr))`;
  const header = table.getHeaderGroups()[0];
  const tableRows = table.getRowModel().rows;

  return (
    <div
      ref={gridRef}
      role="grid"
      tabIndex={-1}
      aria-label={label}
      aria-rowcount={hasMore ? -1 : offset + rows.length + 1}
      aria-colcount={columns.length}
      onKeyDown={onKeyDown}
      onFocus={() => setFocusInside(true)}
      onBlur={(e) => {
        if (!gridRef.current?.contains(e.relatedTarget as Node)) setFocusInside(false);
      }}
      className="rounded-md border border-line"
    >
      <div ref={scrollRef} className="max-h-[60vh] overflow-auto">
        <div role="rowgroup" className="sticky top-0 z-10 bg-surface">
          <div
            role="row"
            aria-rowindex={1}
            className="grid border-b border-line"
            style={{ gridTemplateColumns: template }}
          >
            {header?.headers.map((h, c) => {
              const col = columns[c] as GridColumn;
              const s = onSort ? sortOf(col.name) : undefined;
              const sortState = s ? (s.desc ? "descending" : "ascending") : "none";
              return (
                <div
                  key={h.id}
                  role="columnheader"
                  aria-colindex={c + 1}
                  aria-sort={onSort ? sortState : undefined}
                  data-cell={`-1:${c}`}
                  tabIndex={pos.r === -1 && pos.c === c ? 0 : -1}
                  onFocus={() => setPos({ r: -1, c })}
                  className={`truncate px-3 py-2 text-left text-sm font-semibold ${onSort ? "cursor-pointer" : ""}`}
                  title={`${col.name} (${col.type})`}
                >
                  {onSort ? (
                    <button
                      type="button"
                      tabIndex={-1}
                      onClick={() => onSort(col.name)}
                      className="font-semibold"
                    >
                      {col.name}
                    </button>
                  ) : (
                    col.name
                  )}
                  {col.primary_key && (
                    <span className="ml-1 text-xs font-normal text-muted">{t("data.pk")}</span>
                  )}
                  <span aria-hidden="true" className="ml-1">
                    {s ? (s.desc ? "▼" : "▲") : ""}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
        <div role="rowgroup" className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((v) => {
            const row = tableRows[v.index];
            if (!row) return null;
            return (
              <div
                key={row.id}
                role="row"
                aria-rowindex={offset + v.index + 2}
                className="absolute left-0 grid w-full border-b border-line hover:bg-surface"
                style={{
                  gridTemplateColumns: template,
                  height: ROW_HEIGHT,
                  transform: `translateY(${v.start}px)`,
                }}
                onDoubleClick={() => onOpenRow?.(row.original)}
              >
                {row.getAllCells().map((cell, c) => (
                  <div
                    key={cell.id}
                    role="gridcell"
                    aria-colindex={c + 1}
                    data-cell={`${v.index}:${c}`}
                    tabIndex={pos.r === v.index && pos.c === c ? 0 : -1}
                    onFocus={() => setPos({ r: v.index, c })}
                    className="truncate px-3 py-2 font-mono text-sm"
                  >
                    <CellValue
                      value={row.original.cells[c] ?? null}
                      cut={truncated.has(`${row.original.index}:${c}`)}
                    />
                  </div>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
