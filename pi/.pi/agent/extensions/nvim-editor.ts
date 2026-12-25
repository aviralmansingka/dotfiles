import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import {
	type AutocompleteProvider,
	CURSOR_MARKER,
	decodeKittyPrintable,
	isKeyRelease,
	parseKey,
	renderFakeCursor,
	SelectList,
	type TuiMouseEvent,
	type TuiMouseEventResult,
	truncateToWidth,
	visibleWidth,
} from "@earendil-works/pi-tui";
import { connectNvim } from "./nvim-rpc.mjs";
import { RoundedEditor } from "./rounded-bar-footer.ts";

const ENABLED_SLOT = Symbol.for("pi/nvim-editor-enabled");
const SETUP_LUA = `
local channel = ...
local group = vim.api.nvim_create_augroup("PiPrompt", {})
vim.cmd("silent! only | enew")
local buffer = vim.api.nvim_get_current_buf()
vim.bo.buftype = "nofile"
vim.bo.filetype = "markdown"
vim.b.completion = false

local screen = { laststatus = 0, showtabline = 0, cmdheight = 0, ruler = false, showmode = false }
local window = {
	winbar = "",
	number = false,
	relativenumber = false,
	signcolumn = "no",
	foldcolumn = "0",
	cursorline = false,
	colorcolumn = "",
	list = false,
	wrap = true,
	linebreak = true,
	conceallevel = 0,
	scrolloff = 0,
	fillchars = "eob: ",
}

local function bare()
	for name, value in pairs(screen) do
		if vim.o[name] ~= value then vim.o[name] = value end
	end
	if vim.api.nvim_get_current_buf() ~= buffer then return end
	for name, value in pairs(window) do
		if vim.wo[name] ~= value then vim.wo[name] = value end
	end
end

_G.pi_prompt_revision = 0
function _G.pi_prompt_sync()
	if vim.api.nvim_get_current_buf() ~= buffer then return end
	local height = vim.api.nvim_win_text_height(0, {}).all
	if height <= vim.api.nvim_win_get_height(0) and vim.fn.line("w0") > 1 then
		vim.fn.winrestview({ topline = 1, skipcol = 0 })
	end
	local cursor = vim.api.nvim_win_get_cursor(0)
	vim.rpcnotify(channel, "pi_sync", {
		revision = pi_prompt_revision,
		lines = vim.api.nvim_buf_get_lines(buffer, 0, -1, false),
		line = cursor[1] - 1,
		byte = cursor[2],
		mode = vim.api.nvim_get_mode().mode,
		height = height,
		above = vim.fn.line("w0") - 1,
		below = vim.fn.line("$") - vim.fn.line("w$"),
	})
end

vim.api.nvim_create_autocmd({ "BufEnter", "WinEnter", "VimResized", "OptionSet" }, {
	group = group,
	callback = function() vim.schedule(bare) end,
})
vim.api.nvim_create_autocmd(
	{ "TextChanged", "TextChangedI", "TextChangedP", "CursorMoved", "CursorMovedI", "ModeChanged", "VimResized", "WinScrolled" },
	{ group = group, callback = pi_prompt_sync }
)
vim.keymap.set({ "i", "n" }, "<CR>", function()
	local lines = vim.api.nvim_buf_get_lines(buffer, 0, -1, false)
	vim.api.nvim_buf_set_lines(buffer, 0, -1, false, {})
	vim.rpcnotify(channel, "pi_submit", lines)
	vim.cmd("startinsert")
end, { buffer = buffer, silent = true })
bare()
vim.cmd("startinsert")
`;
const SET_TEXT_LUA = `
local revision, lines, line, byte, insert = ...
_G.pi_prompt_revision = revision
vim.api.nvim_buf_set_lines(0, 0, -1, false, lines)
vim.api.nvim_win_set_cursor(0, { line + 1, byte })
if insert then vim.cmd("startinsert") end
pi_prompt_sync()
`;
const KEY_NAMES: Record<string, string> = {
	enter: "CR",
	escape: "Esc",
	backspace: "BS",
	delete: "Del",
	tab: "Tab",
	space: "Space",
	up: "Up",
	down: "Down",
	left: "Left",
	right: "Right",
	home: "Home",
	end: "End",
	insert: "Insert",
	pageUp: "PageUp",
	pageDown: "PageDown",
	"<": "lt",
	"\\": "Bslash",
	"|": "Bar",
};
const MODIFIERS: Record<string, string> = { ctrl: "C-", alt: "A-", shift: "S-", super: "D-" };

