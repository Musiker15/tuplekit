// SPDX-License-Identifier: AGPL-3.0-only
// The object tree against the sample data (dev/seed/postgres/01-sample.sql).
import { expect, test } from "@playwright/test";
import { expectAccessible, ownerState, reloadForAxeInFirefox, watchConsole } from "./helpers";

test.use({ storageState: ownerState });

const pgPort = process.env.E2E_PG_PORT ?? "5432";
const pgPassword = process.env.E2E_PG_PASSWORD ?? "tuplekit-e2e";
const pgDatabase = process.env.E2E_PG_DATABASE ?? "postgres";

test("object tree lists databases, schemas and tables, searches and opens an object", async ({
  page,
  browserName,
}) => {
  const errors = watchConsole(page);
  const name = `Explore ${browserName}`;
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
  await dialog.getByLabel("Database", { exact: true }).fill(pgDatabase);
  await dialog.getByLabel("Database user").fill("tuplekit");
  await dialog.getByLabel("Password").fill(pgPassword);
  await dialog.getByText("Advanced settings").click();
  await dialog.getByLabel("Encryption (TLS)").selectOption("disable");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Connection saved.")).toBeVisible();

  const tree = page.getByRole("treegrid", { name: "Database objects" });
  const conn = tree.getByRole("row", { name: new RegExp(`^${name}`) });
  await conn.getByRole("button").first().click();
  const db = tree.getByRole("row", { name: pgDatabase, exact: true });
  await db.getByRole("button").click();
  const schema = tree.getByRole("row", { name: "shop", exact: true });
  await schema.getByRole("button").click();
  await expect(tree.getByRole("row", { name: "customers", exact: true })).toBeVisible();
  await expect(tree.getByRole("row", { name: /order_totals/ })).toContainText("View");
  // A table name made of HTML stays text.
  await expect(
    tree.getByRole("row", { name: "<img src=x onerror=alert(1)>", exact: true }),
  ).toBeVisible();
  // The expanded tree is checked in Chromium; see reloadForAxeInFirefox.
  if (browserName === "chromium") await expectAccessible(page, "expanded object tree");

  await page.getByLabel("Find tables and views").fill("cust");
  await expect(tree.getByRole("row", { name: "orders", exact: true })).toHaveCount(0);
  await expect(tree.getByRole("row", { name: "customers", exact: true })).toBeVisible();

  // Keyboard: focus the table row and open it with Enter.
  await tree.getByRole("row", { name: "customers", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1, name: "customers" })).toBeVisible();
  await page.getByRole("tab", { name: "Structure" }).click();
  await expect(page.getByText("Table", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Columns" }).getByRole("rowheader", { name: /^email/ }),
  ).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Location" })).toContainText("shop");
  await reloadForAxeInFirefox(page, browserName);
  await expectAccessible(page, "object page");

  expect(alerted).toBe(false);
  expect(errors).toEqual([]);
});
