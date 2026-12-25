import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { Decoder, encode } from "./nvim-rpc.mjs";
import { resolveJiti } from "./test-lib/jiti.mjs";

const { createJiti } = createRequire(import.meta.url)(resolveJiti().jitiPath);
const root = mkdtempSync(join(tmpdir(), "nvim-editor-test-"));
const savedPath = process.env.PATH;
const savedCommand = process.env.PI_NVIM_EDITOR_COMMAND;
delete process.env.PI_NVIM_EDITOR_COMMAND;

const FAKE_NVIM = `#!${process.execPath}
import { Decoder, encode } from ${JSON.stringify(new URL("./nvim-rpc.mjs", import.meta.url).href)};
const decoder = new Decoder();
const send = (message) => process.stdout.write(encode(message));
const notify = (method, ...params) => send([2, method, params]);
let text = "";
let byte = 0;
let mode = "i";
let revision = 0;
const state = () => ({ revision, lines: text.split("\\n"), line: text.split("\\n").length - 1, byte, mode, height: 1, above: 0, below: 0 });
const uiMode = (name) => notify("redraw", ["mode_change", [name, 0]], ["flush", []]);
const type = (added) => { text += added; byte = Buffer.byteLength(text.split("\\n").at(-1)); notify("pi_sync", state()); };
process.stdin.on("end", () => process.exit(0));
process.stdin.on("data", (chunk) => {
	for (const [, id, method, params] of decoder.push(chunk)) {
		let result = null;
		if (method === "nvim_ui_attach") {
			notify("redraw", ["grid_resize", [1, params[0], params[1]]], ["mode_change", ["insert", 0]], ["flush", []]);
		} else if (method === "nvim_get_api_info") result = [1, {}];
		else if (method === "nvim_exec_lua" && params[1].length > 1) {
			[revision] = params[1];
			text = params[1][1].join("\\n");
			byte = params[1][3];
			notify("pi_sync", state());
		} else if (method === "nvim_paste") type(params[0]);
		else if (method === "nvim_input") {
			if (params[0] === "<CR>") {
				const lines = text.split("\\n");
				text = "";
				byte = 0;
				notify("pi_submit", lines);
			} else if (params[0] === "<Esc>") { mode = "n"; uiMode("normal"); }
			else if (params[0] === "Q") process.exit(3);
			else type(params[0]);
		}
		send([1, id, null, result]);
	}
});
`;

async function until(check, message) {
	for (let attempt = 0; attempt < 400; attempt++) {
		if (check()) return;
		await new Promise((resolve) => setTimeout(resolve, 10));
	}
	assert.fail(message);
}