export function toNvimKeys(data: string): string {
	const printable = decodeKittyPrintable(data);
	if (printable !== undefined) return printable.replaceAll("<", "<lt>");
	const key = parseKey(data);
	if (!key) return data.startsWith("\x1b") ? "" : data.replaceAll("<", "<lt>");
	const parts = key === "+" ? ["+"] : key.endsWith("++") ? [...key.slice(0, -2).split("+"), "+"] : key.split("+");
	const name = parts.pop() as string;
	if (name.length === 1 && parts.join() === "shift") return toNvimKeys(name.toUpperCase());
	const modifiers = parts.map((part) => MODIFIERS[part] ?? "").join("");
	const nvimName = KEY_NAMES[name] ?? (/^f\d+$/.test(name) ? name.toUpperCase() : name);
	return modifiers || nvimName.length > 1 ? `<${modifiers}${nvimName}>` : nvimName;
}

interface Cell {
	text: string;
	highlight: number;
}

const blankRow = (width: number): Cell[] => Array.from({ length: width }, () => ({ text: " ", highlight: 0 }));

export class NvimGrid {
	mode = "insert";
	private rows: Cell[][] = [];
	private styles = new Map<number, string>();
	private cursor = { row: 0, column: 0 };

	redraw(events: any[][]): void {
		for (const [name, ...calls] of events) {
			for (const args of calls) this.apply(name, args);
		}
	}

	private apply(name: string, args: any[]): void {
		if (name === "grid_resize") {
			const [, width, height] = args;
			this.rows = Array.from({ length: height }, (_, row) =>
				blankRow(width).map((blank, column) => this.rows[row]?.[column] ?? blank),
			);
		} else if (name === "grid_clear") {
			this.rows = this.rows.map((row) => blankRow(row.length));
		} else if (name === "grid_line") {
			const [, row, start, cells] = args;
			let column = start;
			let highlight = 0;
			for (const [text, nextHighlight = highlight, repeat = 1] of cells) {
				highlight = nextHighlight;
				for (let i = 0; i < repeat; i++) this.rows[row][column++] = { text, highlight };
			}
		} else if (name === "grid_scroll") {
			const [, top, bottom, left, right, count] = args;
			const before = this.rows.map((row) => [...row]);
			for (let row = top; row < bottom; row++) {
				if (row + count < top || row + count >= bottom) continue;
				for (let column = left; column < right; column++) this.rows[row][column] = before[row + count][column];
			}
		} else if (name === "grid_cursor_goto") {
			this.cursor = { row: args[1], column: args[2] };
		} else if (name === "mode_change") {
			this.mode = args[0];
		} else if (name === "hl_attr_define") {
			this.styles.set(args[0], this.style(args[1]));
		}
	}

	private style(attributes: Record<string, any>): string {
		const codes: (string | number)[] = [0];
		if (attributes.bold) codes.push(1);
		if (attributes.italic) codes.push(3);
		if (attributes.underline || attributes.undercurl || attributes.underdouble) codes.push(4);
		if (attributes.reverse) codes.push(7);
		if (attributes.strikethrough) codes.push(9);
		for (const [layer, color] of [[38, attributes.foreground], [48, attributes.background]]) {
			if (color !== undefined) codes.push(layer, 2, (color >> 16) & 255, (color >> 8) & 255, color & 255);
		}
		return `\x1b[${codes.join(";")}m`;
	}

	render(textHeight: number, focused: boolean): string[] {
		return this.rows.flatMap((row, rowIndex) => {
			if (rowIndex >= textHeight && row.every(({ text }) => !text.trim())) return [];
			let line = "";
			let highlight = -1;
			for (const [column, cell] of row.entries()) {
				if (cell.text === "") continue;
				const atCursor = focused && rowIndex === this.cursor.row && column === this.cursor.column;
				if (atCursor || cell.highlight !== highlight) line += this.styles.get(cell.highlight) ?? "\x1b[0m";
				highlight = atCursor ? -1 : cell.highlight;
				line += atCursor ? CURSOR_MARKER + renderFakeCursor(cell.text) : cell.text;
			}
			return `${line}\x1b[0m`;
		});
	}
}

