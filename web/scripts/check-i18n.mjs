// SPDX-License-Identifier: AGPL-3.0-only
// Fails when a message catalog is missing a key, has an extra key, contains an
// empty or invalid ICU message, or uses different placeholders than English.
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { parse, TYPE } from "@formatjs/icu-messageformat-parser";

const dir = join(dirname(fileURLToPath(import.meta.url)), "../src/i18n/messages");
const source = "en";
const load = (name) => JSON.parse(readFileSync(join(dir, `${name}.json`), "utf8"));

function argumentsOf(ast, out = new Set()) {
  for (const el of ast) {
    if (el.value !== undefined && el.type !== TYPE.literal && el.type !== TYPE.pound)
      out.add(el.value);
    if (el.options) for (const opt of Object.values(el.options)) argumentsOf(opt.value, out);
    if (el.children) argumentsOf(el.children, out);
  }
  return out;
}

const errors = [];
const en = load(source);
const enArgs = {};
for (const [id, msg] of Object.entries(en)) {
  try {
    enArgs[id] = [...argumentsOf(parse(msg))].toSorted().join(",");
  } catch (e) {
    errors.push(`${source}: ${id}: invalid ICU message (${e.message})`);
  }
}

for (const file of readdirSync(dir).filter((f) => f.endsWith(".json"))) {
  const locale = file.replace(/\.json$/, "");
  if (locale === source) continue;
  const cat = load(locale);
  for (const id of Object.keys(en)) {
    if (!(id in cat)) errors.push(`${locale}: missing translation for ${id}`);
  }
  for (const [id, msg] of Object.entries(cat)) {
    if (!(id in en)) {
      errors.push(`${locale}: ${id} does not exist in ${source}.json`);
      continue;
    }
    if (typeof msg !== "string" || msg.trim() === "") {
      errors.push(`${locale}: ${id} is empty`);
      continue;
    }
    try {
      const args = [...argumentsOf(parse(msg))].toSorted().join(",");
      if (enArgs[id] !== undefined && args !== enArgs[id]) {
        errors.push(`${locale}: ${id} uses {${args}} but ${source} uses {${enArgs[id]}}`);
      }
    } catch (e) {
      errors.push(`${locale}: ${id}: invalid ICU message (${e.message})`);
    }
  }
}

if (errors.length > 0) {
  console.error(errors.join("\n"));
  console.error(`\n${errors.length} problem(s) in the message catalogs.`);
  process.exit(1);
}
console.log(`Message catalogs OK (${Object.keys(en).length} messages).`);
