// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import type { Session } from "./api/client";
import { canUseSqlEditor } from "./session";

type Role = { role: string; connection_id?: string; database?: string; schema?: string };

const session = (...roles: Role[]) =>
  ({
    authenticated: true,
    setup_required: false,
    oidc: false,
    permissions: [],
    user: { roles: roles.map((r, i) => ({ id: String(i), source: "local", ...r })) },
  }) as unknown as Session;

describe("SQL editor access", () => {
  it("needs a role on the whole database on PostgreSQL", () => {
    expect(
      canUseSqlEditor(
        session({ role: "viewer", connection_id: "c", database: "shop" }),
        "c",
        "postgres",
        "shop",
      ),
    ).toBe(true);
    expect(
      canUseSqlEditor(
        session({ role: "developer", connection_id: "c", database: "shop", schema: "public" }),
        "c",
        "postgres",
        "shop",
      ),
    ).toBe(false);
    expect(
      canUseSqlEditor(
        session({ role: "viewer", connection_id: "c", database: "other" }),
        "c",
        "postgres",
        "shop",
      ),
    ).toBe(false);
    expect(
      canUseSqlEditor(session({ role: "editor", connection_id: "c" }), "c", "postgres", "shop"),
    ).toBe(true);
    expect(canUseSqlEditor(session({ role: "admin" }), "c", "postgres", "shop")).toBe(true);
  });

  it("needs a role on the whole connection on MariaDB", () => {
    expect(
      canUseSqlEditor(
        session({ role: "viewer", connection_id: "c", database: "shop" }),
        "c",
        "mariadb",
        "shop",
      ),
    ).toBe(false);
    expect(
      canUseSqlEditor(session({ role: "viewer", connection_id: "c" }), "c", "mariadb", "shop"),
    ).toBe(true);
  });

  it("counts any role that covers the database", () => {
    expect(
      canUseSqlEditor(
        session(
          { role: "developer", connection_id: "c", database: "shop", schema: "public" },
          { role: "viewer", connection_id: "c", database: "shop" },
        ),
        "c",
        "postgres",
        "shop",
      ),
    ).toBe(true);
    expect(canUseSqlEditor(session({ role: "owner" }), "c", "mariadb", "shop")).toBe(true);
  });

  it("ignores roles on other connections and roles without data rights", () => {
    expect(
      canUseSqlEditor(session({ role: "viewer", connection_id: "x" }), "c", "postgres", "shop"),
    ).toBe(false);
    expect(canUseSqlEditor(session({ role: "auditor" }), "c", "postgres", "shop")).toBe(false);
    expect(canUseSqlEditor(session(), "c", "postgres", "shop")).toBe(false);
  });
});
