// SPDX-License-Identifier: AGPL-3.0-only
// The data table against the sample data (dev/seed/postgres/01-sample.sql).
import { expect, test } from "@playwright/test";
import {
  addConnection,
  expectAccessible,
  openTable,
  ownerState,
  reloadForAxeInFirefox,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

test("data table pages, sorts, filters and changes rows with an SQL preview", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  const conn = `Data ${browserName}`;
  const database = await addConnection(page, conn);
  await openTable(page, conn, database, "customers");

  const grid = page.getByRole("grid", { name: "Rows of customers" });
  await expect(grid).toBeVisible();
  await expect(page.getByText("Rows 1 to 100").first()).toBeVisible();
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(page.getByText("Rows 101 to 200").first()).toBeVisible();

  // Sort by name.
  const nameHeader = grid.getByRole("columnheader", { name: /^name/ });
  await nameHeader.getByRole("button").click();
  await expect(nameHeader).toHaveAttribute("aria-sort", "ascending");
  await nameHeader.getByRole("button").click();
  await expect(nameHeader).toHaveAttribute("aria-sort", "descending");

  // Filter on the country.
  await page.getByText(/^Filter rows/).click();
  await page.getByRole("button", { name: "Add condition" }).click();
  await page.getByLabel("Column").selectOption("country");
  await page.getByLabel("Value", { exact: true }).fill("CH");
  await page.getByRole("button", { name: "Apply filter" }).click();
  await expect(page.getByText(/Filter rows \(1 filter active\)/)).toBeVisible();
  const countries = await grid.locator('[role="gridcell"][aria-colindex="4"]').allTextContents();
  expect(countries.length).toBeGreaterThan(0);
  expect(new Set(countries)).toEqual(new Set(["CH"]));

  if (browserName === "chromium") await expectAccessible(page, "data table");

  // Keyboard: into the first row, open it with Enter, change the name.
  await grid.locator('[role="gridcell"]').first().focus();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Edit row" });
  await expect(dialog).toBeVisible();
  const nameField = dialog.getByRole("group", { name: /^name/ }).getByLabel("Value");
  await nameField.fill(`Edited by ${browserName} ${Date.now()}`);
  await dialog.getByRole("button", { name: "Show SQL" }).click();
  await expect(dialog.locator("pre")).toContainText(
    'UPDATE "shop"."customers" SET "name" = CAST($1::text AS text) WHERE "id" =',
  );
  await dialog.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText("Row saved.")).toBeVisible();

  // Add a row; the generated id and the default timestamp stay with the database.
  const email = `e2e-${browserName}@example.com`;
  await page.getByRole("button", { name: "Add row" }).click();
  const add = page.getByRole("dialog", { name: "Add row" });
  await add.getByRole("group", { name: /^name/ }).getByLabel("Value").fill("New customer");
  await add
    .getByRole("group", { name: /^email/ })
    .getByLabel("Value")
    .fill(email);
  await add
    .getByRole("group", { name: /^country/ })
    .getByLabel("Value")
    .fill("AT");
  await add.getByRole("button", { name: "Show SQL" }).click();
  await expect(add.locator("pre")).toContainText(
    'INSERT INTO "shop"."customers" ("name", "email", "country")',
  );
  await add.getByRole("button", { name: "Add row" }).click();
  await expect(page.getByText("Row added.")).toBeVisible();

  // Find it and delete it.
  await page.getByLabel("Column").selectOption("email");
  await page.getByLabel("Value", { exact: true }).fill(email);
  await page.getByRole("button", { name: "Apply filter" }).click();
  const cell = grid.getByRole("gridcell", { name: email });
  await expect(cell).toBeVisible();
  await cell.dblclick();
  const edit = page.getByRole("dialog", { name: "Edit row" });
  await edit.getByRole("button", { name: "Delete row" }).click();
  await expect(edit.locator("pre")).toContainText('DELETE FROM "shop"."customers" WHERE "id" =');
  await edit.getByRole("button", { name: "Delete row" }).click();
  await expect(page.getByText("Row deleted.")).toBeVisible();
  await expect(page.getByText("No rows match.")).toBeVisible();

  await reloadForAxeInFirefox(page, browserName);
  await expectAccessible(page, "data tab after changes");
  expect(errors).toEqual([]);
});
