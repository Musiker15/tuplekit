// SPDX-License-Identifier: AGPL-3.0-only
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// Go embeds web/dist. The .gitkeep keeps the directory in git so the Go build
// works before the frontend was built once.
const keepDist = {
  name: "keep-dist",
  closeBundle() {
    writeFileSync(resolve(import.meta.dirname, "dist/.gitkeep"), "");
  },
};

export default defineConfig({
  // Relative asset URLs plus <base href> from the server make sub paths like /db work.
  base: "./",
  plugins: [react(), tailwindcss(), keepDist],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    assetsInlineLimit: 0,
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
