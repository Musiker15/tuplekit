// SPDX-License-Identifier: AGPL-3.0-only
// Table maintenance from the Structure tab.
import { expect, test } from "@playwright/test";
import { addConnection, expectAccessible, openTable, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

test("analyzes and vacuums a table", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Maintenance ${browserName}`;
  const database = await addConnection(page, conn);
  await openTable(page, conn, database, "products");
  await page.getByRole("tab", { name: "Structure" }).click();
  await expect(page.getByRole("heading", { level: 2, name: "Maintenance" })).toBeVisible();

  for (const [label, sql] of [
    ["Analyze", 'ANALYZE "shop"."products"'],
    ["Vacuum and analyze", 'VACUUM (ANALYZE) "shop"."products"'],
  ] as const) {
    await page.getByRole("button", { name: label, exact: true }).click();
    const dialog = page.getByRole("dialog", { name: `${label}: products` });
    await expect(dialog.locator("pre").first()).toContainText(sql);
    if (browserName === "chromium" && label === "Analyze") {
      await expectAccessible(page, "maintenance dialog");
    }
    await dialog.getByRole("button", { name: "Run" }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText(/^Done in /)).toBeVisible();
  }
  expect(errors).toEqual([]);
});