interface PromptState {
	revision: number;
	lines: string[];
	line: number;
	byte: number;
	mode: string;
	height: number;
	above: number;
	below: number;
}

interface Completion {
	list: SelectList;
	prefix: string;
}

export class NvimEditor extends RoundedEditor {
	private readonly grid = new NvimGrid();
	private readonly nvim: ReturnType<typeof connectNvim>;
	private ready = false;
	private typedEarly: string[] = [];
	private size = { width: 80, height: 5 };
	private prompt: PromptState = { revision: 0, lines: [""], line: 0, byte: 0, mode: "i", height: 1, above: 0, below: 0 };
	private provider?: AutocompleteProvider;
	private completion?: Completion;
	private completionRequest?: AbortController;
	private readonly prompts: string[] = [];
	private promptIndex = -1;
	private pasteBuffer?: string;
	private contentRows = 1;

	constructor(
		command: string,
		onExit: (reason: string) => void,
		private readonly args: ConstructorParameters<typeof RoundedEditor>,
	) {
		super(...args);
		this.nvim = connectNvim(command, {
			onExit,
			onNotify: (method: string, params: any[]) => this.notified(method, params),
		});
		this.start().catch((error) => onExit(error.message));
	}

	private async start(): Promise<void> {
		const { width, height } = this.size;
		await this.nvim.request("nvim_ui_attach", width, height, { ext_linegrid: true, rgb: true });
		const [channel] = await this.nvim.request("nvim_get_api_info");
		await this.nvim.request("nvim_exec_lua", SETUP_LUA, [channel]);
		this.ready = true;
		if (this.getText()) this.write(true);
		for (const data of this.typedEarly.splice(0)) this.handleInput(data);
		this.tui.requestRender();
	}

	dispose(): void {
		this.completionRequest?.abort();
		this.nvim.dispose();
	}

	private notified(method: string, params: any[]): void {
		if (method === "redraw") {
			this.grid.redraw(params);
			if (params.some(([name]) => name === "flush")) this.tui.requestRender();
		} else if (method === "pi_sync" && this.ready) {
			this.synced(params[0]);
		} else if (method === "pi_submit") {
			this.prompt = { ...this.prompt, lines: [""], line: 0, byte: 0, height: 1, above: 0, below: 0 };
			this.onChange?.("");
			this.submit(params[0]);
		}
	}

	private synced(state: PromptState): void {
		if (state.revision !== this.prompt.revision) return;
		const { lines, line, byte } = this.prompt;
		const textChanged = state.lines.join("\n") !== lines.join("\n");
		const cursorMoved = state.line !== line || state.byte !== byte;
		this.prompt = state;
		if (textChanged) this.onChange?.(this.getText());
		if (!state.mode.startsWith("i")) this.closeCompletion();
		else if (textChanged) this.suggest(false);
		else if (cursorMoved) this.closeCompletion();
		this.tui.requestRender();
	}

	private write(insert = false): void {
		if (!this.ready) return;
		const { revision, lines, line, byte } = this.prompt;
		this.nvim
			.request("nvim_exec_lua", SET_TEXT_LUA, [revision, lines, line, byte, insert])
			.catch(() => {});
	}

	private replace(lines: string[], line: number, column: number, insert = false): void {
		const changed = lines.join("\n") !== this.getText();
		this.closeCompletion();
		this.prompt = { ...this.prompt, revision: this.prompt.revision + 1, lines, line, byte: Buffer.byteLength(lines[line].slice(0, column)) };
		this.write(insert);
		if (changed) this.onChange?.(this.getText());
		this.tui.requestRender();
	}

	private submit(lines: string[]): void {
		this.promptIndex = -1;
		this.closeCompletion();
		this.tui.requestRender();
		this.onSubmit?.(lines.join("\n").trim());
	}

	getText(): string {
		return this.prompt.lines.join("\n");
	}

	getExpandedText(): string {
		return this.getText();
	}

	getLines(): string[] {
		return [...this.prompt.lines];
	}

	getCursor(): { line: number; col: number } {
		const { lines, line, byte } = this.prompt;
		return { line, col: Buffer.from(lines[line]).subarray(0, byte).toString().length };
	}

