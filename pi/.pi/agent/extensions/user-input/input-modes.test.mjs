import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { HOMEBREW_JITI, resolveJiti } from "../test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI] });
const { createJiti } = require(jitiPath);
const jiti = createJiti(import.meta.url);
const {
	INPUT_MODES,
	nextInputMode,
	inputModeLabel,
	inputModeHint,
	isInputBoxMode,
} = jiti("./input-modes.ts");

assert.deepEqual(INPUT_MODES, ["answer", "steering", "note", "follow-up"]);
assert.equal(nextInputMode("answer"), "steering");
assert.equal(nextInputMode("steering"), "note");
assert.equal(nextInputMode("note"), "follow-up");
assert.equal(nextInputMode("follow-up"), "answer");

assert.equal(nextInputMode("garbage"), "answer");

for (const mode of INPUT_MODES) {
	assert.ok(inputModeLabel(mode).length > 0, `label for ${mode}`);
}
assert.equal(inputModeLabel("steering"), "Steering");
assert.equal(inputModeLabel("note"), "Note");
assert.equal(inputModeLabel("follow-up"), "Follow-up");

assert.equal(isInputBoxMode("answer"), false);
assert.equal(isInputBoxMode("steering"), true);
assert.equal(isInputBoxMode("note"), true);
assert.equal(isInputBoxMode("follow-up"), true);

assert.ok(inputModeHint("steering").includes("quiz stays open"));

assert.ok(inputModeHint("steering", true).includes("o open files"));
assert.ok(!inputModeHint("steering", false).includes("o open files"));
assert.ok(!inputModeHint("steering").includes("o open files"));

for (const mode of ["steering", "note", "follow-up"]) {
	assert.ok(inputModeHint(mode).includes("Enter"), `hint for ${mode} names Enter`);
	assert.ok(inputModeHint(mode).includes("Tab"), `hint for ${mode} names Tab`);
}

console.log("quiz input-mode cycling tests passed");
