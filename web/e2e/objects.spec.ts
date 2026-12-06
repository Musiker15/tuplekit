// SPDX-License-Identifier: AGPL-3.0-only
// Functions and sequences in the object tree, with definition and deleting.
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

test("object tree lists functions and sequences, shows and deletes them", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  // As in the SQL editor test: replacing text in the editor makes the
  // browser's own editing code try a style attribute there, which the
  // policy blocks. Every other violation fails the test.
  await page.addInitScript(() => {
    const w = window as unknown as { cspViolations: string[] };
    w.cspViolations = [];
    document.addEventListener("securitypolicyviolation", (e) => {
      const inEditor = e.target instanceof Element && e.target.hasAttribute("data-sql-editor");
      w.cspViolations.push(`${e.effectiveDirective}${inEditor ? " in editor" : ""}`);
    });
  });
  const conn = `Objects ${browserName}`;
  const database = await addConnection(page, conn);
  const fn = `e2e_fn_${browserName}_${Date.now()}`;
  const seq = `e2e_seq_${browserName}_${Date.now()}`;

  // Create the objects in the SQL editor.
  await page.goto("sql");
  await page.getByLabel("Connection").selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");
  const editor = page.getByRole("textbox", { name: "SQL for Query 1" });
  for (const sql of [
    `CREATE FUNCTION shop.${fn}(x integer) RETURNS integer LANGUAGE sql AS 'SELECT x + 1'`,
    `CREATE SEQUENCE shop.${seq} START 7`,
  ]) {
    await editor.focus();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.insertText(sql);
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Run", exact: true }).click();
    await expect(page.getByText("Running…")).toBeHidden();
    await expect(page.getByText("Statement ran.").first()).toBeVisible();
  }

  // The tree has a group per kind below the tables of the schema.
  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  // Deleting reloads the tree, which collapses it; this opens the schema again.
  const openSchema = async () => {
    await tree
      .getByRole("row", { name: new RegExp(`^${conn}`) })
      .getByRole("button")
      .first()
      .click();
    await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
    await tree.getByRole("row", { name: "shop", exact: true }).getByRole("button").click();
  };
  await openSchema();
  await tree
    .getByRole("row", { name: /^Functions/ })
    .getByRole("button")
    .click();
  await tree.getByRole("row", { name: new RegExp(`^${fn}`) }).click();
  await expect(page.getByRole("heading", { level: 1, name: `${fn}(x integer)` })).toBeVisible();
  await expect(page.locator("pre").first()).toContainText("CREATE OR REPLACE FUNCTION");
  await expect(page.getByText("sql", { exact: true })).toBeVisible(); // language
  if (browserName === "chromium") await expectAccessible(page, "function page");

  // Delete it: the SQL names the exact overload.
  await page.getByRole("button", { name: "Delete" }).click();
  const dialog = page.getByRole("dialog", { name: `Delete ${fn}` });
  await expect(dialog.locator("pre").first()).toContainText(
    `DROP FUNCTION "shop"."${fn}"(x integer)`,
  );
  if (browserName === "chromium") await expectAccessible(page, "delete dialog");
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog).toBeHidden();
  await expect(page).toHaveURL(/\/db\/?$/);

  // The sequence shows its definition with the start value.
  await openSchema();
  await tree
    .getByRole("row", { name: /^Sequences/ })
    .getByRole("button")
    .click();
  await tree.getByRole("row", { name: new RegExp(`^${seq}`) }).click();
  await expect(page.locator("pre").first()).toContainText("START WITH 7");
  await page.getByRole("button", { name: "Delete" }).click();
  await page
    .getByRole("dialog", { name: `Delete ${seq}` })
    .getByRole("button", { name: "Delete" })
    .click();
  await expect(page).toHaveURL(/\/db\/?$/);
  const violations = await page.evaluate(
    () => (window as unknown as { cspViolations: string[] }).cspViolations,
  );
  expect(violations.filter((v) => v !== "style-src-attr in editor")).toEqual([]);
  expect(errors.filter((e) => !/inline style/i.test(e))).toEqual([]);
});
