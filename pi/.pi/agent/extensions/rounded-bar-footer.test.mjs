import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { FAST_MODE_SLOT, notifyFastModeChange, setFastModeEnabled } from "./fast-mode-slot.mjs";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);

const root = mkdtempSync(join(tmpdir(), "rounded-bar-footer-test-"));
const savedFastMode = process.env.PI_FAST_MODE;
delete process.env.PI_FAST_MODE;

const ANSI = /\x1b\[[0-9;]*m/g;
const stripAnsi = (text) => text.replace(ANSI, "");
const CURSOR_MARKER = "\x1b_pi:c\x07";
const borderColor = (text) => `\x1b[36m${text}\x1b[0m`;
const statusColor = (text) => `\x1b[33m${text}\x1b[0m`;

function terminalTokens(text) {
	return String(text).match(/\x1b\[[0-9;]*m|\x1b_pi:c\x07|[^]/gu) ?? [];
}

function tokenWidth(token) {
	return token.startsWith("\x1b") ? 0 : token === "⚡" ? 2 : 1;
}

function visibleWidth(text) {
	return terminalTokens(text).reduce((width, token) => width + tokenWidth(token), 0);
}

function truncateToWidth(text, width, ellipsis = "...") {
	if (visibleWidth(text) <= width) return text;
	const suffix = [...ellipsis].slice(0, Math.max(0, width)).join("");
	const limit = Math.max(0, width - visibleWidth(suffix));
	let result = "";
	let columns = 0;
	for (const token of terminalTokens(text)) {
		columns += tokenWidth(token);
		if (columns > limit) break;
		result += token;
	}
	return result + suffix + (text.includes("\x1b[") ? "\x1b[0m" : "");
}

try {
	const agentStub = join(root, "agent.cjs");
	const tuiStub = join(root, "tui.cjs");
	writeFileSync(
		agentStub,
		`const { visibleWidth } = require('./tui.cjs');
class CustomEditor {
  constructor(tui, theme, keybindings, options) {
    this.tui = tui;
    this.options = options;
    this.fixture = { content: () => [], autocomplete: [] };
  }
  setWorkingStatusIndicator(indicator) { this.indicator = indicator; }
  renderTopBorder(width, hiddenLineCount) {
    if (this.fixture.top) return this.fixture.top(width, hiddenLineCount);
    const status = this.options?.embedWorkingStatus && this.indicator?.renderInBorder(Math.max(1, width - 5));
    if (!status || width <= 0) return this.borderColor('─'.repeat(width));
    if (width >= visibleWidth(status) + 5) {
      return this.borderColor('── ') + status + this.borderColor(' ' + '─'.repeat(width - visibleWidth(status) - 4));
    }
    const spinner = this.indicator.renderSpinnerInBorder(width);
    const prefix = Math.min(3, Math.max(0, width - visibleWidth(spinner)));
    return this.borderColor('─'.repeat(prefix)) + spinner + this.borderColor('─'.repeat(Math.max(0, width - prefix - visibleWidth(spinner))));
  }
  renderBottomBorder(width, hiddenLineCount) {
    return this.fixture.bottom?.(width, hiddenLineCount) ?? this.borderColor('─'.repeat(width));
  }
  render(width) {
    const rows = [this.renderTopBorder(width, this.fixture.above ?? 0), ...this.fixture.content(width), this.renderBottomBorder(width, this.fixture.below ?? 0), ...this.fixture.autocomplete];
    this.baseRenderSnapshot = [...rows];
    this.baseRender = Object.freeze(rows);
    return this.baseRender;
  }
  borderColor(text) { return '\\x1b[36m' + text + '\\x1b[0m'; }
  setPaddingX(value) { this.paddingX = value; }
  setText(text) { this.text = text; }
  getText() { return this.text; }
}
module.exports = { CustomEditor };
`,
	);
	writeFileSync(
		tuiStub,
		[terminalTokens, tokenWidth, visibleWidth, truncateToWidth].map(String).join("\n") +
			"\nmodule.exports = { visibleWidth, truncateToWidth };\n",
	);

	const jiti = createJiti(import.meta.url, {
		alias: {
			"@earendil-works/pi-coding-agent": agentStub,
			"@earendil-works/pi-tui": tuiStub,
		},
	});
	const { default: registerFooter, formatSpeedLabel } = jiti("./rounded-bar-footer.ts");

	const bolt = formatSpeedLabel(42, true, true);
	assert.ok(bolt.startsWith("⚡ "), `fast label starts with the bolt: ${JSON.stringify(bolt)}`);
	assert.ok(bolt.includes("42 tok/s"), "the rate survives verbatim");
	assert.equal(formatSpeedLabel(42, true, false), "42 tok/s", "fast off adds no bolt");

	assert.equal(formatSpeedLabel(undefined, false, true), "⚡ -- tok/s", "no rate yet, fast on");
	assert.equal(formatSpeedLabel(undefined, false, false), "-- tok/s", "no rate, fast off is unchanged");
	assert.equal(formatSpeedLabel(null, true, false), "-- tok/s", "an explicit null rate is unchanged");

	assert.equal(formatSpeedLabel(42.4, false, false), "~42 tok/s", "estimated rates keep the tilde");
	assert.equal(formatSpeedLabel(0.1, false, false), "~1 tok/s", "rates clamp at 1");
	assert.equal(formatSpeedLabel(1234, true, false), "1234 tok/s", "exact rates have no tilde");

	delete globalThis[FAST_MODE_SLOT];
	setFastModeEnabled(true);

	const handlers = new Map();
	registerFooter({ on: (name, handler) => handlers.set(name, handler) });
	const sessionStart = handlers.get("session_start");
	assert.equal(typeof sessionStart, "function", "registers session_start");

	let editorFactory;
	let footerFactory;
	const sessionCtx = {
		ui: {
			setEditorComponent: (factory) => {
				editorFactory = factory;
			},
			setFooter: (factory) => {
				footerFactory = factory;
			},
		},
		sessionManager: { getEntries: () => [], getCwd: () => "/tmp/pi-footer" },
		getContextUsage: () => ({ contextWindow: 200_000, percent: 10 }),
		model: { id: "glm-fast-latest", provider: "fireworks", contextWindow: 200_000 },
		thinkingLevel: "off",
	};
	sessionStart({ type: "session_start" }, sessionCtx);
	assert.equal(typeof editorFactory, "function", "mounts the rounded editor");
	assert.equal(typeof footerFactory, "function", "mounts the single-line footer");

	const theme = { fg: (_color, text) => text };
	const editor = editorFactory({ requestRender() {} }, theme, {});
	assert.match(stripAnsi(editor.render(40)[0]), /⚡ -- tok\/s/, "an on session shows the bolt in the bubble");
	setFastModeEnabled(false);
	assert.doesNotMatch(stripAnsi(editor.render(40)[0]), /⚡/, "off hides it again");
	setFastModeEnabled(true);

	assert.equal(visibleWidth(statusColor("⚡ Working")), 10, "ANSI is zero-width and the bolt occupies two columns");
	assert.equal(visibleWidth(CURSOR_MARKER), 0, "the hardware cursor marker occupies no columns");
	assert.equal(stripAnsi(truncateToWidth(statusColor("⚡ status"), 2, "")), "⚡", "truncation respects ANSI and the bolt width");
	assert.equal(stripAnsi(truncateToWidth(statusColor("⚡ status"), 1, "")), "", "truncation never splits a wide bolt");
	assert.equal(editor.options?.embedWorkingStatus, true, "the fourth constructor argument opts into the native indicator");

	const spinner = statusColor("⠋");
	const indicator = {
		label: statusColor("⠋ Working"),
		renderInBorder(width) {
			return visibleWidth(this.label) <= width ? this.label : spinner;
		},
		renderSpinnerInBorder: () => spinner,
	};
	editor.setWorkingStatusIndicator(indicator);
	editor.setText("keep me");
	editor.fixture.content = (width) => {
		const text = ` keep me${CURSOR_MARKER}\x1b[7m \x1b[0m`;
		return [text + " ".repeat(Math.max(0, width - visibleWidth(text)))];
	};

	const renderEditor = (width) => {
		const rows = editor.render(width);
		assert.deepEqual(editor.baseRender, editor.baseRenderSnapshot, "the native render array is not mutated");
		assert.equal(editor.getText(), "keep me", "rendering leaves the editor text untouched");
		for (const row of rows) assert.ok(visibleWidth(row) <= width, `row fits ${width} terminal columns: ${JSON.stringify(row)}`);
		return rows;
	};
	const assertRounded = (rows, bottomIndex) => {
		assert.match(stripAnsi(rows[0]), /^╭.*╮$/, "the native top receives both rounded corners");
		assert.match(stripAnsi(rows[bottomIndex]), /^╰.*╯$/, "the actual native bottom receives both rounded corners");
		for (let i = 1; i < bottomIndex; i++) {
			assert.equal(rows[i], borderColor("│") + editor.baseRender[i] + borderColor("│"), "walls preserve native text, cursor and ANSI bytes");
		}
	};

	let rows = renderEditor(64);
	assertRounded(rows, 2);
	assert.equal(rows.length, editor.baseRender.length, "native Working adds no standalone row");
	assert.equal(rows.join("\n").match(/Working/g)?.length, 1, "exactly one native Working label is present");
	assert.equal(rows.join("\n").match(/⠋/g)?.length, 1, "exactly one native spinner is present");
	assert.ok(rows[0].includes(indicator.label), "the first border row retains the native status and its ANSI color");
	assert.ok(rows[1].includes(CURSOR_MARKER), "the hardware cursor marker survives verbatim");
	assert.match(stripAnsi(rows[0]), /⚡ -- tok\/s/, "spare trailing fill holds the fast-mode speed label");

	const savedNow = Date.now;
	try {
		Date.now = () => 1000;
		handlers.get("message_start")({ message: { role: "assistant" } });
		Date.now = () => 2000;
		handlers.get("message_update")({ message: { role: "assistant", usage: { output: 42 } } });
	} finally {
		Date.now = savedNow;
	}
	rows = renderEditor(64);
	assert.match(stripAnsi(rows[0]), /⚡ 42 tok\/s/, "the measured token rate fits beside the native status");
	const nativePrefix = editor.baseRender[0].replace(/─+(?=\x1b\[0m$)/, "");
	assert.ok(rows[0].startsWith(borderColor("╭") + nativePrefix.slice(0, -4)), "only trailing native border fill is replaced");

	indicator.label = statusColor("⠋ Reading files");
	rows = renderEditor(64);
	assert.ok(rows[0].includes(indicator.label), "a changed native message and color survive without a lifecycle event");
	assert.doesNotMatch(rows.join("\n"), /Working/, "the old native message is not synthesized");
	indicator.label = "";
	rows = renderEditor(64);
	assert.doesNotMatch(rows.join("\n"), /Reading files|Working|⠋/, "an idle native indicator disappears while the assistant turn is active");
	indicator.label = statusColor("⠋ Working");
	editor.setWorkingStatusIndicator(undefined);
	rows = renderEditor(64);
	assert.doesNotMatch(rows.join("\n"), /Working|⠋/, "clearing the native indicator removes it without guessing lifecycle state");
	editor.setWorkingStatusIndicator(indicator);

	editor.fixture.content = () => [];
	rows = renderEditor(28);
	assert.match(stripAnsi(rows[0]), /⚡ 42 tok\/s/, "an exactly fitting speed label uses all remaining fill, counting the bolt as two columns");
	assert.ok(rows[0].includes(indicator.label), "an exactly fitting speed label does not replace native status bytes");
	for (const width of [27, 26, 25, 18, 10, 5, 4, 3, 2, 1]) {
		rows = renderEditor(width);
		assert.doesNotMatch(rows[0], /tok\/s|⚡/, `width ${width} omits speed when trailing fill cannot hold it`);
		if (width < 4) {
			assert.deepEqual(rows, editor.baseRender, "very narrow widths use the unmodified native render");
		} else {
			assert.equal(rows[0], borderColor("╭") + editor.baseRender[0] + borderColor("╮"), "narrow layouts preserve the exact native status row");
			assertRounded(rows, 1);
		}
	}

	const autocomplete = [" /help  show help", " ────────────────"];
	editor.fixture.autocomplete = autocomplete;
	editor.fixture.content = (width) => [" draft".padEnd(width)];
	rows = renderEditor(64);
	assertRounded(rows, 2);
	assert.deepEqual(rows.slice(3), autocomplete, "autocomplete after the real bottom stays byte-for-byte unchanged with a labeled top");

	const centeredBorder = (width, label) => {
		const left = Math.floor((width - visibleWidth(label)) / 2);
		return borderColor("─".repeat(left) + label + "─".repeat(width - left - visibleWidth(label)));
	};
	editor.fixture.above = 12;
	editor.fixture.below = 34;
	editor.fixture.top = (width, hidden) => {
		const label = ` ↑ ${hidden} more `;
		const start = Math.floor((width - visibleWidth(label)) / 2);
		return borderColor("── ") + indicator.label + borderColor(` ${"─".repeat(start - 4 - visibleWidth(indicator.label))}${label}${"─".repeat(width - start - visibleWidth(label))}`);
	};
	editor.fixture.bottom = (width, hidden) => centeredBorder(width, ` ↓ ${hidden} more `);
	rows = renderEditor(64);
	assertRounded(rows, 2);
	for (const [index, label] of [[0, " ↑ 12 more "], [2, " ↓ 34 more "]]) {
		assert.equal(stripAnsi(rows[index]).indexOf(label), stripAnsi(editor.baseRender[index]).indexOf(label) + 1, "native overflow labels keep their centered column");
	}
	assert.equal(rows[2], borderColor("╰") + editor.baseRender[2] + borderColor("╯"), "the entire native bottom overflow row is preserved");
	assert.deepEqual(rows.slice(3), autocomplete, "centered overflow borders do not absorb autocomplete rows");
	assert.ok(rows[0].includes(indicator.label), "the native status survives beside centered overflow");
	assert.match(stripAnsi(rows[0]), /⚡ 42 tok\/s/, "speed uses only spare fill after centered overflow");

	delete editor.fixture.top;
	editor.fixture.bottom = () => borderColor("───...");
	editor.fixture.content = () => [" draft"];
	editor.fixture.autocomplete = [" /help"];
	rows = renderEditor(8);
	assertRounded(rows, 2);
	assert.equal(rows[2], borderColor("╰") + borderColor("───...") + borderColor("╯"), "a truncated native bottom is located without a dash or arrow heuristic");
	assert.deepEqual(rows.slice(3), [" /help"], "autocomplete stays unchanged after a truncated bottom");

	let renders = 0;
	const footer = footerFactory(
		{
			requestRender: () => {
				renders++;
			},
		},
		theme,
		{
			onBranchChange: () => () => {},
			getGitBranch: () => "feat/fast-command",
			getAvailableProviderCount: () => 1,
		},
	);
	const line = footer.render(80);
	assert.match(stripAnsi(line[0]), /glm-fast-latest/, "the footer still renders the model");

	const beforeToggle = renders;
	notifyFastModeChange();
	assert.equal(renders, beforeToggle + 1, "a fast-mode change repaints through requestRender");

	footer.dispose();
	notifyFastModeChange();
	assert.equal(renders, beforeToggle + 1, "dispose unsubscribes the repaint listener");

	console.log("rounded-bar-footer.test.mjs: all assertions passed");
} finally {
	delete globalThis[FAST_MODE_SLOT];
	if (savedFastMode === undefined) delete process.env.PI_FAST_MODE;
	else process.env.PI_FAST_MODE = savedFastMode;
	rmSync(root, { recursive: true, force: true });
}
