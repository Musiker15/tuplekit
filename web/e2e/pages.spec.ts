// SPDX-License-Identifier: AGPL-3.0-only
// Every page passes axe and logs no console errors (CSP violations included).
import { expect, test } from "@playwright/test";
import { expectAccessible, ownerState, reloadForAxeInFirefox, watchConsole } from "./helpers";

test.describe("signed in as owner", () => {
  test.use({ storageState: ownerState });

  const pages: [string, string][] = [
    ["./", "Hello, Owner Person"],
    ["connections", "Connections"],
    ["users", "Users"],
    ["audit", "Audit log"],
    ["account", "My account"],
    ["does-not-exist", "Page not found"],
  ];
  for (const [path, heading] of pages) {
    test(`page ${path} is accessible`, async ({ page }) => {
      const errors = watchConsole(page);
      await page.goto(path);
      await expect(page.getByRole("heading", { level: 1, name: heading })).toBeVisible();
      await expectAccessible(page, path);
      expect(errors).toEqual([]);
    });
  }

  test("dialogs are accessible and keep focus inside", async ({ page }) => {
    await page.goto("connections");
    await page.getByRole("button", { name: "Add connection" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);
    await expectAccessible(page, "add connection dialog");
    for (let i = 0; i < 25; i++) {
      await page.keyboard.press("Tab");
      expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);
    }
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
  });

  test("skip link moves focus to the main content", async ({ page }) => {
    await page.goto("./");
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await page.keyboard.press("Tab");
    const skip = page.getByRole("link", { name: "Skip to main content", exact: true });
    await expect(skip).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.locator("main")).toBeFocused();
  });

  test("German is complete and switchable", async ({ page, browserName }) => {
    await page.goto("./");
    await page.getByLabel("Language").selectOption("de");
    await expect(page.getByRole("link", { name: "Verbindungen", exact: true })).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await reloadForAxeInFirefox(page, browserName);
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expectAccessible(page, "German home page");
    await reloadForAxeInFirefox(page, browserName);
    await page.getByLabel("Sprache").selectOption("en");
    await expect(page.getByRole("link", { name: "Connections", exact: true })).toBeVisible();
  });

  test("dark and high contrast themes pass the contrast checks", async ({ page }) => {
    for (const theme of ["dark", "contrast", "light"]) {
      await page.goto("account");
      await page.getByLabel("Appearance").selectOption(theme);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await page.goto("connections");
      await expectAccessible(page, `${theme} theme`);
    }
  });

  test("footer links to the source code of this version", async ({ page }) => {
    await page.goto("./");
    await expect(
      page.getByRole("link", { name: "Source code of this version", exact: true }),
    ).toHaveAttribute("href", /^https:\/\/github\.com\/Musiker15\/tuplekit(\/|$)/);
  });
});

test("sign-in and invite pages are accessible", async ({ page }) => {
  const errors = watchConsole(page);
  await page.goto("./");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expectAccessible(page, "sign-in page");
  await page.goto("invite#not-a-real-token");
  await expect(page.getByRole("heading", { name: "Choose a password" })).toBeVisible();
  await expectAccessible(page, "invite page");
  expect(errors).toEqual([]);
});
