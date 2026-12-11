#!/usr/bin/env node

import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import Module, { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join, relative, sep } from "node:path";
import { fileURLToPath } from "node:url";

import { resolveJiti } from "../pi/.pi/agent/extensions/test-lib/jiti.mjs";

function resolveJitiWithBootstrap() {
  if (process.env.JITI_PATH) return resolveJiti();
  try {
    return resolveJiti();
  } catch (error) {
    const root = mkdtempSync(join(tmpdir(), "loader-smoke-jiti-"));
    const installed = spawnSync("npm", ["install", "--prefix", root, "jiti@2", "typebox@1.3.27"], { encoding: "utf8" });
    const jitiPath = join(root, "node_modules", "jiti", "lib", "jiti.cjs");
    if (installed.status === 0 && existsSync(jitiPath)) {
      return { jitiPath, nodePath: join(root, "node_modules") };
    }
    throw new Error(`jiti not found and the bootstrap failed: ${error?.message ?? error}`);
  }
}

const require = createRequire(import.meta.url);
const { jitiPath, nodePath } = resolveJitiWithBootstrap();
if (!(process.env.NODE_PATH || "").split(":").includes(nodePath)) {
  process.env.NODE_PATH = `${nodePath}${process.env.NODE_PATH ? ":" + process.env.NODE_PATH : ""}`;
  Module._initPaths();
}
const { createJiti } = require(jitiPath);

const scriptDir = fileURLToPath(new URL(".", import.meta.url));
const agentDir = join(scriptDir, "..", "pi", ".pi", "agent");
const extensionsDir = join(agentDir, "extensions");

const STUB_SOURCE = [
  "const fn = new Proxy(function stub() { return fn; }, {",
  "  get(_target, key) { return typeof key === 'symbol' ? undefined : fn; },",
  "});",
  "module.exports = fn;",
].join("\n");

const STUBBED_SPECIFIERS = [
  "@earendil-works/pi-coding-agent",
  "@earendil-works/pi-tui",
  "@earendil-works/pi-ai",
  "@earendil-works/pi-ai/providers/all",
  "turndown",
  "@mozilla/readability",
  "linkedom",
];

function walkTsFiles(dir) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (entry.isDirectory()) {
      if (entry.name === "node_modules" || entry.name === ".git") continue;
      out.push(...walkTsFiles(join(dir, entry.name)));
    } else if (entry.isFile() && entry.name.endsWith(".ts")) out.push(join(dir, entry.name));
  }
  return out;
}

const tsFiles = walkTsFiles(extensionsDir);
assert.ok(tsFiles.length > 0, "no .ts files found under pi/.pi/agent/extensions/");

const tempRoot = mkdtempSync(join(tmpdir(), "extension-loader-smoke-"));
let failures = 0;
try {
  const stubPath = join(tempRoot, "stub.cjs");
  writeFileSync(stubPath, STUB_SOURCE);
  const alias = Object.fromEntries(STUBBED_SPECIFIERS.map((s) => [s, stubPath]));
  const jiti = createJiti(import.meta.url, { alias });

  let factories = 0;
  let libraries = 0;
  for (const file of tsFiles) {
    const rel = relative(extensionsDir, file);
    try {
      const mod = jiti(file);
      if (!rel.includes(sep)) {
        assert.equal(typeof mod?.default, "function", `${rel} must export a default factory function`);
        factories++;
      } else {
        libraries++;
      }
      console.log(`ok   ${rel}`);
    } catch (error) {
      failures++;
      console.error(`FAIL ${rel}: ${error?.message ?? error}`);
    }
  }

  const settingsPath = join(agentDir, "settings.json");
  assert.ok(existsSync(settingsPath), "pi/.pi/agent/settings.json not found");
  const settings = JSON.parse(readFileSync(settingsPath, "utf8"));
  for (const entry of settings.extensions ?? []) {
    if (!entry.startsWith("+")) continue;
    const target = join(agentDir, entry.slice(1));
    assert.ok(existsSync(target), `settings.json lists ${entry} but ${target} does not exist`);
    console.log(`ok   settings.json entry ${entry} exists`);
  }

  console.log(
    `Passed: ${factories} top-level factories export default, ${libraries} nested modules load, settings.json entries exist.`,
  );
} finally {
  rmSync(tempRoot, { recursive: true, force: true });
}

if (failures > 0) {
  console.error(`Failed: ${failures} extension module(s) failed to load.`);
  process.exit(1);
}
process.exit(0);
