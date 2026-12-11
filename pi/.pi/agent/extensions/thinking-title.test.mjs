// Paths: pi/.pi/agent/extensions/thinking-title.ts
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { HOMEBREW_JITI, NVM_JITI, resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI, NVM_JITI] });
const { createJiti } = require(jitiPath);
const tempRoot = mkdtempSync(join(tmpdir(), "thinking-title-test-"));
writeFileSync(join(tempRoot, "pi-coding-agent.cjs"), 'module.exports = { VERSION: "1.5.0" };\n');
const jiti = createJiti(import.meta.url, {
	alias: { "@earendil-works/pi-coding-agent": join(tempRoot, "pi-coding-agent.cjs") },
});
const mod = jiti("./thinking-title.ts");
const { wordCount, collapseWhitespace, capWords, firstSentence, heuristicTitle, escapeTitle } = mod;

assert.equal(wordCount("  one two   three "), 3);
assert.equal(wordCount(""), 0);
assert.equal(collapseWhitespace(" a\n\n b \t c "), "a b c");
assert.equal(capWords("a b c d", 3), "a b c");
assert.equal(capWords("a b", 3), "a b");
assert.equal(firstSentence("First sentence. Second sentence."), "First sentence");
assert.equal(firstSentence("No terminator at all"), "No terminator at all");
assert.equal(firstSentence("Wait... really?! Yes."), "Wait");
assert.equal(
	heuristicTitle("Checking the result before running the second command. Then more text follows here."),
	"Checking the result before running the second command",
);
assert.equal(heuristicTitle("word ".repeat(40).trim()), "word ".repeat(15).trim());
assert.equal(heuristicTitle(""), "reasoning through the request");
assert.equal(escapeTitle("a * b _ c [d] ~ # e ` f \\ g"), "a \\* b \\_ c \\[d\\] \\~ \\# e \\` f \\\\ g");

const registrations = { transformers: [], commands: new Map(), handlers: new Map() };
mod.default({
	on: (event, handler) => registrations.handlers.set(event, handler),
	registerMarkdownTransformer: (transformer) => registrations.transformers.push(transformer),
	registerCommand: (name, def) => registrations.commands.set(name, def),
});
assert.equal(registrations.transformers.length, 1);
assert.deepEqual([...registrations.handlers.keys()], ["session_start"], "no model-calling message hooks remain");
assert.ok(registrations.commands.has("titles"), "command must be /titles: /thinking is built-in");
const transformer = registrations.transformers[0];
const ctx = (messageType, isStreaming = false) => ({ messageType, isStreaming, availableWidth: 80 });
const userText = "# Heading\n\nbody";
assert.equal(transformer(userText, ctx("user")), userText);
assert.equal(transformer(userText, ctx("assistant")), userText);
assert.match(transformer("Anything at all while streaming", ctx("assistant-thinking", true)), /^[\u2800-\u28FF] thinking$/);
assert.equal(transformer("", ctx("assistant-thinking", true)), "");

const realNow = Date.now;
try {
	Date.now = () => 0;
	const first = transformer("long enough text here", ctx("assistant-thinking", true));
	Date.now = () => 250;
	const second = transformer("long enough text here", ctx("assistant-thinking", true));
	assert.notEqual(first, second, "spinner frame must advance between renders");
	assert.match(second, /^[\u2800-\u28FF] thinking$/);
} finally {
	Date.now = realNow;
}
assert.equal(transformer("Planning\n  the first command.", ctx("assistant-thinking")), "Planning the first command.");
const longThinking =
	"Checking the first result carefully before deciding whether the second command is necessary. " +
	"After that I will run the second command and verify the output.";
const title = "Checking the first result carefully before deciding whether the second command is necessary";
assert.equal(transformer(longThinking, ctx("assistant-thinking")), title);
assert.equal(transformer("Check *this* [path]", ctx("assistant-thinking")), "Check \\*this\\* \\[path\\]");

const hiddenLabels = [];
const extCtx = {
	ui: { setHiddenThinkingLabel: (label) => hiddenLabels.push(label), notify: () => {} },
	get modelRegistry() { assert.fail("thinking titles must not access a model registry"); },
};
registrations.handlers.get("session_start")({}, extCtx);
await registrations.commands.get("titles").handler("", extCtx);
assert.equal(transformer(longThinking, ctx("assistant-thinking")), longThinking, "toggled on shows full text");
await registrations.commands.get("titles").handler("", extCtx);
assert.equal(transformer(longThinking, ctx("assistant-thinking")), title, "toggled off returns to the local title");
assert.deepEqual(hiddenLabels, ["", "", ""], "every hidden label must render no text");

rmSync(tempRoot, { recursive: true, force: true });
console.log("thinking-title tests passed");
