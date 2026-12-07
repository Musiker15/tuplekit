// SPDX-License-Identifier: AGPL-3.0-only
// The definition editor: a function and a trigger from the forms, a change
// to the function, and a view handed to the SQL editor.
import { expect, type Page, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

async function replaceBody(page: Page, text: string) {
  const editor = page.getByRole("textbox", { name: "Body" });
  await editor.focus();
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.insertText(text);
  await page.keyboard.press("Escape");
}

async function run(page: Page, contains: string) {
  const dialog = page.getByRole("dialog", { name: "Run statement" });
  await expect(dialog.locator("pre").first()).toContainText(contains);
  await dialog.getByRole("button", { name: "Run" }).click();
  await expect(dialog).toBeHidden();
}

test("definition editor writes a function and a trigger from forms", async ({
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
  const conn = `Definitions ${browserName}`;
  const database = await addConnection(page, conn);
  const fn = `e2e_def_${browserName}_${Date.now()}`;
  const trgFn = `${fn}_trg`;
  const trigger = `${fn}_t`;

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

  // A new function from the form.
  await tree.getByRole("row", { name: "New object…" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "New object" })).toBeVisible();
  await expect(page.getByLabel("Kind")).toHaveValue("function");
  await page.getByRole("textbox", { name: "Name", exact: true }).fill(fn);
  await page.getByRole("button", { name: "Add argument" }).click();
  await page
    .getByRole("group", { name: "Argument 1" })
    .getByRole("textbox", { name: "Name" })
    .fill("x");
  await expect(page.getByRole("main").getByLabel("Language")).toHaveValue("plpgsql");
  await replaceBody(page, "BEGIN\n  RETURN x + 1;\nEND");
  if (browserName === "chromium") await expectAccessible(page, "definition form");
  await page.getByRole("button", { name: "Show SQL" }).click();
  if (browserName === "chromium") await expectAccessible(page, "run dialog");
  await run(page, `CREATE FUNCTION "shop"."${fn}"("x" integer)`);
  await expect(page.getByText("Saved. The tree shows the new object.")).toBeVisible();

  // A trigger function and a trigger on a table.
  await page.getByLabel("Kind").selectOption("function");
  await page.getByRole("textbox", { name: "Name", exact: true }).fill(trgFn);
  await page.getByLabel("Returns", { exact: true }).selectOption("trigger");
  await replaceBody(page, "BEGIN\n  RETURN NEW;\nEND");
  await page.getByRole("button", { name: "Show SQL" }).click();
  await run(page, "RETURNS trigger");
  await page.getByLabel("Kind").selectOption("trigger");
  await page.getByRole("textbox", { name: "Name", exact: true }).fill(trigger);
  await page.getByLabel("Table", { exact: true }).selectOption("orders");
  await page.getByRole("checkbox", { name: "UPDATE" }).check();
  await page.getByLabel("Trigger function", { exact: true }).selectOption(`shop.${trgFn}`);
  if (browserName === "chromium") await expectAccessible(page, "trigger form");
  await page.getByRole("button", { name: "Show SQL" }).click();
  await run(page, 'ON "shop"."orders"');
  await expect(page.getByText("Saved. The tree shows the new object.")).toBeVisible();

  // Its page has Edit; the form keeps name and arguments.
  await openSchema();
  await tree
    .getByRole("row", { name: /^Functions/ })
    .getByRole("button")
    .click();
  await tree.getByRole("row", { name: new RegExp(`^${fn}\\b(?!_)`) }).click();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: `Edit ${fn}` })).toBeVisible();
  await expect(page.getByText("x integer", { exact: true })).toBeVisible();
  await replaceBody(page, "BEGIN\n  RETURN x + 2;\nEND");
  // Ctrl+Enter in the body shows the SQL, like the button.
  await page.getByRole("textbox", { name: "Body" }).focus();
  await page.keyboard.press("ControlOrMeta+Enter");
  await run(page, `CREATE OR REPLACE FUNCTION "shop"."${fn}"(x integer)`);
  await expect(page.getByRole("heading", { level: 1, name: `${fn}(x integer)` })).toBeVisible();
  await expect(page.locator("pre").first()).toContainText("x + 2");
  const c = new URL(page.url()).searchParams.get("c") ?? "";

  // A view has no form: its page hands the definition to the SQL editor.
  await page.goto(
    `./object?${new URLSearchParams({ c, d: database, s: "shop", k: "view", o: "order_totals" }).toString()}`,
  );
  await page.getByRole("button", { name: "Change in the SQL editor" }).click();
  await expect(page).toHaveURL(/\/sql\?/);
  await expect(page.getByRole("textbox", { name: "SQL for Query 1" })).toContainText(
    "CREATE OR REPLACE VIEW",
  );

  // Clean up: the trigger first, then both functions.
  const drop = async (kind: string, name: string, signature: string, table = "") => {
    const p = new URLSearchParams({ c, d: database, s: "shop", k: kind, o: name });
    if (signature || table) p.set("g", table || signature);
    await page.goto(`./object?${p.toString()}`);
    await page.getByRole("button", { name: "Delete" }).click();
    await page
      .getByRole("dialog", { name: `Delete ${name}` })
      .getByRole("button", { name: "Delete" })
      .click();
    await expect(page).toHaveURL(/\/db\/?$/);
  };
  await drop("trigger", trigger, "", "orders");
  await drop("function", trgFn, "");
  await drop("function", fn, "x integer");
  const violations = await page.evaluate(
    () => (window as unknown as { cspViolations: string[] }).cspViolations,
  );
  expect(violations.filter((v) => v !== "style-src-attr in editor")).toEqual([]);
  expect(errors.filter((e) => !/inline style/i.test(e))).toEqual([]);
});
