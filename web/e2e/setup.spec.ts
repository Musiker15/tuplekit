// SPDX-License-Identifier: AGPL-3.0-only
// Sets up the instance once: first owner (by keyboard only), TOTP, and an
// invited viewer. The other tests reuse the owner session and the accounts.
import { expect, test } from "@playwright/test";
import {
  expectAccessible,
  freshCode,
  ownerState,
  saveAccount,
  setupToken,
  watchConsole,
} from "./helpers";

test("first owner sets up Tuplekit, second factor and an invited viewer", async ({
  page,
  browser,
}) => {
  const errors = watchConsole(page);
  await page.goto("./");
  await expect(page.getByRole("heading", { name: "Set up Tuplekit" })).toBeVisible();
  await expectAccessible(page, "setup page");

  // Keyboard only: tab to the first field, then fill the form and press Enter.
  const token = page.getByLabel("Setup token");
  for (let i = 0; i < 6 && !(await token.evaluate((el) => el === document.activeElement)); i++) {
    await page.keyboard.press("Tab");
  }
  await expect(token).toBeFocused();
  await page.keyboard.type(setupToken());
  await page.keyboard.press("Tab");
  await page.keyboard.type("owner");
  await page.keyboard.press("Tab");
  await page.keyboard.type("Owner Person");
  await page.keyboard.press("Tab");
  await page.keyboard.type("owner password for e2e");
  await page.keyboard.press("Tab");
  await page.keyboard.type("owner password for e2e");
  await page.keyboard.press("Enter");

  await expect(page.getByRole("heading", { name: "Add a second factor" })).toBeVisible();
  await expectAccessible(page, "second factor setup");
  await page.getByRole("button", { name: "Set up authenticator app" }).click();
  const secret = (await page.locator("code").first().textContent())?.trim() ?? "";
  expect(secret).toMatch(/^[A-Z2-7]{16,}$/);
  await page.getByLabel("Code from the app").fill(await freshCode(secret));
  await page.getByRole("button", { name: "Turn on" }).click();
  await expect(
    page.getByRole("list", { name: "Recovery codes" }).getByRole("listitem"),
  ).toHaveCount(10);
  await page.getByRole("button", { name: "I saved the codes" }).click();
  await expect(page.getByRole("heading", { name: "Hello, Owner Person" })).toBeVisible();
  saveAccount("owner", {
    username: "owner",
    password: "owner password for e2e",
    totpSecret: secret,
  });
  await page.context().storageState({ path: ownerState });

  // Invite a viewer.
  await page.getByRole("link", { name: "Users", exact: true }).click();
  await page.getByRole("button", { name: "Add user" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("User name", { exact: true }).fill("viewer1");
  await dialog.getByLabel("Display name").fill("Viewer One");
  await dialog.getByRole("button", { name: "Create user" }).click();
  const link = (await page.getByRole("dialog").locator("code").textContent())?.trim() ?? "";
  expect(link).toContain("/db/invite#");

  const other = await browser.newContext();
  const invitee = await other.newPage();
  await invitee.goto(link);
  await invitee.getByLabel("New password").fill("viewer password for e2e");
  await invitee.getByLabel("Repeat the password").fill("viewer password for e2e");
  await invitee.getByRole("button", { name: "Save password and sign in" }).click();
  await expect(invitee.getByRole("heading", { name: "Hello, Viewer One" })).toBeVisible();
  expect(invitee.url()).not.toContain("#");
  saveAccount("viewer", { username: "viewer1", password: "viewer password for e2e" });
  await other.close();

  expect(errors).toEqual([]);
});
