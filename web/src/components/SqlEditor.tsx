// SPDX-License-Identifier: AGPL-3.0-only
// The SQL input, built on CodeMirror 6. Tab is left to the browser, so the
// editor never traps keyboard focus: Tab and Shift+Tab move on to the next
// control, and Ctrl+Enter (Cmd+Enter) runs the statement. Completion comes
// from the tables and columns of the selected database.
//
// The editor lives in a shadow root. CodeMirror injects its styles at run
// time; in a document it would add a <style> element, which the Content
// Security Policy blocks, while in a shadow root it uses constructed style
// sheets, which the policy allows. The design tokens are CSS variables and
// reach into the shadow root. ID references do not cross it, so the hint is
// passed as text (aria-description).
import {
  autocompletion,
  closeBrackets,
  closeBracketsKeymap,
  completionKeymap,
} from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { MariaSQL, PostgreSQL, type SQLNamespace, sql } from "@codemirror/lang-sql";
import {
  bracketMatching,
  HighlightStyle,
  indentOnInput,
  syntaxHighlighting,
} from "@codemirror/language";
import { highlightSelectionMatches, searchKeymap } from "@codemirror/search";
import {
  Compartment,
  EditorState,
  Prec,
  Transaction,
  type TransactionSpec,
} from "@codemirror/state";
import {
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightSpecialChars,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { useEffect, useRef } from "react";

// Colors come from the design tokens, which meet 4.5:1 in every theme.
const highlight = HighlightStyle.define([
  { tag: tags.keyword, color: "var(--tk-accent)", fontWeight: "600" },
  { tag: [tags.string, tags.special(tags.string)], color: "var(--tk-success)" },
  { tag: [tags.number, tags.bool, tags.null], color: "var(--tk-warning)" },
  {
    tag: [tags.comment, tags.lineComment, tags.blockComment],
    color: "var(--tk-muted)",
    fontStyle: "italic",
  },
  { tag: [tags.typeName, tags.standard(tags.name)], color: "var(--tk-danger)" },
]);

const theme = EditorView.theme({
  "&": {
    backgroundColor: "var(--tk-raised)",
    color: "var(--tk-fg)",
    border: "1px solid var(--tk-control)",
    borderRadius: "6px",
    fontSize: "0.875rem",
  },
  "&.cm-focused": { outline: "3px solid var(--tk-focus)", outlineOffset: "2px" },
  ".cm-content": {
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
    minHeight: "10rem",
  },
  ".cm-gutters": {
    backgroundColor: "var(--tk-surface)",
    color: "var(--tk-muted)",
    borderRight: "1px solid var(--tk-border)",
  },
  ".cm-activeLine": { backgroundColor: "var(--tk-accent-soft)" },
  ".cm-cursor": { borderLeftColor: "var(--tk-fg)" },
  ".cm-specialChar": { color: "var(--tk-danger)" },
  "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection": {
    backgroundColor: "var(--tk-accent-soft)",
  },
  ".cm-tooltip": {
    backgroundColor: "var(--tk-raised)",
    color: "var(--tk-fg)",
    border: "1px solid var(--tk-control)",
  },
  ".cm-tooltip-autocomplete ul li[aria-selected]": {
    backgroundColor: "var(--tk-accent)",
    color: "var(--tk-on-accent)",
  },
});

/**
 * Browsers and word processors insert non-breaking spaces (U+00A0), and
 * PostgreSQL reads them as part of a name: SELECT, U+00A0, id is one
 * identifier. Typed or pasted ones become normal spaces. The length stays
 * the same, so the selection stays valid.
 */
const NBSP = "\u00a0";
export const plainSpaces = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged) return tr;
  let found = false;
  tr.changes.iterChanges((_fa, _ta, _fb, _tb, text) => {
    if (text.toString().includes(NBSP)) found = true;
  });
  if (!found) return tr;
  const changes: { from: number; to: number; insert: string }[] = [];
  tr.changes.iterChanges((from, to, _fb, _tb, text) => {
    changes.push({ from, to, insert: text.toString().replaceAll(NBSP, " ") });
  });
  const userEvent = tr.annotation(Transaction.userEvent);
  const spec: TransactionSpec = {
    changes,
    selection: tr.selection,
    effects: tr.effects,
    scrollIntoView: tr.scrollIntoView,
  };
  if (userEvent) spec.userEvent = userEvent;
  return spec;
});

export type Engine = "postgres" | "mariadb";

function language(engine: Engine, schema: SQLNamespace) {
  return sql({
    dialect: engine === "mariadb" ? MariaSQL : PostgreSQL,
    schema,
    upperCaseKeywords: true,
  });
}

export function SqlEditor({
  id,
  label,
  description,
  initial,
  engine,
  schema,
  onChange,
  onRun,
}: {
  id: string;
  label: string;
  description?: string;
  initial: string;
  engine: Engine;
  schema: SQLNamespace;
  onChange: (sql: string) => void;
  onRun: () => void;
}) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const lang = useRef(new Compartment());
  // The latest callbacks, so the editor does not need to be rebuilt.
  const handlers = useRef({ onChange, onRun });
  useEffect(() => {
    handlers.current = { onChange, onRun };
  });

  // Text and labels at mount time. The editor is built once, so later
  // changes of these props would be ignored anyway.
  const start = useRef({ initial, label, id, description });

  useEffect(() => {
    const el = host.current;
    if (!el) return;
    const shadow = el.shadowRoot ?? el.attachShadow({ mode: "open" });
    const { initial: doc, label: name, id: elementId, description: hint } = start.current;
    const attrs: Record<string, string> = { "aria-label": name, id: elementId };
    if (hint) attrs["aria-description"] = hint;
    const v = new EditorView({
      root: shadow,
      parent: shadow,
      state: EditorState.create({
        doc,
        extensions: [
          lineNumbers(),
          highlightSpecialChars({ addSpecialChars: new RegExp(NBSP) }),
          plainSpaces,
          history(),
          drawSelection(),
          indentOnInput(),
          bracketMatching(),
          closeBrackets(),
          autocompletion(),
          highlightActiveLine(),
          highlightSelectionMatches(),
          syntaxHighlighting(highlight),
          lang.current.of([]),
          Prec.highest(
            keymap.of([
              {
                key: "Mod-Enter",
                run: () => {
                  handlers.current.onRun();
                  return true;
                },
              },
            ]),
          ),
          // No indentWithTab: Tab must leave the editor.
          keymap.of([
            ...closeBracketsKeymap,
            ...defaultKeymap,
            ...searchKeymap,
            ...historyKeymap,
            ...completionKeymap,
          ]),
          EditorView.lineWrapping,
          EditorView.contentAttributes.of(attrs),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) handlers.current.onChange(u.state.doc.toString());
          }),
          theme,
        ],
      }),
    });
    view.current = v;
    return () => {
      v.destroy();
      view.current = null;
    };
  }, []);

  // New completion data or another engine reconfigures the language only.
  useEffect(() => {
    view.current?.dispatch({ effects: lang.current.reconfigure(language(engine, schema)) });
  }, [engine, schema]);

  // data-sql-editor lets the browser tests tell CSP reports from inside the
  // editor apart: when several lines are replaced, the browser's own editing
  // code may try to write a style attribute, which the policy blocks before
  // CodeMirror redraws the lines from its document.
  return <div ref={host} data-sql-editor="" />;
}
