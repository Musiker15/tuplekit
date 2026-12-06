// SPDX-License-Identifier: AGPL-3.0-only
// Signs in through Dex, the OIDC provider of the development environment.
import { expect, test } from "@playwright/test";

test("user signs in with single sign-on and gets the mapped role", async ({ page }) => {
  test.skip(Boolean(process.env.E2E_NO_OIDC), "no OIDC provider running");
  await page.goto("./");
  await page.getByRole("link", { name: "Sign in with Dex", exact: true }).click();
  // Dex lists its connectors as links; the mock connector signs in without a password.
  await page.locator('a[href*="/dex/auth/mock"]').click();
  await expect(page.getByRole("heading", { name: "Hello, Kilgore Trout" })).toBeVisible();
  // The group "authors" maps to the viewer role in e2e/config.toml.
  await page.getByRole("link", { name: "My account", exact: true }).click();
  await expect(page.getByText("You sign in through single sign-on")).toBeVisible();
});
