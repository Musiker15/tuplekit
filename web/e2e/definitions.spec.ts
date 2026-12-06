// SPDX-License-Identifier: AGPL-3.0-only
// The definition editor: a new function, then changing it from its page.
import { expect, type Page, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

async function replaceText(page: Page, sql: string) {
  const editor = page.getByRole("textbox", { name: "CREATE statement" });
  await editor.focus();
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.insertText(sql);
  await page.keyboard.press("Escape");
}

test("definition editor creates a function and changes it", async ({ page, browserName }) => {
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
  const conn = `Definitions ${browserName}`;
  const database = await addConnection(page, conn);
  const fn = `e2e_def_${browserName}_${Date.now()}`;

  const tree = page.getByRole("treegrid", { name: "Database objects" });
  const openSchema = async () => {
    await tree
      .getByRole("row", { name: new RegExp(`^${conn}`) })
      .getByRole("button")
      .first()
      .click();
    await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
    await tree.getByRole("row", { name: "shop", exact: true }).getByRole("button").click();
  };
  await page.goto("./");
  await openSchema();

  // A new function; without a schema it lands in the schema of the tree.
  await tree.getByRole("row", { name: "New object…" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "New object" })).toBeVisible();
  await expect(page.getByLabel("Kind")).toHaveValue("function");
  await expect(page.getByRole("textbox", { name: "CREATE statement" })).toContainText(
    "CREATE FUNCTION new_function",
  );
  if (browserName === "chromium") await expectAccessible(page, "definition editor");
  await replaceText(
    page,
    `CREATE FUNCTION ${fn}(x integer) RETURNS integer LANGUAGE sql AS 'SELECT x + 1';`,
  );
  await page.getByRole("button", { name: "Show SQL" }).click();
  const dialog = page.getByRole("dialog", { name: "Run statement" });
  await expect(dialog.locator("pre").first()).toContainText(`CREATE FUNCTION ${fn}(x integer)`);
  if (browserName === "chromium") await expectAccessible(page, "run dialog");
  await dialog.getByRole("button", { name: "Run" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText("Saved. The tree shows the new object.")).toBeVisible();

  // Its page has Edit; the editor starts from the server's definition.
  await openSchema();
  await tree
    .getByRole("row", { name: /^Functions/ })
    .getByRole("button")
    .click();
  await tree.getByRole("row", { name: new RegExp(`^${fn}`) }).click();
  await page.getByRole("button", { name: "Edit" }).click();
  await expect(page.getByRole("heading", { level: 1, name: `Edit ${fn}` })).toBeVisible();
  const editor = page.getByRole("textbox", { name: "CREATE statement" });
  await expect(editor).toContainText("CREATE OR REPLACE FUNCTION shop.");
  await replaceText(
    page,
    `CREATE OR REPLACE FUNCTION shop.${fn}(x integer) RETURNS integer LANGUAGE sql AS 'SELECT x + 2'`,
  );
  // Ctrl+Enter shows the SQL, like the button.
  await editor.focus();
  await page.keyboard.press("ControlOrMeta+Enter");
  const change = page.getByRole("dialog", { name: "Run statement" });
  await expect(change.locator("pre").first()).toContainText("SELECT x + 2");
  await change.getByRole("button", { name: "Run" }).click();
  await expect(page.getByRole("heading", { level: 1, name: `${fn}(x integer)` })).toBeVisible();
  await expect(page.locator("pre").first()).toContainText("SELECT x + 2");

  // Clean up.
  await page.getByRole("button", { name: "Delete" }).click();
  await page
    .getByRole("dialog", { name: `Delete ${fn}` })
    .getByRole("button", { name: "Delete" })
    .click();
  await expect(page).toHaveURL(/\/db\/?$/);
  const violations = await page.evaluate(
    () => (window as unknown as { cspViolations: string[] }).cspViolations,
  );
  expect(violations.filter((v) => v !== "style-src-attr in editor")).toEqual([]);
  expect(errors.filter((e) => !/inline style/i.test(e))).toEqual([]);
});
