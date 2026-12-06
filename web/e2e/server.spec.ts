// SPDX-License-Identifier: AGPL-3.0-only
// Server overview against the e2e server.
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

test("server overview shows sessions, locks and sizes", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Server ${browserName}`;
  const database = await addConnection(page, conn);

  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: "Server overview" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Server overview" })).toBeVisible();

  // The overview's own session is a running statement, shown with idle ones.
  await page.getByLabel("Show idle and background sessions").check();
  await expect(page.getByText("this overview")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Locks", exact: true })).toBeVisible();

  // Sizes: the database list leads to its largest tables.
  await page.getByRole("button", { name: `Show tables ${database}` }).click();
  await expect(page.getByRole("heading", { name: `Largest tables in ${database}` })).toBeVisible();
  if (browserName === "chromium") await expectAccessible(page, "server overview");

  // A long statement in the SQL editor of a second tab is stopped from here.
  const editorPage = await page.context().newPage();
  await editorPage.goto("sql");
  await editorPage.getByLabel("Connection").selectOption({ label: conn });
  await editorPage.getByLabel("Database", { exact: true }).selectOption(database);
  await editorPage.getByLabel("Schema", { exact: true }).selectOption("shop");
  await expect(editorPage.getByRole("heading", { level: 1, name: "SQL editor" })).toBeVisible();
  const editor = editorPage.getByRole("textbox", { name: "SQL for Query 1" });
  await editor.click();
  await editorPage.keyboard.type("SELECT pg_sleep(60)");
  await editorPage.keyboard.press("Escape"); // close the completion list
  await editorPage.getByRole("button", { name: "Run", exact: true }).click();
  await expect(editorPage.getByText("Running…")).toBeVisible();

  const sleeping = page.getByRole("row").filter({ hasText: "pg_sleep(60)" });
  await expect(async () => {
    await page.getByRole("main").getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(sleeping).toHaveCount(1, { timeout: 1000 });
  }).toPass({ timeout: 15000 });
  await sleeping.getByRole("button", { name: /^Stop statement/ }).click();
  const dialog = page.getByRole("dialog", { name: /^Stop the statement of session/ });
  if (browserName === "chromium") await expectAccessible(page, "stop dialog");
  await dialog.getByRole("button", { name: "Stop statement" }).click();
  await expect(dialog).toBeHidden();
  const result = page.locator('div[tabindex="-1"]').filter({ hasText: "Done." });
  await expect(result).toBeVisible();
  await expect(result).toBeFocused();
  await expect(editorPage.getByText(/canceling statement due to user request/)).toBeVisible();
  await editorPage.close();
  expect(errors).toEqual([]);
});
