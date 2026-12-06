// SPDX-License-Identifier: AGPL-3.0-only
import { createHmac } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { AxeBuilder } from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import { stateDir } from "./global-setup";

export const ownerState = join(stateDir, "owner.json");

export type Account = { username: string; password: string; totpSecret?: string };

export function saveAccount(name: string, a: Account) {
  writeFileSync(join(stateDir, `${name}.account.json`), JSON.stringify(a));
}

export function account(name: string): Account {
  return JSON.parse(readFileSync(join(stateDir, `${name}.account.json`), "utf8")) as Account;
}

export function setupToken(): string {
  return readFileSync(join(stateDir, "setup-token.txt"), "utf8").trim();
}

function totpAt(secret: string, step: number): string {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret.replace(/=+$/, "").toUpperCase())
    bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", key).update(counter).digest();
  const o = (h[h.length - 1] ?? 0) & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/**
 * Returns a TOTP code that was not used before. The server accepts every
 * time step only once, so this waits for the next step when needed.
 */
export async function freshCode(secret: string): Promise<string> {
  const file = join(stateDir, "totp-last-step.txt");
  let last = 0;
  try {
    last = Number(readFileSync(file, "utf8"));
  } catch {
    // No code was used yet.
  }
  let step = Math.floor(Date.now() / 30_000);
  while (step <= last) {
    await new Promise((r) => setTimeout(r, 1_000));
    step = Math.floor(Date.now() / 30_000);
  }
  writeFileSync(file, String(step));
  return totpAt(secret, step);
}

/** Runs axe with the WCAG 2.2 A and AA rules and fails on any violation. */
export async function expectAccessible(page: Page, context: string) {
  const results = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"])
    .analyze();
  const summary = results.violations.map(
    (v) => `${v.id}: ${v.help} (${v.nodes.map((n) => n.target.join(" ")).join(", ")})`,
  );
  expect(summary, `axe violations on ${context}`).toEqual([]);
}

/**
 * Firefox 159 crashes when axe runs on a page where React Aria's Tree was
 * rendered again (after a language switch or a reload of the tree). Without
 * axe the tree is stable, so this only affects the checks. In Firefox the page
 * is reloaded before axe, so axe sees a freshly rendered tree, and after axe,
 * before the page changes again. Chromium checks the page as it is.
 */
export async function reloadForAxeInFirefox(page: Page, browserName: string) {
  if (browserName !== "firefox") return;
  await page.reload();
  await page.getByRole("heading", { level: 1 }).waitFor();
}

/** Collects console errors, for example CSP violations, while a test runs. */
export function watchConsole(page: Page): string[] {
  const errors: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  page.on("pageerror", (e) => errors.push(e.message));
  return errors;
}

export async function signInWithPassword(page: Page, a: Account) {
  await page.goto("./");
  await page.getByLabel("User name", { exact: true }).fill(a.username);
  await page.getByLabel("Password", { exact: true }).fill(a.password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  if (a.totpSecret) {
    await page.getByLabel("Code from your authenticator app").fill(await freshCode(a.totpSecret));
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
  }
}

/** Adds a test PostgreSQL connection through the interface and waits for it. */
export async function addConnection(page: Page, name: string) {
  const port = process.env.E2E_PG_PORT ?? "5432";
  const password = process.env.E2E_PG_PASSWORD ?? "tuplekit-e2e";
  const database = process.env.E2E_PG_DATABASE ?? "postgres";
  await page.goto("connections");
  await page.getByRole("button", { name: "Add connection" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill(name);
  await dialog.getByLabel("Host").fill("127.0.0.1");
  await dialog.getByLabel("Port").fill(port);
  await dialog.getByLabel("Database", { exact: true }).fill(database);
  await dialog.getByLabel("Database user").fill("tuplekit");
  await dialog.getByLabel("Password").fill(password);
  await dialog.getByText("Advanced settings").click();
  await dialog.getByLabel("Encryption (TLS)").selectOption("disable");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Connection saved.")).toBeVisible();
  return database;
}

/** Opens a table of the sample schema "shop" through the object tree. */
export async function openTable(page: Page, connection: string, database: string, table: string) {
  const tree = page.getByRole("treegrid", { name: "Database objects" });
  await tree
    .getByRole("row", { name: new RegExp(`^${connection}`) })
    .getByRole("button")
    .first()
    .click();
  await tree.getByRole("row", { name: database, exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: "shop", exact: true }).getByRole("button").click();
  await tree.getByRole("row", { name: table, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: table })).toBeVisible();
}
