// SPDX-License-Identifier: AGPL-3.0-only
import { expect, test } from "@playwright/test";
import { account, freshCode, ownerState, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

const pgPort = process.env.E2E_PG_PORT ?? "5432";
const pgPassword = process.env.E2E_PG_PASSWORD ?? "tuplekit-e2e";

test("owner adds, tests and deletes a production connection", async ({ page, browserName }) => {
  const errors = watchConsole(page);
  // A name that would execute script if it were ever rendered as HTML.
  const name = `<img src=x onerror=alert(1)> ${browserName}`;
  let alerted = false;
  page.on("dialog", async (d) => {
    alerted = true;
    await d.dismiss();
  });

  await page.goto("connections");
  await page.getByRole("button", { name: "Add connection" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill(name);
  await dialog.getByLabel("Host").fill("127.0.0.1");
  await dialog.getByLabel("Port").fill(pgPort);
  await dialog.getByLabel("Database", { exact: true }).fill("postgres");
  await dialog.getByLabel("Environment").selectOption("production");
  await dialog.getByLabel("Database user").fill("tuplekit");
  await dialog.getByLabel("Password").fill(pgPassword);
  await dialog.getByText("Advanced settings").click();
  await dialog.getByLabel("Encryption (TLS)").selectOption("disable");
  await dialog.getByRole("button", { name: "Test connection" }).click();
  await expect(dialog.getByRole("status")).toContainText("Connected to PostgreSQL");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("status").first()).toContainText("Connection saved.");

  // The name also shows up in the object tree; look only at the connections table.
  const row = page.getByRole("table", { name: "Connections" }).getByRole("row", {
    name: new RegExp(name.replace(/[.*+?^${}()|[\]\\<>]/g, "\\$&")),
  });
  await expect(row.getByRole("rowheader")).toHaveText(name);
  await expect(row.getByText("Production")).toBeVisible();
  await row.getByRole("button", { name: `Test connection ${name}` }).click();
  await expect(row.getByRole("status")).toContainText("Connected to PostgreSQL");

  // Deleting a production connection needs the typed name and a fresh confirmation.
  await row.getByRole("button", { name: `Delete connection ${name}` }).click();
  const confirm = page.getByRole("dialog", { name: "Delete connection" });
  const del = confirm.getByRole("button", { name: "Delete" });
  await expect(del).toBeDisabled();
  await confirm.getByLabel(`Type "${name}" to confirm`).fill(name);
  await del.click();
  const reauth = page.getByRole("dialog", { name: "Confirm it's you" });
  if (await reauth.isVisible().catch(() => false)) {
    await reauth
      .getByLabel("Code", { exact: true })
      .fill(await freshCode(account("owner").totpSecret ?? ""));
    await reauth.getByRole("button", { name: "Confirm with code" }).click();
  }
  await expect(page.getByText("Connection deleted.")).toBeVisible();
  expect(alerted).toBe(false);
  expect(errors).toEqual([]);
});

test("audit log records the actions and its hash chain is intact", async ({ page }) => {
  await page.goto("audit");
  await page.getByLabel("Action").fill("connections.");
  await page.getByRole("button", { name: "Apply filter" }).click();
  await expect(page.getByRole("rowheader", { name: "connections.create" }).first()).toBeVisible();
  await page.getByRole("button", { name: "Check integrity" }).click();
  await expect(page.getByRole("status").first()).toContainText("The audit log is intact.");
});
