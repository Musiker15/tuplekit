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
  expect(errors).toEqual([]);
});
