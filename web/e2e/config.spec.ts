// SPDX-License-Identifier: AGPL-3.0-only
// Server settings: find one, change it with a TOTP confirmation, reset it.
import { expect, type Locator, type Page, test } from "@playwright/test";
import {
  account,
  addConnection,
  expectAccessible,
  freshCode,
  ownerState,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

// The browsers share the server, so each changes its own setting.
const settingFor: Record<string, string> = {
  chromium: "work_mem",
  firefox: "maintenance_work_mem",
  webkit: "temp_buffers",
};

/** Saves the previewed change and confirms with a TOTP code when asked. */
async function save(page: Page, dialog: Locator) {
  await dialog.getByRole("button", { name: "Save" }).click();
  const reauth = page.getByRole("dialog", { name: "Confirm it's you" });
  await expect
    .poll(async () => (await reauth.isVisible()) || !(await dialog.isVisible()))
    .toBe(true);
  if (await reauth.isVisible().catch(() => false)) {
    await reauth
      .getByLabel("Code", { exact: true })
      .fill(await freshCode(account("owner").totpSecret ?? ""));
    await reauth.getByRole("button", { name: "Confirm with code" }).click();
  }
  await expect(dialog).toBeHidden();
  await expect(page.getByText("The setting was changed.")).toBeVisible();
}

test("changes a server setting and resets it", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Config ${browserName}`;
  await addConnection(page, conn);
  const name = settingFor[browserName] ?? "work_mem";

  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: "Configuration", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Server configuration" })).toBeVisible();
  await page.getByLabel("Search settings").fill(name);
  // The name of the row header also holds its badges.
  const row = page
    .getByRole("row")
    .filter({ has: page.getByRole("rowheader", { name: new RegExp(`^${name}( |$)`) }) });
  await expect(row).toContainText("At once");
  if (browserName === "chromium") await expectAccessible(page, "configuration page");

  await page.getByRole("button", { name: `Change ${name}`, exact: true }).click();
  const dialog = page.getByRole("dialog", { name: `Change ${name}` });
  await dialog.getByLabel("New value").fill("8MB");
  await dialog.getByRole("button", { name: "Show SQL" }).click();
  await expect(dialog.locator("pre").first()).toContainText(`ALTER SYSTEM SET "${name}" = '8MB'`);
  if (browserName === "chromium") await expectAccessible(page, "change dialog");
  await save(page, dialog);
  await expect(row).toContainText("8192");
  await expect(row).toContainText("Changed");

  // Back to the server's default.
  await page.getByRole("button", { name: `Change ${name}`, exact: true }).click();
  await dialog.getByRole("button", { name: "Reset to default" }).click();
  await expect(dialog.locator("pre").first()).toContainText(`ALTER SYSTEM RESET "${name}"`);
  await save(page, dialog);
  await expect(row).not.toContainText("Changed");

  expect(errors).toEqual([]);
});
