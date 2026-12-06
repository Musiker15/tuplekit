// SPDX-License-Identifier: AGPL-3.0-only
// Import, export and SQL files against the sample database (schema "shop").
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

const sqlFile = (sql: string) => ({
  name: "script.sql",
  mimeType: "application/sql",
  buffer: Buffer.from(sql),
});

test("SQL file, CSV import and CSV export work end to end", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Transfer ${browserName}`;
  const database = await addConnection(page, conn);
  const table = `imported_${browserName}_${Date.now()}`;

  // Create a table by running an SQL file.
  await page
    .getByRole("navigation", { name: "Main navigation" })
    .getByRole("link", { name: "SQL editor" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "SQL editor" })).toBeVisible();
  await page.getByLabel("Connection", { exact: true }).selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");
  await page
    .getByLabel("SQL file")
    .setInputFiles(
      sqlFile(`-- setup\nCREATE TABLE shop.${table} (id int PRIMARY KEY, note text);\n`),
    );
  await page.getByRole("button", { name: "Run SQL file" }).click();
  await expect(page.getByText("1 statement ran.")).toBeVisible();
  const c = new URL(page.url()).searchParams.get("c") ?? "";

  // Import a CSV file with NULL and empty text.
  await page.goto(
    `explore?${new URLSearchParams({ c, d: database, s: "shop", o: table }).toString()}`,
  );
  await expect(page.getByRole("heading", { level: 1, name: table })).toBeVisible();
  await page.getByRole("button", { name: "Import" }).click();
  const dialog = page.getByRole("dialog", { name: `Import into ${table}` });
  const csv = 'id,note\r\n1,"say ""hi"""\r\n2,\r\n3,""\r\n';
  await dialog
    .getByLabel("File")
    .setInputFiles({ name: "rows.csv", mimeType: "text/csv", buffer: Buffer.from(csv) });
  if (browserName === "chromium") await expectAccessible(page, "import dialog");
  await dialog.getByRole("button", { name: "Import" }).click();
  await expect(page.getByText("3 rows imported.")).toBeVisible();
  const grid = page.getByRole("grid", { name: `Rows of ${table}` });
  await expect(grid.getByRole("gridcell", { name: 'say "hi"' })).toBeVisible();

  // Export it again: the file matches what went in.
  await page.getByRole("button", { name: "Export" }).click();
  const exp = page.getByRole("dialog", { name: `Export ${table}` });
  const downloading = page.waitForEvent("download");
  await exp.getByRole("link", { name: "Download" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toBe(`${table}.csv`);
  const path = await download.path();
  const { readFileSync } = await import("node:fs");
  expect(readFileSync(path, "utf8")).toBe(csv);

  // A broken file is refused with the line it breaks on.
  await page.getByRole("button", { name: "Import" }).click();
  const again = page.getByRole("dialog", { name: `Import into ${table}` });
  await again.getByLabel("File").setInputFiles({
    name: "bad.csv",
    mimeType: "text/csv",
    buffer: Buffer.from('id,note\n4,"open\n'),
  });
  await again.getByRole("button", { name: "Import" }).click();
  await expect(again.getByRole("alert")).toContainText("The file cannot be read.");
  await again.getByRole("button", { name: "Cancel" }).click();

  // Clean up with another SQL file.
  await page
    .getByRole("navigation", { name: "Main navigation" })
    .getByRole("link", { name: "SQL editor" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "SQL editor" })).toBeVisible();
  await page.getByLabel("Connection", { exact: true }).selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");
  await page.getByLabel("SQL file").setInputFiles(sqlFile(`DROP TABLE shop.${table};`));
  await page.getByRole("button", { name: "Run SQL file" }).click();
  await expect(page.getByText("1 statement ran.")).toBeVisible();
  // Failed requests are expected answers here; anything else is not.
  expect(errors.filter((e) => !e.startsWith("Failed to load resource"))).toEqual([]);
});
