// SPDX-License-Identifier: AGPL-3.0-only
// Query analysis: the plan of a statement in the SQL editor and the list of
// costly statements in the server overview.
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

test("shows the plan of a statement as a diagram and a table", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Analysis ${browserName}`;
  const database = await addConnection(page, conn);
  await page.goto("sql");
  await page.getByLabel("Connection").selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");
  const editor = page.getByRole("textbox", { name: "SQL for Query 1" });
  await editor.focus();
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.insertText(
    "SELECT c.name, count(*) FROM shop.customers c JOIN shop.orders o ON o.customer_id = c.id GROUP BY c.name",
  );
  await page.keyboard.press("Escape");

  await page.getByRole("button", { name: "Show plan" }).click();
  const plan = page.getByRole("region", { name: "Query plan" });
  await expect(plan).toBeVisible();
  await expect(plan.getByText(/estimate, without running/)).toBeVisible();
  await plan.getByRole("tab", { name: "Table" }).click();
  await expect(plan.getByRole("rowheader").first()).toContainText("Level 1:");
  await expect(plan.getByRole("cell", { name: "orders" }).first()).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "query plan");

  await page.getByRole("button", { name: "Run and measure" }).click();
  await expect(plan.getByText(/ran and was measured/)).toBeVisible();
  await plan.getByRole("tab", { name: "Diagram" }).click();
  await expect(plan.getByText(/\d ms/).first()).toBeVisible();

  // The e2e server does not load pg_stat_statements; the overview says so.
  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: "Server overview" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "Statements" })).toBeVisible();
  await expect(
    page.getByText(/pg_stat_statements is not installed in this database/),
  ).toBeVisible();
  expect(errors.filter((e) => !/inline style/i.test(e))).toEqual([]);
});
