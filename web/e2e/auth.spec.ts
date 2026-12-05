// SPDX-License-Identifier: AGPL-3.0-only
import { expect, test } from "@playwright/test";
import { account, signInWithPassword, watchConsole } from "./helpers";

test("wrong password shows an error tied to the form", async ({ page }) => {
  await page.goto("./");
  await page.getByLabel("User name", { exact: true }).fill("viewer1");
  await page.getByLabel("Password", { exact: true }).fill("not the password");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("The user name or the password is wrong.");
});

test("viewer signs in by keyboard only, sees no admin pages and signs out", async ({ page }) => {
  const errors = watchConsole(page);
  const viewer = account("viewer");
  await page.goto("./");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  const user = page.getByLabel("User name", { exact: true });
  for (let i = 0; i < 10 && !(await user.evaluate((el) => el === document.activeElement)); i++) {
    await page.keyboard.press("Tab");
  }
  await expect(user).toBeFocused();
  await page.keyboard.type(viewer.username);
  await page.keyboard.press("Tab");
  await page.keyboard.type(viewer.password);
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Hello, Viewer One" })).toBeVisible();

  const nav = page.getByRole("navigation", { name: "Main navigation" });
  await expect(nav.getByRole("link", { name: "Users", exact: true })).toHaveCount(0);
  await expect(nav.getByRole("link", { name: "Audit log", exact: true })).toHaveCount(0);
  await page.goto("users");
  await expect(page.getByRole("heading", { name: "Page not found" })).toBeVisible();

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(errors).toEqual([]);
});

test("owner signs in with password and TOTP", async ({ page }) => {
  await signInWithPassword(page, account("owner"));
  await expect(page.getByRole("heading", { name: "Hello, Owner Person" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Users", exact: true })).toBeVisible();
});