	setText(text: string): void {
		this.promptIndex = -1;
		if (text !== this.getText()) this.setLines(text, "end");
	}

	private setLines(text: string, cursor: "start" | "end"): void {
		const lines = text.replace(/\r\n?/g, "\n").split("\n");
		const line = cursor === "start" ? 0 : lines.length - 1;
		this.replace(lines, line, cursor === "start" ? 0 : lines[line].length);
	}

	insertTextAtCursor(text: string): void {
		this.nvim.request("nvim_paste", text.replace(/\r\n?/g, "\n"), false, -1).catch(() => {});
	}

	addToHistory(text: string): void {
		const prompt = text.trim();
		if (!prompt) return;
		if (this.prompts.includes(prompt)) this.prompts.splice(this.prompts.indexOf(prompt), 1);
		this.prompts.unshift(prompt);
		this.prompts.splice(100);
	}

	private browseHistory(data: string): boolean {
		const older = this.keybindings.matches(data, "tui.editor.cursorUp");
		const newer = this.keybindings.matches(data, "tui.editor.cursorDown");
		const previous = this.keybindings.matches(data, "tui.editor.historyPrevious");
		const next = this.keybindings.matches(data, "tui.editor.historyNext");
		if (!older && !newer && !previous && !next) return false;
		const { lines, line } = this.prompt;
		const browsing = this.promptIndex >= 0 && this.getText() === this.prompts[this.promptIndex];
		if (!browsing) this.promptIndex = -1;
		if (older && (line > 0 || (!browsing && this.getText()))) return false;
		if (newer && (!browsing || line < lines.length - 1)) return false;
		const index = this.promptIndex + (older || previous ? 1 : -1);
		if (index < -1 || index >= this.prompts.length) return true;
		this.setLines(this.prompts[index] ?? "", older || previous ? "start" : "end");
		this.promptIndex = index;
		return true;
	}

	setAutocompleteProvider(provider: AutocompleteProvider): void {
		this.closeCompletion();
		this.provider = provider;
	}

	isShowingAutocomplete(): boolean {
		return this.completion !== undefined;
	}

	get capturesViewportInput(): boolean {
		return this.isShowingAutocomplete();
	}

	private closeCompletion(): void {
		this.completionRequest?.abort();
		this.completionRequest = undefined;
		this.completion = undefined;
	}

	private beforeCursor(): string {
		const { line, col } = this.getCursor();
		return this.prompt.lines[line].slice(0, col);
	}

	private inCommandName(): boolean {
		return this.prompt.line === 0 && /^\s*\/\S*$/.test(this.beforeCursor());
	}

