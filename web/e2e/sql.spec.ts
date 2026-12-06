// SPDX-License-Identifier: AGPL-3.0-only
// The SQL editor against the sample data (dev/seed/postgres/01-sample.sql).
import { expect, test } from "@playwright/test";
import {
  addConnection,
  expectAccessible,
  ownerState,
  reloadForAxeInFirefox,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

test("SQL editor runs statements and keeps history and saved queries", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  // Record every CSP violation with its directive and whether it happened
  // inside the editor (the shadow host carries data-sql-editor).
  await page.addInitScript(() => {
    const w = window as unknown as { cspViolations: string[] };
    w.cspViolations = [];
    document.addEventListener("securitypolicyviolation", (e) => {
      const inEditor = e.target instanceof Element && e.target.hasAttribute("data-sql-editor");
      w.cspViolations.push(`${e.effectiveDirective}${inEditor ? " in editor" : ""}`);
    });
  });
  page.on("dialog", (d) => {
    errors.push(`unexpected browser dialog: ${d.message()}`);
    void d.dismiss();
  });
  const conn = `SQL ${browserName}`;
  const database = await addConnection(page, conn);

  await page
    .getByRole("navigation", { name: "Main navigation" })
    .getByRole("link", { name: "SQL editor" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "SQL editor" })).toBeVisible();
  await page.getByLabel("Connection").selectOption({ label: conn });
  await page.getByLabel("Database", { exact: true }).selectOption(database);
  await page.getByLabel("Schema", { exact: true }).selectOption("shop");

  // Type a statement and run it with the keyboard.
  const editor = page.getByRole("textbox", { name: "SQL for Query 1" });
  // Replace the text the way input arrives from the keyboard or a paste.
  // locator.fill() uses execCommand, which makes Chrome write style
  // attributes that the Content Security Policy rightly blocks.
  const setSql = async (sql: string) => {
    // Focus instead of a click: an open completion list may cover the
    // middle of the editor.
    await editor.focus();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.insertText(sql);
    await page.keyboard.press("Escape"); // close the completion list
  };
  await editor.click();
  await page.keyboard.type("SELECT id, name FROM customers ORDER BY id");
  await page.keyboard.press("Escape"); // close the completion list
  await page.keyboard.press("ControlOrMeta+Enter");
  const grid = page.getByRole("grid", { name: "Result of Query 1" });
  await expect(grid).toBeVisible();
  await expect(page.getByText(/^1,000 rows\. Took \d+ ms\.$/)).toBeVisible();
  await expect(grid.getByRole("columnheader", { name: "name" })).toBeVisible();

  // Tab leaves the editor; there is no keyboard trap.
  await editor.focus();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Run", exact: true })).toBeFocused();

  if (browserName === "chromium") await expectAccessible(page, "SQL editor with a result");

  // The server's error message is shown as text.
  await setSql("SELECT * FROM nope");
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText('relation "nope" does not exist');

  // Names are data, never markup.
  await setSql('SELECT * FROM "<img src=x onerror=alert(1)>"');
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await expect(grid.getByRole("columnheader", { name: "<b>col</b>" })).toBeVisible();

  // UPDATE without WHERE asks first.
  await setSql("UPDATE customers SET name = name");
  await page.getByRole("button", { name: "Run", exact: true }).click();
  const confirm = page.getByRole("dialog", { name: "Change every row?" });
  await expect(confirm).toBeVisible();
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await expect(confirm).toBeHidden();

  // A dry run reports the change and rolls it back.
  await setSql("DELETE FROM orders WHERE id = 1");
  await page.getByLabel("Try only (roll back)").check();
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await expect(page.getByText(/^1 row changed\. Rolled back, nothing was saved\./)).toBeVisible();
  await page.getByLabel("Try only (roll back)").uncheck();

  // Save the statement and open it again in a new tab.
  const name = `Orders ${browserName} ${Date.now()}`;
  await setSql("SELECT count(*) FROM orders");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const save = page.getByRole("dialog", { name: "Save query" });
  await save.getByLabel("Name").fill(name);
  await save.getByRole("button", { name: "Save" }).click();
  await expect(save).toBeHidden();
  await expect(page.getByRole("tab", { name })).toBeVisible();
  await page.getByRole("button", { name: `Open in new tab: ${name}` }).click();
  await expect(page.getByRole("tab", { name }).nth(1)).toHaveAttribute("aria-selected", "true");

  // Every run is in the history.
  await expect(
    page.getByRole("listitem").filter({ hasText: "SELECT id, name FROM customers ORDER BY id" }),
  ).toBeVisible();

  // Replacing several lines makes the browser's own editing code try to set
  // a style attribute inside the editor; the policy blocks it and CodeMirror
  // redraws the lines. Any other violation fails the test.
  const violations = await page.evaluate(
    () => (window as unknown as { cspViolations: string[] }).cspViolations,
  );
  expect(violations.filter((v) => v !== "style-src-attr in editor")).toEqual([]);

  await reloadForAxeInFirefox(page, browserName);
  await expectAccessible(page, "SQL editor");
  // Failed statements are expected answers here, and CSP reports were checked above.
  const unexpected = errors.filter(
    (e) =>
      !e.startsWith("Failed to load resource") && !/inline style|Content.Security.Policy/i.test(e),
  );
  expect(unexpected).toEqual([]);
});
