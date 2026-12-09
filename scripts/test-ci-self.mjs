#!/usr/bin/env node
//     "# Paths: <globs>" header. The changes job harvests those headers

import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = fileURLToPath(new URL("..", import.meta.url));
const ciPath = join(repoRoot, ".github/workflows/ci.yml");
const exclusionsPath = join(repoRoot, "scripts/ci-tier2-exclusions.txt");

const ci = readFileSync(ciPath, "utf8");
const triggerBlock = ci.slice(0, ci.indexOf("jobs:"));

assert.ok(
  !/^(\s*)paths:/m.test(triggerBlock),
  "ci.yml trigger block must not have a paths filter (PR #175: required checks stop reporting)",
);

assert.ok(
  /^\s{2}merge_group:\s*$/m.test(triggerBlock),
  "ci.yml must trigger on merge_group (a queue entry runs on a synthetic merge commit)",
);

assert.ok(ci.includes("!cancelled()"), "ci.yml must keep an always-reporting result job (if: !cancelled())");

const handListed = ci
  .split("\n")
  .filter((line) => /^\s*(node|bash|sh|python3?)\s+[^\s$]+\.(test\.mjs|test\.py|\.sh)\s*$/.test(line));
assert.deepEqual(handListed, [], `ci.yml must not hand-list test files (use git ls-files discovery):\n${handListed.join("\n")}`);

for (const needle of [
  "pi/.pi/agent/extensions/**",
  "agents/**",
  "scripts/test-*",
  "test_*.py",
  "nvim/.config/nvim/tests/",
  "scripts/test-terraform*",
  "scripts/test-extension-loader.mjs",
  "scripts/test-nvim-*.sh",
  "scripts/test-nix-layers*",
  "scripts/test-(nvim-.*|terraform.*|nix-layers.*)",
  "# Paths:",
  "// Paths:",
  "mapfile -t changed_all < <(git diff",
  "astral-sh/setup-uv",
  "hashicorp/setup-terraform",
  "cachix/install-nix-action",
  "experimental-features = nix-command flakes",
  "v0.12.6/nvim-linux-x86_64.tar.gz",
]) {
  assert.ok(ci.includes(needle), `ci.yml must wire: ${needle}`);
}

