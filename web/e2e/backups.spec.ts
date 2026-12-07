// SPDX-License-Identifier: AGPL-3.0-only
// Backups of a database: the page, a schedule and, where the dump programs
// are installed next to the server (E2E_DUMP_TOOLS), a backup with a
// restore test and a download.
import { expect, test } from "@playwright/test";
import {
  account,
  addConnection,
  expectAccessible,
  freshCode,
  ownerState,
  watchConsole,
} from "./helpers";

test.use({ storageState: ownerState });

test("schedules, runs, tests and downloads a backup", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  const conn = `Backups ${browserName}`;
  const database = await addConnection(page, conn);

  await page.goto("./");
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${conn}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: "Backups", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Backups" })).toBeVisible();

  // A schedule can be saved and removed without running anything.
  await page.getByLabel("Runs").selectOption("weekly");
  await page.getByLabel("Day").selectOption({ index: 3 });
  await page.getByLabel("Backups to keep").fill("4");
  await page.getByRole("button", { name: "Save schedule" }).click();
  await expect(page.getByText("The schedule was saved.")).toBeVisible();
  await expect(page.getByLabel("Backups to keep")).toHaveValue("4");
  if (browserName === "chromium") await expectAccessible(page, "backups page");
  await page.getByRole("button", { name: "Remove schedule" }).click();
  await expect(page.getByText("The schedule was removed. Its backups stay.")).toBeVisible();

  test.skip(!process.env.E2E_DUMP_TOOLS, "pg_dump is not installed next to the server");
  await page.getByRole("button", { name: "Back up now" }).click();
  await expect(page.getByText("Done", { exact: true }).first()).toBeVisible({ timeout: 60_000 });

  await page
    .getByRole("button", { name: /^Test a restore of the backup of/ })
    .first()
    .click();
  await expect(page.getByText(/tables restored/).first()).toBeVisible({ timeout: 60_000 });

  // The download asks for a fresh confirmation first.
  const downloading = page.waitForEvent("download");
  await page
    .getByRole("button", { name: /^Download the backup of/ })
    .first()
    .click();
  const reauth = page.getByRole("dialog", { name: "Confirm it's you" });
  if (await reauth.isVisible().catch(() => false)) {
    await reauth
      .getByLabel("Code", { exact: true })
      .fill(await freshCode(account("owner").totpSecret ?? ""));
    await reauth.getByRole("button", { name: "Confirm with code" }).click();
  }
  const file = await downloading;
  expect(file.suggestedFilename()).toMatch(/\.dump$/);

  await page
    .getByRole("button", { name: /^Delete the backup of/ })
    .first()
    .click();
  await page
    .getByRole("dialog", { name: "Delete this backup?" })
    .getByRole("button", { name: "Delete" })
    .click();
  await expect(page.getByText("The backup was deleted.")).toBeVisible();
  expect(errors).toEqual([]);
});