try {
	const values = [null, true, false, 0, 127, 128, 70000, -1, -40000, 1.5, "é".repeat(20), "x".repeat(300), "y".repeat(70000), [1, [2]], Array(20).fill("a"), { a: 1, b: { c: [] } }];
	const wire = Buffer.concat(values.map(encode));
	const decoder = new Decoder();
	const decoded = [];
	for (let i = 0; i < wire.length; i += 999) decoded.push(...decoder.push(wire.subarray(i, i + 999)));
	assert.deepEqual(decoded, values, "values survive the wire in arbitrary chunks");
	assert.deepEqual(new Decoder().push(Buffer.from([0xd4, 0, 5, 0xc7, 1, 1, 7])), [5, 7], "buffer and window handles decode to numbers");

	const bin = join(root, "nvim");
	writeFileSync(join(root, "package.json"), '{"type":"module"}');
	writeFileSync(bin, FAKE_NVIM);
	chmodSync(bin, 0o755);
	process.env.PATH = `${root}${delimiter}${savedPath}`;

	const agentStub = join(root, "agent.cjs");
	const tuiStub = join(root, "tui.cjs");
	writeFileSync(
		agentStub,
		`exports.CustomEditor = class {
	constructor(tui, theme, keybindings) {
		Object.assign(this, { tui, keybindings, focused: true, actionHandlers: new Map(), text: "", history: [] });
	}
	borderColor(text) { return text; }
	renderTopBorder(width) { return "─".repeat(width); }
	renderBottomBorder(width) { return "─".repeat(width); }
	render(width) { return [this.renderTopBorder(width), this.text, this.renderBottomBorder(width)]; }
	getPaddingX() { return 0; }
	setPaddingX() {}
	getAutocompleteMaxVisible() { return 5; }
	getText() { return this.text; }
	setText(text) { this.text = text; }
	addToHistory(text) { this.history.push(text); }
};`,
	);
	writeFileSync(
		tuiStub,
		`exports.CURSOR_MARKER = "";
exports.renderFakeCursor = (text) => text;
exports.isKeyRelease = () => false;
exports.decodeKittyPrintable = () => undefined;
exports.parseKey = (data) => ({ "\\r": "enter", "\\x1b": "escape", "\\x17": "ctrl+w", "\\x1b[Z": "shift+tab", "\\x1b[65;2u": "shift+a", "\\x1bx": "alt+x", " ": "space", "\\x1bOP": "f1" })[data] ?? (/^[!-~]$/.test(data) ? data : undefined);
exports.visibleWidth = (text) => text.replace(/\\x1b\\[[0-9;]*m/g, "").length;
exports.truncateToWidth = (text, width) => text.slice(0, width);
exports.SelectList = class {
	constructor(items) { this.items = items; this.index = 0; }
	setSelectedIndex(index) { this.index = index; }
	getSelectedItem() { return this.items[this.index]; }
	handleInput() { this.index++; }
	render() { return this.items.map((item, index) => (index === this.index ? "→ " : "  ") + item.label); }
};`,
	);
	const jiti = createJiti(import.meta.url, {
		alias: { "@earendil-works/pi-coding-agent": agentStub, "@earendil-works/pi-tui": tuiStub },
	});
	const { default: register, NvimGrid, toNvimKeys } = jiti("./nvim-editor.ts");
	const { RoundedEditor } = jiti("./rounded-bar-footer.ts");

	for (const [data, keys] of [["a", "a"], ["<", "<lt>"], ["é", "é"], ["\r", "<CR>"], ["\x1b", "<Esc>"], ["\x17", "<C-w>"], ["\x1b[Z", "<S-Tab>"], ["\x1b[65;2u", "A"], ["\x1bx", "<A-x>"], [" ", "<Space>"], ["\x1bOP", "<F1>"], ["\x1b[999z", ""]]) {
		assert.equal(toNvimKeys(data), keys, `${JSON.stringify(data)} becomes ${keys}`);
	}

	const plain = (rows) => rows.map((row) => row.replace(/\x1b\[[0-9;]*m/g, "").trimEnd());
	const grid = new NvimGrid();
	grid.redraw([["grid_resize", [1, 6, 4]], ["grid_line", [1, 0, 0, [["o", 0], ["n"], ["e"]]], [1, 1, 0, [["=", 0, 3]]], [1, 3, 0, [[":", 0], ["q"]]]]]);
	assert.deepEqual(plain(grid.render(1, false)), ["one", "===", ":q"], "blank rows below the text are dropped, floats and the command line stay");
	grid.redraw([["grid_scroll", [1, 0, 2, 0, 6, 1, 0]]]);
	assert.deepEqual(plain(grid.render(1, false))[0], "===", "scrolling moves rows up");

	const handlers = new Map();
	let command;
	register({ on: (name, handler) => handlers.set(name, handler), registerCommand: (_name, options) => (command = options.handler) });
	const keymap = { "tui.select.confirm": "\r", "tui.select.cancel": "\x1b", "app.interrupt": "\x1b", "app.clear": "\x03", "tui.editor.cursorUp": "\x1b[A", "tui.editor.cursorDown": "\x1b[B", "tui.input.newLine": "\x1b[13;2u", "app.model.select": "\x0c" };
	const keybindings = { matches: (data, id) => keymap[id] === data };
	const submitted = [];
	const changes = [];
	const actions = [];
	const notices = [];
	const provider = {
		getSuggestions: async (lines, line, col) => {
			const prefix = lines[line].slice(0, col);
			const items = ["/model", "/mode-list"].filter((value) => value.startsWith(prefix)).map((value) => ({ value, label: value }));
			return { items, prefix };
		},
		applyCompletion: (_lines, _line, _col, item) => ({ lines: [item.value], cursorLine: 0, cursorCol: item.value.length }),
	};
	const rounded = (tui, theme, keys) => new RoundedEditor(() => ({}), tui, theme, keys);
	let factory = rounded;
	let editor = rounded({}, {}, keybindings);
	const ctx = {
		mode: "tui",
		sessionManager: { getEntries: () => [{ type: "message", message: { role: "user", content: "an earlier prompt" } }] },
		ui: {
			getEditorComponent: () => factory,
			setEditorComponent: (next) => {
				const text = editor.getText();
				factory = next;
				editor = next({ requestRender() {}, terminal: { rows: 30 } }, { selectList: {} }, keybindings);
				editor.onSubmit = (value) => submitted.push(value);
				editor.onChange = (value) => changes.push(value);
				editor.onEscape = () => actions.push("escape");
				editor.actionHandlers.set("app.clear", () => actions.push("clear"));
				editor.actionHandlers.set("app.model.select", () => actions.push("model"));
				editor.setAutocompleteProvider?.(provider);
				editor.setText(text);
			},
			notify: (message) => notices.push(message),
		},
	};

	handlers.get("session_start")({}, ctx);
	await new Promise((resolve) => setTimeout(resolve, 20));
	assert.equal(factory, rounded, "a plain start keeps the normal prompt");

	editor.setText("draft");
	await command("", ctx);
	assert.notEqual(factory, rounded, "the command installs the Neovim prompt");
	assert.equal(editor.getText(), "draft", "the draft moves into Neovim");
	editor.handleInput("!");
	editor.handleInput("\r");
	await until(() => submitted.includes("draft!"), "Enter submits");
	assert.deepEqual(submitted, ["draft!"], "keys typed while Neovim starts are kept");
	assert.match(plain(editor.render(40)).at(-1), /INSERT/, "the bottom border shows the Neovim mode");
	assert.equal(editor.getText(), "", "submitting clears the prompt");

	editor.handleInput("a");
	editor.handleInput("\r");
	editor.handleInput("b");
	await until(() => submitted.at(-1) === "a" && editor.getText() === "b", "keys typed right after Enter stay in the next prompt");
	editor.setText("");

	editor.handleInput("\x1b[A");
	assert.equal(editor.getText(), "an earlier prompt", "Up recalls the session's prompts");
	editor.handleInput("\x1b[B");
	assert.equal(editor.getText(), "", "Down returns to the empty prompt");

	changes.length = 0;
	editor.handleInput("!");
	await until(() => changes.includes("!"), "typing reports onChange, so Pi can show bash mode");
	editor.setText("");

	editor.handleInput("/");
	await until(() => editor.isShowingAutocomplete(), "a slash opens Pi's completion menu");
	assert.ok(plain(editor.render(40)).includes("→ /model"), "the menu renders under the prompt");
	editor.handleInput("\r");
	assert.equal(submitted.at(-1), "/model", "Enter on a command runs it");
	assert.equal(editor.isShowingAutocomplete(), false);

	editor.handleInput("\x1b[200~two\r\n");
	editor.handleInput("lines\x1b[201~");
	await until(() => editor.getText() === "two\nlines", "a paste split across reads arrives whole");
	editor.handleInput("\x0c");
	assert.deepEqual(actions, ["model"], "Pi's shortcuts work while inserting");
	editor.handleInput("\x1b");
	assert.deepEqual(actions, ["model"], "Escape while inserting belongs to Neovim");
	await until(() => editor.render(40).at(-1).includes("NORMAL"), "Neovim enters normal mode");
	editor.handleInput("\x1b");
	editor.handleInput("\x03");
	assert.deepEqual(actions, ["model", "escape", "clear"], "Escape and Ctrl+C in normal mode belong to Pi");

	await command("", ctx);
	assert.ok(editor instanceof RoundedEditor && !editor.nvim, "the command again restores the normal prompt");
	assert.equal(editor.getText(), "two\nlines", "the draft moves back");
	assert.deepEqual(editor.history, ["an earlier prompt"], "the normal prompt keeps its history");

	await command("", ctx);
	await until(() => editor.render(40).at(-1).includes("INSERT"), "the Neovim prompt starts again");
	editor.handleInput("Q");
	await until(() => !editor.nvim, "a Neovim exit restores the normal prompt");
	assert.equal(editor.getText(), "two\nlines", "the draft survives a Neovim exit");
	assert.equal(notices.at(-1), "Neovim prompt off: nvim exited (3)");

	process.env.PI_NVIM_EDITOR_COMMAND = join(root, "missing");
	await command("", ctx);
	await until(() => !editor.nvim, "a missing Neovim restores the normal prompt");
	assert.match(notices.at(-1), /^Neovim prompt off: cannot start/);
	handlers.get("session_shutdown")({}, ctx);
	console.log("nvim-editor: ok");
} finally {
	process.env.PATH = savedPath;
	if (savedCommand !== undefined) process.env.PI_NVIM_EDITOR_COMMAND = savedCommand;
	rmSync(root, { recursive: true, force: true });
}