assert.ok(
  !/^ {4}env:\n {6}JITI_PATH: \$\{\{ runner\.temp/m.test(ci),
  "JITI_PATH must not use ${{ runner.temp }} in job-level env (GitHub rejects the workflow)",
);
assert.ok(
  /^ {8}env:\n {10}JITI_PATH: \$\{\{ runner\.temp/m.test(ci),
  "the jiti env must stay on step-level env, where the runner context is allowed",
);

for (const job of ["pi-tests", "nvim-tests", "scripts-tests", "ops-tests", "nix-tests"]) {
  const block = ci.slice(ci.indexOf(`  ${job}:`));
  const body = block.slice(0, block.indexOf("\n  result:") === -1 ? undefined : block.indexOf("\n  result:"));
  assert.ok(body.includes("needs: changes"), `${job} must depend on the changes job`);
  assert.ok(/if:\s*needs\.changes\.outputs\./.test(body), `${job} must be gated on changes outputs`);
}

const exclusions = readFileSync(exclusionsPath, "utf8")
  .split("\n")
  .map((line) => line.replace(/#.*$/, "").trim())
  .filter((line) => line.length > 0);

const git = (...args) => execFileSync("git", ["-C", repoRoot, ...args], { encoding: "utf8" }).split("\n").filter(Boolean);

const discovered = new Set([
  ...git("ls-files", "pi/.pi/agent/extensions/**").filter((f) => f.endsWith(".test.mjs")),
  ...git("ls-files", "agents/**").filter((f) => f.endsWith(".test.mjs")),
  ...git("ls-files", "--cached", "--others", "--exclude-standard", "scripts/test-*"),
  ...git("ls-files", "pi/bin").filter((f) => /^pi\/bin\/test_.*\.py$/.test(f)),
  ...git("ls-files", "nvim/.config/nvim/tests/").filter((f) => f.endsWith("_spec.lua")),
  ...git("ls-files", "scripts/test-terraform*"),
  ...git("ls-files", "--cached", "--others", "--exclude-standard", "scripts/test-nix-layers*"),
]);
assert.ok(discovered.size > 0, "discovery found no test files; the globs are broken");
for (const entry of exclusions) {
  assert.ok(existsSync(join(repoRoot, entry)), `Tier 2 exclusion ${entry} does not exist on disk (deletion lockstep)`);
  assert.ok(discovered.has(entry), `Tier 2 exclusion ${entry} matches no discovery glob (stale entry)`);
}

const FIXED_GATES = {
  pi: ["pi/*", "agents/*", ".github/workflows/ci.yml"],
  nvim: ["nvim/*", "scripts/test-nvim-*", ".github/workflows/ci.yml"],
  scripts: [
    "scripts/*", "install.sh", "Brewfile", "dependencies.json",
    "systemd/*", "launchd/*", "gh-dash/*",
  ],
  ops: ["ops/*", ".github/workflows/ci.yml"],
  nix: [
    "nix/*", "flake.nix", "flake.lock", "tests/stubs/*",
    "scripts/nix-profile-dump", ".github/workflows/ci.yml",
  ],
};
for (const [area, globs] of Object.entries(FIXED_GATES)) {
  for (const g of globs) {
    assert.ok(ci.includes(`'${g}'`), `ci.yml changes job must keep the ${area} gate glob '${g}'`);
  }
}

// type: "# Paths:" for .sh/.py, "// Paths:" for .mjs (node rejects "#"
function headerPrefix(file) {
  return file.endsWith(".mjs") ? "// Paths:" : "# Paths:";
}
function harvestHeader(file) {
  const text = readFileSync(join(repoRoot, file), "utf8");
  const line = text.split("\n").find((l) => l.startsWith(headerPrefix(file)));
  return line ? line.slice(headerPrefix(file).length).split(/[ ,]+/).filter(Boolean) : [];
}

function runnerJob(file) {
  if (/^scripts\/test-nvim-.*\.sh$/.test(file)) return "nvim";
  if (/^scripts\/test-terraform/.test(file)) return "ops";
  if (/^scripts\/test-nix-layers/.test(file)) return "nix";
  return "scripts";
}

const runnable = [...discovered].filter((f) => !exclusions.includes(f) && f.startsWith("scripts/test-"));
const gates = {
  pi: [...FIXED_GATES.pi],
  nvim: [...FIXED_GATES.nvim],
  scripts: [...FIXED_GATES.scripts],
  ops: [...FIXED_GATES.ops],
  nix: [...FIXED_GATES.nix],
};
for (const f of runnable) gates[runnerJob(f)].push(...harvestHeader(f));
const declaredAll = runnable.flatMap(harvestHeader);

function bashMatch(path, pattern) {
  const re =
    "^" +
    pattern.replace(/[.+^${}()|[\]\\?*]/g, (c) => (c === "*" ? ".*" : c === "?" ? "." : "\\" + c)) +
    "$";
  return new RegExp(re).test(path);
}
const gateHits = (changed, globs) => changed.some((f) => globs.some((g) => bashMatch(f, g)));
const effective = (files) =>
  files.filter((f) => !f.endsWith(".md") || declaredAll.some((g) => bashMatch(f, g)));

//    "^# Paths:" form the harvest reads — no silent drift.
for (const f of runnable) {
  const job = runnerJob(f);
  const text = readFileSync(join(repoRoot, f), "utf8");
  const loose = /^[ \t]*(#|\/\/)[ \t]*paths?:/i.test(text);
  const strict = text.split("\n").some((l) => l.startsWith(headerPrefix(f)));
  assert.ok(!loose || strict, `${f} has a paths header in a non-canonical form; use "${headerPrefix(f)} <globs>"`);
  for (const g of harvestHeader(f)) {
    assert.ok(gates[job].includes(g), `${f} declares ${g} but it is not in the ${job} gate (harvest broken)`);
  }
  if (harvestHeader(f).length === 0 && job === "scripts") {
    assert.ok(bashMatch(f, "scripts/*"), `${f} has no "# Paths:" header and is not covered by the scripts/** default gate`);
  }
}

const synthetic = [
  { changed: ["zsh/.zshrc"], entry: "scripts/test-zsh.sh", entryGlobs: ["zsh/**"], job: "scripts" },
  { changed: ["tmux/tmux.conf"], entry: "scripts/test-tmux.sh", entryGlobs: ["tmux/**"], job: "scripts" },
  { changed: ["ghostty/ghostty.config", "terminfo/xterm-ghostty.terminfo"], entry: "scripts/test-ghostty.sh", entryGlobs: ["ghostty/**", "terminfo/xterm-ghostty.terminfo"], job: "scripts" },
  { changed: ["starship/starship.toml"], entry: "scripts/test-config-lint.py", entryGlobs: ["starship/**"], job: "scripts" },
  { changed: ["install.sh", "Brewfile"], entry: "scripts/test-install-smoke.sh", entryGlobs: ["install.sh", "Brewfile"], job: "scripts" },
  { changed: ["nvim/.config/nvim/init.lua"], expect: { nvim: true, scripts: true, nix: true } },
  { changed: ["scripts/test-nvim-octo.sh"], expect: { nvim: true, scripts: true } },
  { changed: ["ops/terraform/main.tf"], expect: { ops: true } },
  { changed: ["nix/modules/core/default.nix"], entry: "scripts/test-nix-layers.sh", entryGlobs: ["nix/**"], job: "nix" },
  { changed: ["flake.lock"], expect: { nix: true, scripts: true } },
  { changed: ["zsh/.zshrc"], expect: { scripts: true, nix: true } },
  { changed: ["pi/.pi/agent/settings.json"], expect: { pi: true, scripts: true, nix: true } },
  { changed: ["pi/bin/pi-stt-worker.py"], expect: { pi: true, scripts: true, nix: true } },
  { changed: ["pi/bin/pi-telegram-daemon.py"], expect: { pi: true, scripts: true, nix: true } },
  { changed: ["pi/.pi/agent/extensions/usage.ts"], expect: { pi: true, scripts: true, nix: true } },
  { changed: ["starship/starship.toml"], expect: { scripts: true, nix: true } },
  { changed: ["agents/.agents/skills/nvim/SKILL.md"], expect: { pi: true, scripts: true, nix: true } },
  { changed: ["nvim/.markdownlint-cli2.yaml"], expect: { nvim: true, scripts: true, nix: true } },
  { changed: ["gh-dash/.config/gh-dash/config.yml"], expect: { scripts: true, nix: true } },
  { changed: ["scripts/auto-git-sync"], expect: { scripts: true } },
  { changed: ["BACKLOG.md", "CONTEXT.md"], expect: { pi: false, nvim: false, scripts: false, ops: false, nix: false } },
  { changed: ["README.md"], expect: { scripts: true } },
];
for (const t of synthetic) {
  if (t.entry && !existsSync(join(repoRoot, t.entry))) continue;
  const changed = effective(t.changed);
  const hits = Object.fromEntries(Object.keys(gates).map((a) => [a, gateHits(changed, gates[a])]));
  if (t.entry) {
    assert.equal(runnerJob(t.entry), t.job, `${t.entry} must be run by the ${t.job} job`);
    for (const g of t.entryGlobs) {
      assert.ok(gates[t.job].includes(g), `${t.entry} declares ${g}; it must sit in the ${t.job} gate`);
    }
    assert.ok(
      gateHits(changed, t.entryGlobs),
      `synthetic diff [${t.changed}] must match the paths ${t.entry} declares`,
    );
    assert.ok(hits[t.job], `synthetic diff [${t.changed}] must trigger the ${t.job} job (runs ${t.entry})`);
  } else {
    const expected = { pi: false, nvim: false, scripts: false, ops: false, nix: false, ...t.expect };
    for (const area of Object.keys(expected)) {
      if (expected[area] === false) {
        assert.equal(hits[area], false, `synthetic diff [${t.changed}] must not trigger ${area}`);
        continue;
      }
      const fixedHit = gateHits(changed, FIXED_GATES[area]);
      const declaredHit = gateHits(
        changed,
        gates[area].filter((g) => !FIXED_GATES[area].includes(g)),
      );
      if (fixedHit) {
        assert.ok(hits[area], `synthetic diff [${t.changed}] must trigger ${area} (fixed gate)`);
      } else if (declaredHit) {
        assert.ok(hits[area], `synthetic diff [${t.changed}] must trigger ${area} (declared by an on-disk entry)`);
      }
    }
  }
}
if (existsSync(join(repoRoot, "scripts/test-zsh.sh"))) {
  assert.deepEqual(harvestHeader("scripts/test-zsh.sh").filter((g) => g === "zsh/**"), ["zsh/**"],
    "scripts/test-zsh.sh must declare zsh/** in its # Paths header");
}

const running = [...discovered].filter((f) => !exclusions.includes(f));
const declared = runnable.filter((f) => harvestHeader(f).length > 0);
console.log(
  `Passed: ${running.length} tests discovered by glob, ${exclusions.length} Tier 2 exclusions all live, ` +
    `${declared.length} entries self-wire their # Paths headers, no trigger paths filter, aggregate result always reports.`,
);
function jobOf(f) {
  if (f.startsWith("scripts/test-")) return runnerJob(f);
  if (f.endsWith("_spec.lua")) return "nvim";
  return "pi";
}
for (const f of running) console.log(`  runs ${f} (${jobOf(f)})`);
for (const f of exclusions) console.log(`  tier2 ${f}`);
