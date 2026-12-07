// SPDX-License-Identifier: AGPL-3.0-only
// Database users and privileges against the e2e server, whose account may
// manage roles.
import { expect, type Page, test } from "@playwright/test";
import {
  account,
  addConnection,
  expectAccessible,
  freshCode,
  ownerState,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

/** Checks the SQL of a change, runs it and confirms with a TOTP code when asked. */
async function runChange(page: Page, title: string, sql: string | RegExp) {
  const dialog = page.getByRole("dialog", { name: title });
  await expect(dialog.locator("pre").first()).toContainText(sql);
  await dialog.getByRole("button", { name: "Run" }).click();
  const reauth = page.getByRole("dialog", { name: "Confirm it's you" });
  // Either the server asks for a fresh confirmation, or the change runs at
  // once and the dialog closes; both can happen quickly.
  await expect
    .poll(async () => (await reauth.isVisible()) || !(await dialog.isVisible()))
    .toBe(true);
  if (await reauth.isVisible().catch(() => false)) {
    await reauth
      .getByLabel("Code", { exact: true })
      .fill(await freshCode(account("owner").totpSecret ?? ""));
    await reauth.getByRole("button", { name: "Confirm with code" }).click();
  }
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Saved.")).toBeVisible();
}

test("database users: create a user, grant and revoke a privilege, delete it", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  const conn = `Accounts ${browserName}`;
  const database = await addConnection(page, conn);
  const user = `e2e_${browserName}_${Date.now()}`;

  // The object tree leads to the database users of a connection.
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: "Database users" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Database users" })).toBeVisible();

  // A new user: the password never shows up in the SQL.
  await page.getByRole("button", { name: "New user" }).click();
  const create = page.getByRole("dialog", { name: "New user" });
  await create.getByLabel("Name").fill(user);
  await create.getByLabel("Password").fill("e2e-secret-pw");
  await expect(create.getByText("Receives the privileges of the roles")).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "new database user");
  await create.getByRole("button", { name: "Show SQL" }).click();
  const preview = page.getByRole("dialog", { name: "New user" }).locator("pre").first();
  await expect(preview).toContainText(`PASSWORD '********'`);
  await expect(preview).not.toContainText("e2e-secret-pw");
  await runChange(page, "New user", `CREATE ROLE "${user}" WITH LOGIN`);
  await expect(page.getByRole("heading", { level: 2, name: new RegExp(user) })).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "database user");

  // Grant CONNECT on the database; the explanation stands next to it.
  const grant = page.getByRole("checkbox", { name: "CONNECT" });
  await expect(page.getByText("Connect to this database.")).toBeVisible();
  await grant.check();
  await page.getByRole("button", { name: "Grant privileges" }).click();
  await runChange(page, "Grant privileges", `GRANT CONNECT ON DATABASE "${database}" TO "${user}"`);
  const row = page.getByRole("row").filter({ hasText: "CONNECT" }).filter({ hasText: database });
  await expect(row).toBeVisible();

  // Revoke it again.
  await row.getByRole("button", { name: /^Revoke/ }).click();
  await runChange(page, "Revoke", `REVOKE CONNECT ON DATABASE "${database}" FROM "${user}"`);
  await expect(page.getByText("This account holds no privileges directly.")).toBeVisible();

  // Default privileges: tables the e2e account creates later in shop.
  await page.getByLabel("Applies to").selectOption("default_tables");
  await page.getByLabel("Role that creates the objects").fill("tuplekit");
  await page.getByLabel("Schema (empty for every schema)").fill("shop");
  await page.getByRole("checkbox", { name: "SELECT" }).check();
  if (browserName === "chromium") await expectAccessible(page, "default privileges");
  await page.getByRole("button", { name: "Grant privileges" }).click();
  await runChange(
    page,
    "Grant privileges",
    `ALTER DEFAULT PRIVILEGES FOR ROLE "tuplekit" IN SCHEMA "shop" GRANT SELECT ON TABLES TO "${user}"`,
  );
  const defaults = page.getByRole("row").filter({ hasText: "tuplekit → shop.*" });
  await expect(defaults).toBeVisible();
  await defaults.getByRole("button", { name: /^Revoke/ }).click();
  await runChange(
    page,
    "Revoke",
    `ALTER DEFAULT PRIVILEGES FOR ROLE "tuplekit" IN SCHEMA "shop" REVOKE SELECT ON TABLES FROM "${user}"`,
  );
  await expect(page.getByText("This account holds no privileges directly.")).toBeVisible();

  // Delete the user.
  await page.getByRole("button", { name: "Delete account" }).click();
  await runChange(page, "Delete account", `DROP ROLE "${user}"`);
  await expect(page.getByRole("button", { name: new RegExp(`^${user}`) })).toHaveCount(0);
  expect(errors).toEqual([]);
});
