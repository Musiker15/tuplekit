// SPDX-License-Identifier: AGPL-3.0-only
// The table designer against the sample database (schema "shop").
import { expect, type Page, test } from "@playwright/test";
import {
  addConnection,
  expectAccessible,
  ownerState,
  reloadForAxeInFirefox,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

/** Runs a designer dialog: show the SQL, check it, run it. */
async function runDialog(page: Page, title: string, sql: string | RegExp) {
  const dialog = page.getByRole("dialog", { name: title });
  await dialog.getByRole("button", { name: "Show SQL" }).click();
  await expect(dialog.locator("pre").first()).toContainText(sql);
  await dialog.getByRole("button", { name: "Run" }).click();
  await expect(dialog).toBeHidden();
}

test("table designer creates, changes and drops a table with an SQL preview", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  const conn = `Design ${browserName}`;
  const database = await addConnection(page, conn);
  const table = `designed_${browserName}_${Date.now()}`;

  // Open "New table…" in the schema shop.
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: "shop", exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: "New table…" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "New table" })).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "new table");

  await page.getByLabel("Table name").fill(table);
  await page.getByRole("button", { name: "Add column" }).click();
  const second = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: /^Column 2/ }) });
  await second.getByLabel("Column name").fill("title");
  await second.getByLabel("Data type").fill("varchar(100)");
  await page.getByRole("button", { name: "Create table" }).click();
  await runDialog(page, "Create table", `CREATE TABLE "shop"."${table}"`);
  await expect(page.getByRole("heading", { level: 1, name: table })).toBeVisible();

  // Structure tab: add a column, an index and a check.
  await page.getByRole("tab", { name: "Structure" }).click();
  await page.getByRole("button", { name: "Add column" }).click();
  const add = page.getByRole("dialog", { name: "Add column" });
  await add.getByLabel("Column name").fill("price");
  await add.getByLabel("Data type").fill("numeric(10, 2)");
  await runDialog(page, "Add column", `ADD COLUMN "price" numeric(10, 2)`);
  await expect(page.getByRole("rowheader", { name: "price" })).toBeVisible();

  await page.getByRole("button", { name: "Add index" }).click();
  await page.getByRole("dialog", { name: "Add index" }).getByLabel("title").check();
  await runDialog(page, "Add index", `CREATE INDEX "${table}_title_idx"`);
  await expect(page.getByText(`${table}_title_idx`, { exact: true })).toBeVisible();

  await page.getByRole("button", { name: "Add CHECK constraint" }).click();
  const check = page.getByRole("dialog", { name: "Add CHECK constraint" });
  await check.getByLabel("Column", { exact: true }).selectOption("price");
  await check.getByLabel("Operator").selectOption("ge");
  await check.getByLabel("Value").fill("0");
  if (browserName === "chromium") await expectAccessible(page, "designer dialog");
  await runDialog(page, "Add CHECK constraint", `CHECK ("price" >= E'0')`);

  // A type with SQL in it is refused with a readable message.
  await page.getByRole("button", { name: "Add column" }).click();
  const bad = page.getByRole("dialog", { name: "Add column" });
  await bad.getByLabel("Column name").fill("x");
  await bad.getByLabel("Data type").fill("int; DROP TABLE x");
  await bad.getByRole("button", { name: "Show SQL" }).click();
  await expect(bad.getByRole("alert")).toContainText("This data type is not allowed");
  await bad.getByRole("button", { name: "Cancel" }).click();

  // Rename, then drop the table.
  await page.getByRole("button", { name: "Rename table" }).click();
  await page
    .getByRole("dialog", { name: "Rename table" })
    .getByLabel("New name")
    .fill(`${table}_x`);
  await runDialog(page, "Rename table", `RENAME TO "${table}_x"`);
  await expect(page.getByRole("heading", { level: 1, name: `${table}_x` })).toBeVisible();
  await reloadForAxeInFirefox(page, browserName);
  await page.getByRole("tab", { name: "Structure" }).click();
  await expectAccessible(page, "structure tab");
  // Dropping the table reloads the object tree; Firefox needs a fresh page
  // after axe before the tree renders again (see reloadForAxeInFirefox).
  await reloadForAxeInFirefox(page, browserName);
  await page.getByRole("tab", { name: "Structure" }).click();
  await page.getByRole("button", { name: "Drop table" }).click();
  await runDialog(page, "Drop table", `DROP TABLE "shop"."${table}_x"`);
  await expect(page.getByRole("heading", { level: 1 })).not.toHaveText(`${table}_x`);

  expect(errors.filter((e) => !e.startsWith("Failed to load resource"))).toEqual([]);
});
