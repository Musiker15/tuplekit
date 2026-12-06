// SPDX-License-Identifier: AGPL-3.0-only
// Starting points for the definition editor.

export type DefinitionKind = "view" | "function" | "procedure" | "trigger" | "event";

/** The kinds the editor can write; events exist on MariaDB only. */
export function definitionKinds(engine: "postgres" | "mariadb"): DefinitionKind[] {
  const kinds: DefinitionKind[] = ["view", "function", "procedure", "trigger"];
  return engine === "mariadb" ? [...kinds, "event"] : kinds;
}

const templates: Record<"postgres" | "mariadb", Record<DefinitionKind, string>> = {
  postgres: {
    view: "CREATE VIEW new_view AS\nSELECT 1 AS id;\n",
    function:
      "CREATE FUNCTION new_function(x integer)\nRETURNS integer\nLANGUAGE sql\nAS $$\n  SELECT x + 1\n$$;\n",
    procedure: "CREATE PROCEDURE new_procedure()\nLANGUAGE sql\nAS $$\n  SELECT 1\n$$;\n",
    trigger:
      "CREATE TRIGGER new_trigger\nBEFORE INSERT ON some_table\nFOR EACH ROW\nEXECUTE FUNCTION some_function();\n",
    event: "",
  },
  mariadb: {
    view: "CREATE VIEW new_view AS\nSELECT 1 AS id;\n",
    function: "CREATE FUNCTION new_function(x INT)\nRETURNS INT DETERMINISTIC\nRETURN x + 1;\n",
    procedure: "CREATE PROCEDURE new_procedure()\nBEGIN\n  SELECT 1;\nEND;\n",
    trigger:
      "CREATE TRIGGER new_trigger\nBEFORE INSERT ON some_table\nFOR EACH ROW\nSET NEW.created_at = NOW();\n",
    event: "CREATE EVENT new_event\nON SCHEDULE EVERY 1 DAY\nDO\n  SELECT 1;\n",
  },
};

export function definitionTemplate(engine: "postgres" | "mariadb", kind: DefinitionKind): string {
  return templates[engine][kind];
}

/**
 * Turns the server's CREATE statement into one that replaces the object:
 * MariaDB and PostgreSQL triggers come without OR REPLACE.
 */
export function orReplace(sql: string): string {
  return sql.replace(/^(\s*CREATE\s+)(?!OR\s+REPLACE\b)/i, "$1OR REPLACE ");
}
