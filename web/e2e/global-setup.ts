// SPDX-License-Identifier: AGPL-3.0-only
// Starts a fresh Tuplekit server with an empty data directory and remembers
// the one-time setup token from its log.
import { type ChildProcess, spawn } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
export const stateDir = join(here, ".state");

export default async function globalSetup() {
  rmSync(stateDir, { recursive: true, force: true });
  mkdirSync(stateDir, { recursive: true });
  if (process.env.E2E_EXTERNAL_SERVER) return undefined;

  const dataDir = mkdtempSync(join(tmpdir(), "tuplekit-e2e-"));
  const binary =
    process.env.E2E_BINARY ??
    resolve(here, "../../bin", process.platform === "win32" ? "tuplekit.exe" : "tuplekit");
  const server: ChildProcess = spawn(binary, ["serve", "-config", join(here, "config.toml")], {
    cwd: resolve(here, ".."),
    env: { ...process.env, TUPLEKIT_DATA_DIR: dataDir, TUPLEKIT_LOG_LEVEL: "info" },
    stdio: ["ignore", "pipe", "pipe"],
  });

  const token = await new Promise<string>((resolveToken, reject) => {
    const timer = setTimeout(() => reject(new Error("server did not print a setup token")), 30_000);
    const onData = (chunk: Buffer) => {
      const text = chunk.toString();
      if (process.env.E2E_SERVER_LOG) process.stderr.write(text);
      const m = /setup_token=([A-Za-z0-9_-]+)/.exec(text);
      if (m?.[1]) {
        clearTimeout(timer);
        resolveToken(m[1]);
      }
    };
    server.stdout?.on("data", onData);
    server.stderr?.on("data", onData);
    server.on("exit", (code) => reject(new Error(`server exited with ${code}`)));
  });
  writeFileSync(join(stateDir, "setup-token.txt"), token);

  return async () => {
    server.kill();
    try {
      rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 });
    } catch {
      // The process may still hold files on Windows; the temp directory is cleaned later.
    }
  };
}