	private completes(): boolean {
		const before = this.beforeCursor();
		if (this.prompt.line === 0 && before.trimStart().startsWith("/")) return true;
		const token = before.match(/(?:^|\s)(@"[^"]*|\S+)$/)?.[1];
		return token !== undefined && ["@", "#", ...(this.provider?.triggerCharacters ?? [])].includes(token[0]);
	}

	private async suggest(explicit: boolean): Promise<void> {
		const provider = this.provider;
		const { line, col } = this.getCursor();
		const { lines } = this.prompt;
		const force = explicit && !this.inCommandName();
		this.completionRequest?.abort();
		if (!provider || (!explicit && !this.completes())) return this.closeCompletion();
		if (force && provider.shouldTriggerFileCompletion?.(lines, line, col) === false) return;
		const request = new AbortController();
		this.completionRequest = request;
		const found = await provider.getSuggestions(lines, line, col, { signal: request.signal, force }).catch(() => null);
		if (request.signal.aborted) return;
		this.completion = undefined;
		if (found?.items.length) {
			const layout = found.prefix.startsWith("/") ? { minPrimaryColumnWidth: 12, maxPrimaryColumnWidth: 32 } : undefined;
			const list = new SelectList(found.items, this.getAutocompleteMaxVisible(), this.args[2].selectList, layout);
			const exact = found.items.findIndex(({ value }) => value === found.prefix);
			const closest = exact < 0 && found.prefix ? found.items.findIndex(({ value }) => value.startsWith(found.prefix)) : exact;
			if (closest >= 0) list.setSelectedIndex(closest);
			list.onSelect = () => this.applyCompletion();
			this.completion = { list, prefix: found.prefix };
			if (force && found.items.length === 1) this.applyCompletion();
		}
		this.tui.requestRender();
	}

	private applyCompletion(): boolean {
		const item = this.completion?.list.getSelectedItem();
		if (!item || !this.provider || !this.completion) return false;
		const { line, col } = this.getCursor();
		const result = this.provider.applyCompletion(this.getLines(), line, col, item, this.completion.prefix);
		this.replace(result.lines, result.cursorLine, result.cursorCol, true);
		return true;
	}

	protected confirmAutocomplete(): "none" | "applied" | "submit" {
		const command = this.inCommandName();
		if (!this.applyCompletion()) return "none";
		return command ? "submit" : "applied";
	}

	private handleCompletion(data: string): boolean {
		if (!this.completion) return false;
		const matches = (binding: any) => this.keybindings.matches(data, binding);
		if (matches("tui.select.cancel")) {
			this.closeCompletion();
			this.tui.requestRender();
		} else if (["tui.select.up", "tui.select.down", "tui.select.pageUp", "tui.select.pageDown"].some(matches)) {
			this.completion.list.handleInput(data);
			this.tui.requestRender();
		} else if (matches("tui.input.tab")) {
			this.applyCompletion();
		} else if (matches("tui.select.confirm")) {
			if (this.confirmAutocomplete() === "submit") {
				const lines = this.getLines();
				this.replace([""], 0, 0, true);
				this.submit(lines);
			}
		} else {
			return false;
		}
		return true;
	}

	private handleApp(data: string): boolean {
		const matches = (binding: any) => this.keybindings.matches(data, binding);
		if (this.onExtensionShortcut?.(data)) return true;
		if (matches("app.clipboard.pasteImage")) {
			this.onPasteImage?.();
			return true;
		}
		if (matches("app.interrupt")) {
			if (this.grid.mode !== "normal") return false;
			this.onEscape?.();
			return true;
		}
		if (matches("app.exit")) {
			if (this.getText()) return false;
			this.onCtrlD?.();
			return true;
		}
		for (const [action, handler] of this.actionHandlers) {
			if (["app.interrupt", "app.exit"].includes(action) || !matches(action)) continue;
			if (action === "app.clear" && this.grid.mode !== "normal") return false;
			handler();
			return true;
		}
		return false;
	}

	private handlePaste(data: string): boolean {
		if (this.pasteBuffer === undefined) {
			if (!data.startsWith("\x1b[200~")) return false;
			this.pasteBuffer = "";
			data = data.slice(6);
		}
		this.pasteBuffer += data;
		const end = this.pasteBuffer.indexOf("\x1b[201~");
		if (end < 0) return true;
		const pasted = this.pasteBuffer.slice(0, end);
		const rest = this.pasteBuffer.slice(end + 6);
		this.pasteBuffer = undefined;
		this.insertTextAtCursor(pasted);
		if (rest) this.handleInput(rest);
		return true;
	}

	handleInput(data: string): void {
		if (!this.ready) return void this.typedEarly.push(data);
		if (this.handlePaste(data) || isKeyRelease(data)) return;
		if (this.handleCompletion(data) || this.handleApp(data)) return;
		const insert = this.grid.mode === "insert";
		if (insert || this.grid.mode === "normal") {
			if (this.browseHistory(data)) return;
			if (data === "\n" || this.keybindings.matches(data, "tui.input.newLine")) return this.insertTextAtCursor("\n");
		}
		if (insert && this.keybindings.matches(data, "tui.input.tab")) return void this.suggest(true);
		const keys = toNvimKeys(data);
		if (keys) this.nvim.request("nvim_input", keys).catch(() => {});
	}

	handleMouse(event: TuiMouseEvent): TuiMouseEventResult | undefined {
		const padding = 1 + this.getPaddingX();
		const row = event.y - 1;
		const menuRow = row - this.contentRows - 1;
		if (this.completion && menuRow >= 0) {
			const result = this.completion.list.handleMouse({
				...event,
				x: event.x - padding,
				y: menuRow,
				width: event.width - 2 * padding,
				height: event.height - this.contentRows - 2,
			});
			return result && { ...result, focus: true };
		}
		if (event.type !== "click" || event.button !== "left") return undefined;
		if (row >= 0 && row < this.contentRows) {
			const column = Math.max(0, event.x - padding);
			this.nvim.request("nvim_input_mouse", "left", "press", "", 0, row, column).catch(() => {});
			this.nvim.request("nvim_input_mouse", "left", "release", "", 0, row, column).catch(() => {});
		}
		return { handled: true, focus: true };
	}

	private fit(width: number): void {
		const height = Math.max(5, Math.floor(this.tui.terminal.rows * 0.3));
		if (!this.ready || (width === this.size.width && height === this.size.height)) return;
		this.size = { width, height };
		this.nvim.request("nvim_ui_try_resize", width, height).catch(() => {});
	}

	protected renderInner(width: number): string[] {
		const margin = " ".repeat(Math.min(this.getPaddingX(), Math.floor((width - 1) / 2)));
		const columns = Math.max(1, width - 2 * margin.length);
		this.fit(columns);
		const pad = (line: string) => {
			const fitted = visibleWidth(line) > columns ? truncateToWidth(line, columns, "") : line;
			return margin + fitted + " ".repeat(columns - visibleWidth(fitted)) + margin;
		};
		const content = this.ready ? this.grid.render(this.prompt.height, this.focused) : this.prompt.lines;
		this.contentRows = content.length;
		return [
			this.renderTopBorder(width, this.prompt.above),
			...content.map(pad),
			this.renderBottomBorder(width, this.prompt.below),
			...(this.completion?.list.render(columns).map(pad) ?? []),
		];
	}

	protected renderBottomBorder(width: number, hiddenLineCount: number): string {
		const border = super.renderBottomBorder(width, hiddenLineCount);
		const label = ` ${this.ready ? this.grid.mode.split("_")[0].toUpperCase() : "STARTING"} `;
		if (hiddenLineCount || width < label.length + 4) return border;
		this.bottomBorder = this.borderColor(`──${label}${"─".repeat(width - label.length - 2)}`);
		return this.bottomBorder;
	}
}

