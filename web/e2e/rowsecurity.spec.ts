// SPDX-License-Identifier: AGPL-3.0-only
// Row-level security from the Structure tab, a policy written in the SQL
// editor, and the pg_hba.conf rules on the configuration page.
import { expect, type Page, test } from "@playwright/test";
import {
  account,
  addConnection,
  expectAccessible,
  freshCode,
  openTable,
  ownerState,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

// The browsers share the server, so each works on its own table. The e2e
// account is a superuser, which row-level security never holds back.
const tableFor: Record<string, string> = {
  chromium: "customers",
  firefox: "orders",
  webkit: "products",
};

/** Runs the previewed change and confirms with a TOTP code when asked. */
async function change(page: Page, title: string, sql: string) {
  const dialog = page.getByRole("dialog", { name: title });
  await expect(dialog.locator("pre").first()).toContainText(sql);
  await dialog.getByRole("button", { name: "Change" }).click();
  const reauth = page.getByRole("dialog", { name: "Confirm it's you" });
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
  await expect(page.getByText("Row-level security changed.")).toBeVisible();
}

test("switches row-level security, adds and deletes a policy", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `RLS ${browserName}`;
  const table = tableFor[browserName] ?? "customers";
  const database = await addConnection(page, conn);
  await openTable(page, conn, database, table);
  await page.getByRole("tab", { name: "Structure" }).click();
  const section = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { level: 2, name: "Row-level security" }) });
  await expect(section.getByText(/^Off: every role/)).toBeVisible();

  await section.getByRole("button", { name: "Switch on" }).click();
  if (browserName === "chromium") await expectAccessible(page, "row-level security dialog");
  await change(page, "Switch on", `ALTER TABLE "shop"."${table}" ENABLE ROW LEVEL SECURITY`);
  await expect(section.getByText(/^On: the policies decide/)).toBeVisible();

  // A new policy is written in the SQL editor from a template.
  await section.getByRole("button", { name: "New policy in the SQL editor" }).click();
  await expect(page).toHaveURL(/\/sql\?/);
  await expect(page.getByRole("heading", { level: 1, name: "SQL editor" })).toBeVisible();
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await expect(page.getByText(/^(?:Statement ran\.|\d+ rows? changed\.)/).first()).toBeVisible();

  await page.goBack();
  await expect(page.getByRole("heading", { level: 1, name: table })).toBeVisible();
  await page.getByRole("tab", { name: "Structure" }).click();
  const policy = section
    .getByRole("row")
    .filter({ has: page.getByRole("rowheader", { name: "new_policy" }) });
  await expect(policy).toContainText("SELECT");
  await expect(policy).toContainText("Permissive (OR)");
  if (browserName === "chromium") await expectAccessible(page, "row-level security");

  await section.getByRole("button", { name: "Delete policy new_policy" }).click();
  await change(page, "Delete policy new_policy", `DROP POLICY "new_policy" ON "shop"."${table}"`);
  await expect(section.getByRole("rowheader", { name: "new_policy" })).toHaveCount(0);

  await section.getByRole("button", { name: "Switch off" }).click();
  await change(page, "Switch off", `ALTER TABLE "shop"."${table}" DISABLE ROW LEVEL SECURITY`);
  await expect(section.getByText(/^Off: every role/)).toBeVisible();
  expect(errors).toEqual([]);
});

test("shows the pg_hba.conf rules", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `HBA ${browserName}`;
  await addConnection(page, conn);
  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: "Configuration", exact: true }).click();
  const hba = page.locator("section").filter({
    has: page.getByRole("heading", { level: 2, name: "Client authentication (pg_hba.conf)" }),
  });
  await expect(hba.getByRole("columnheader", { name: "Method" })).toBeVisible();
  await expect(hba.getByRole("row").nth(1)).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "pg_hba.conf rules");
  expect(errors).toEqual([]);
});
