// SPDX-License-Identifier: AGPL-3.0-only
// Passkeys use Chromium's virtual authenticator; Firefox has no equivalent API.
import { expect, test } from "@playwright/test";
import { account, signInWithPassword } from "./helpers";

test("viewer registers a passkey and signs in with it", async ({ page, browserName }) => {
  test.skip(browserName !== "chromium", "virtual authenticator is Chromium only");
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
    },
  });

  await signInWithPassword(page, account("viewer"));
  await expect(page.getByRole("heading", { name: "Hello, Viewer One" })).toBeVisible();
  await page.getByRole("link", { name: "My account", exact: true }).click();
  await page.getByLabel("Name of the passkey").fill("Virtual key");
  await page.getByRole("button", { name: "Add passkey" }).click();
  await expect(page.getByText("Passkey added.")).toBeVisible();
  await expect(page.getByText("Virtual key")).toBeVisible();

  await page.getByRole("button", { name: "Sign out" }).click();
  await page.getByRole("button", { name: "Sign in with a passkey" }).click();
  await expect(page.getByRole("heading", { name: "Hello, Viewer One" })).toBeVisible();

  await page.getByRole("link", { name: "My account", exact: true }).click();
  // The current session is listed as a passkey sign-in.
  await expect(page.getByText(/^Passkey · /)).toBeVisible();
});