function pastPrompts(ctx: ExtensionContext): string[] {
	return ctx.sessionManager.getEntries().flatMap((entry) => {
		if (entry.type !== "message" || entry.message.role !== "user") return [];
		const { content } = entry.message;
		if (typeof content === "string") return [content];
		return [content.flatMap((block) => (block.type === "text" ? [block.text] : [])).join("\n")];
	});
}

export default function (pi: ExtensionAPI) {
	const shared = globalThis as Record<symbol, boolean | undefined>;
	let active: NvimEditor | undefined;
	let restore: (() => void) | undefined;

	function disable(): void {
		const editor = active;
		active = undefined;
		restore?.();
		editor?.dispose();
	}

	function enable(ctx: ExtensionContext): void {
		const previous = ctx.ui.getEditorComponent();
		type Factory = NonNullable<typeof previous>;
		const withHistory = (factory: Factory): Factory => (...args) => {
			const editor = factory(...args);
			for (const prompt of pastPrompts(ctx)) editor.addToHistory?.(prompt);
			return editor;
		};
		restore = () => ctx.ui.setEditorComponent(previous && withHistory(previous));
		ctx.ui.setEditorComponent(
			withHistory((tui, theme, keybindings) => {
				const { getSpeed } = previous?.(tui, theme, keybindings) as RoundedEditor;
				const editor = new NvimEditor(
					process.env.PI_NVIM_EDITOR_COMMAND || "nvim",
					(reason) => {
						if (active !== editor) return;
						shared[ENABLED_SLOT] = false;
						disable();
						ctx.ui.notify(`Neovim prompt off: ${reason}`, "warning");
					},
					[getSpeed, tui, theme, keybindings, { embedWorkingStatus: true }],
				);
				active = editor;
				return editor;
			}),
		);
	}

	pi.registerCommand("nvim-editor", {
		description: "Toggle the Neovim prompt",
		handler: async (_args, ctx) => {
			if (ctx.mode !== "tui") return;
			shared[ENABLED_SLOT] = !active;
			if (active) disable();
			else enable(ctx);
			ctx.ui.notify(`Neovim prompt ${active ? "on" : "off"}`, "info");
		},
	});
	pi.on("session_start", (_event, ctx) => {
		if (ctx.mode === "tui" && shared[ENABLED_SLOT]) setTimeout(() => enable(ctx), 0);
	});
	pi.on("session_shutdown", () => {
		active?.dispose();
		active = undefined;
	});
}
