// SPDX-License-Identifier: AGPL-3.0-only
// Extensions of a PostgreSQL database and the partitions of a table.
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

// Extensions belong to the whole database, and the browsers share it, so
// each browser installs its own.
const extensionFor: Record<string, string> = {
  chromium: "hstore",
  firefox: "citext",
  webkit: "ltree",
};

test("installs and removes an extension and shows the partitions of a table", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  const conn = `Extensions ${browserName}`;
  const database = await addConnection(page, conn);
  const ext = extensionFor[browserName] ?? "hstore";
  const table = `e2e_pt_${browserName}_${Date.now()}`;

  // A partitioned table with one partition, made in the SQL editor.
  await page.goto("sql");
  await page.getByLabel("Connection").selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");
  const editor = page.getByRole("textbox", { name: "SQL for Query 1" });
  for (const sql of [
    `CREATE TABLE shop.${table} (id int, at date) PARTITION BY RANGE (at)`,
    `CREATE TABLE shop.${table}_2026 PARTITION OF shop.${table} FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')`,
  ]) {
    await editor.focus();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.insertText(sql);
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Run", exact: true }).click();
    await expect(page.getByText("Running…")).toBeHidden();
    await expect(page.getByText("Statement ran.").first()).toBeVisible();
  }

  // The extensions page is the last entry of a PostgreSQL database.
  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: "Extensions", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Extensions" })).toBeVisible();
  const c = new URL(page.url()).searchParams.get("c") ?? "";
  // plpgsql comes with every database.
  await expect(page.getByRole("rowheader", { name: "plpgsql", exact: true })).toBeVisible();
  await page.getByLabel("Search extensions").fill(ext);
  if (browserName === "chromium") await expectAccessible(page, "extensions page");

  // Installing shows the statement first.
  await page.getByRole("button", { name: `Install ${ext}`, exact: true }).click();
  const install = page.getByRole("dialog", { name: `Install ${ext}` });
  await install.getByLabel("Schema").selectOption("shop");
  await install.getByRole("button", { name: "Show SQL" }).click();
  await expect(install.locator("pre").first()).toContainText(
    `CREATE EXTENSION "${ext}" SCHEMA "shop"`,
  );
  if (browserName === "chromium") await expectAccessible(page, "install dialog");
  await install.getByRole("button", { name: "Install", exact: true }).click();
  await expect(install).toBeHidden();
  await expect(page.getByText("The extension was changed.")).toBeVisible();
  const installed = page.locator("section", {
    has: page.getByRole("heading", { level: 2, name: "Installed" }),
  });
  await expect(installed.getByRole("rowheader", { name: ext, exact: true })).toBeVisible();

  // Removing it again.
  await page.getByRole("button", { name: `Remove ${ext}`, exact: true }).click();
  const remove = page.getByRole("dialog", { name: `Remove ${ext}` });
  await expect(remove.locator("pre").first()).toContainText(`DROP EXTENSION "${ext}"`);
  await remove.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(remove).toBeHidden();
  await expect(installed.getByRole("rowheader", { name: ext, exact: true })).toHaveCount(0);

  // The structure tab of the partitioned table lists its partitions, and
  // each partition links back to its parent.
  await page.goto(`./explore?${new URLSearchParams({ c, d: database, s: "shop", o: table })}`);
  await page.getByRole("tab", { name: "Structure" }).click();
  await expect(page.getByText("RANGE (at)")).toBeVisible();
  const partitions = page.locator("section", {
    has: page.getByRole("heading", { level: 2, name: "Partitions" }),
  });
  await expect(
    partitions.getByText("FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')"),
  ).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "partitions");
  await partitions.getByRole("link", { name: `${table}_2026` }).click();
  await expect(page.getByRole("heading", { level: 1, name: `${table}_2026` })).toBeVisible();
  await page.getByRole("tab", { name: "Structure" }).click();
  await page.getByRole("link", { name: `shop.${table}` }).click();
  await expect(page.getByRole("heading", { level: 1, name: table })).toBeVisible();

  // Typing into the SQL editor trips the policy for inline styles, as in
  // the other editor tests.
  expect(errors.filter((e) => !/inline style/i.test(e))).toEqual([]);
});
