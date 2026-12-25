import { relative, resolve, sep, isAbsolute } from "node:path";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { CustomEditor } from "@earendil-works/pi-coding-agent";
import { truncateToWidth, visibleWidth } from "@earendil-works/pi-tui";
import { fastModeSlot, onFastModeChange } from "./fast-mode-slot.mjs";

function formatTokens(count: number): string {
	if (count < 1000) return count.toString();
	if (count < 10000) return `${(count / 1000).toFixed(1)}k`;
	if (count < 1_000_000) return `${Math.round(count / 1000)}k`;
	if (count < 10_000_000) return `${(count / 1_000_000).toFixed(1)}M`;
	return `${Math.round(count / 1_000_000)}M`;
}

function formatCwd(cwd: string, home: string | undefined): string {
	if (!home) return cwd;
	const resolvedCwd = resolve(cwd);
	const resolvedHome = resolve(home);
	const rel = relative(resolvedHome, resolvedCwd);
	const inside = rel === "" || (rel !== ".." && !rel.startsWith(`..${sep}`) && !isAbsolute(rel));
	if (!inside) return cwd;
	return rel === "" ? "~" : `~${sep}${rel}`;
}

export class RoundedEditor extends CustomEditor {
	protected bottomBorder = "";

	constructor(readonly getSpeed: () => TokenSpeed, ...args: ConstructorParameters<typeof CustomEditor>) {
		super(...args);
	}

	protected renderBottomBorder(width: number, hiddenLineCount: number): string {
		this.bottomBorder = super.renderBottomBorder(width, hiddenLineCount);
		return this.bottomBorder;
	}

	protected renderInner(width: number): string[] {
		return super.render(width);
	}

	render(width: number): string[] {
		if (width < 4) return this.renderInner(width);

		const inner = this.renderInner(width - 2);
		if (inner.length === 0) return inner;

		const wall = this.borderColor("│");
		const bottomIdx = inner.indexOf(this.bottomBorder, 1);

		const padInner = (line: string): string => {
			const target = width - 2;
			const w = visibleWidth(line);
			if (w < target) return line + " ".repeat(target - w);
			return truncateToWidth(line, target, "");
		};

		return inner.map((line, i) => {
			if (i === 0) {
				const border = line.replace(/─+(?=(?:\x1b\[[0-9;]*m)*$)/, (fill) => {
					const fast = fastModeSlot().getEnabled();
					const { rate, ttftMs, spinner } = this.getSpeed();
					if (ttftMs !== undefined) {
						const label = ` ${formatSpeedLabel(rate, false, fast, ttftMs, spinner)} `;
						const columns = visibleWidth(label);
						if (columns <= fill.length) return fill.slice(0, -columns) + label;
					}
					const speed = ` ${formatSpeedLabel(rate, false, fast)}`;
					const room = fill.length - visibleWidth(speed);
					if (room < 1) return fill;
					const slot = spinner ?? " ";
					const suffix = room >= 3 && rate !== undefined ? ` ${slot} ` : slot;
					return fill.slice(0, room - suffix.length) + speed + suffix;
				});
				return this.borderColor("╭") + padInner(border) + this.borderColor("╮");
			}
			if (i === bottomIdx) {
				return this.borderColor("╰") + padInner(line) + this.borderColor("╯");
			}
			if (i > bottomIdx) {
				return line;
			}
			return wall + padInner(line) + wall;
		});
	}
}

interface UsageTotals {
	input: number;
	output: number;
	cacheRead: number;
	cacheWrite: number;
	cost: number;
}

const SPINNER = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏";
const STALL_MS = 1000;

class TokenSpeed {
	ttftMs?: number;
	thinkingAt?: number;
	sample?: { at: number; signal?: AbortSignal };
	private lastOutputAt?: number;
	private streamingMs = 0;
	private chars = 0;

	constructor(public rate?: number, public submittedAt?: number) {}

	get spinner(): string | undefined {
		if (!this.sample || this.sample.signal?.aborted) return undefined;
		const now = performance.now();
		if (now - this.sample.at >= STALL_MS) return undefined;
		return SPINNER[Math.floor(now / 80) % SPINNER.length];
	}

	resume(now: number): void {
		if (this.thinkingAt !== undefined && this.lastOutputAt !== undefined) {
			this.lastOutputAt += now - this.thinkingAt;
		}
		this.thinkingAt = undefined;
	}

	output(chars: number, signal?: AbortSignal): void {
		const now = performance.now();
		this.resume(now);
		if (this.lastOutputAt === undefined) {
			if (this.submittedAt !== undefined) this.ttftMs = now - this.submittedAt;
		} else if (now > this.lastOutputAt) {
			this.streamingMs += now - this.lastOutputAt;
			this.chars += chars;
			if (this.streamingMs >= 250) {
				this.rate = (this.chars / 4) / (this.streamingMs / 1000);
				this.sample = { at: now, signal };
			}
		}
		this.lastOutputAt = now;
	}
}

export function formatSpeedLabel(rate: number | null | undefined, exact: boolean, fast: boolean, ttftMs?: number, separator = "·"): string {
	const speed = rate == null ? "-- tok/s" : `${exact ? "" : "~"}${Math.max(1, Math.round(rate))} tok/s`;
	const ttft = ttftMs === undefined ? "" : ` ${separator} ${(ttftMs / 1000).toFixed(1)}s TTFT`;
	return `${fast ? "⚡ " : ""}${speed}${ttft}`;
}

function computeUsage(entries: Iterable<{ type: string; message?: any; usage?: any }>): UsageTotals {
	const totals: UsageTotals = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0 };
	for (const entry of entries) {
		if (entry.type === "message" && entry.message?.role === "assistant") {
			const u = entry.message.usage;
			totals.input += u.input ?? 0;
			totals.output += u.output ?? 0;
			totals.cacheRead += u.cacheRead ?? 0;
			totals.cacheWrite += u.cacheWrite ?? 0;
			totals.cost += u.cost?.total ?? 0;
		} else if (entry.type === "message" && entry.message?.role === "toolResult" && entry.message.usage) {
			const u = entry.message.usage;
			totals.input += u.input ?? 0;
			totals.output += u.output ?? 0;
			totals.cacheRead += u.cacheRead ?? 0;
			totals.cacheWrite += u.cacheWrite ?? 0;
			totals.cost += u.cost?.total ?? 0;
		} else if ((entry.type === "branch_summary" || entry.type === "compaction") && entry.usage) {
			const u = entry.usage;
			totals.input += u.input ?? 0;
			totals.output += u.output ?? 0;
			totals.cacheRead += u.cacheRead ?? 0;
			totals.cacheWrite += u.cacheWrite ?? 0;
			totals.cost += u.cost?.total ?? 0;
		}
	}
	return totals;
}

export default function (pi: ExtensionAPI) {
	let tokenSpeed = new TokenSpeed();
	let requestPromptRender: (() => void) | undefined;

	function startRequest(): void {
		tokenSpeed = new TokenSpeed(tokenSpeed.rate, performance.now());
		requestPromptRender?.();
	}

	function finishRequest(): void {
		if (tokenSpeed.submittedAt === undefined) return;
		tokenSpeed.submittedAt = undefined;
		tokenSpeed.sample = undefined;
		requestPromptRender?.();
	}

	pi.on("turn_start", startRequest);
	pi.on("before_provider_request", startRequest);
	pi.on("message_start", ({ message }) => {
		if (message.role !== "assistant") return;
		if (tokenSpeed.submittedAt === undefined || tokenSpeed.ttftMs !== undefined) startRequest();
	});
	pi.on("message_update", ({ message, assistantMessageEvent: update }, ctx) => {
		if (message.role !== "assistant" || !update || tokenSpeed.submittedAt === undefined) return;
		if (ctx.signal?.aborted) return finishRequest();
		if (update.type === "thinking_start" || update.type === "thinking_delta") {
			tokenSpeed.thinkingAt ??= performance.now();
			if (tokenSpeed.sample) {
				tokenSpeed.sample = undefined;
				requestPromptRender?.();
			}
		} else if (update.type === "thinking_end") {
			tokenSpeed.resume(performance.now());
		} else if ((update.type === "text_delta" || update.type === "toolcall_delta") && update.delta) {
			tokenSpeed.output(update.delta.length, ctx.signal);
			requestPromptRender?.();
		} else if (tokenSpeed.ttftMs === undefined && (
			(update.type === "text_end" && update.content) ||
			(update.type === "toolcall_end" && Object.keys(update.toolCall.arguments).length)
		)) {
			tokenSpeed.output(0);
			requestPromptRender?.();
		}
	});
	pi.on("message_end", ({ message }) => {
		if (message.role !== "assistant" || tokenSpeed.submittedAt === undefined) return;
		if (tokenSpeed.ttftMs === undefined && message.content?.some((block) =>
			(block.type === "text" && block.text) || (block.type === "toolCall" && Object.keys(block.arguments).length)
		)) {
			tokenSpeed.output(0);
		}
		finishRequest();
	});
	pi.on("turn_end", finishRequest);
	pi.on("agent_end", finishRequest);
	pi.on("agent_settled", finishRequest);
	pi.on("session_shutdown", finishRequest);

	pi.on("session_start", (_event, ctx) => {
		tokenSpeed = new TokenSpeed();

		ctx.ui.setEditorComponent((tui, _theme, keybindings) => {
			const ed = new RoundedEditor(() => tokenSpeed, tui, _theme, keybindings, { embedWorkingStatus: true });
			ed.setPaddingX(1);
			return ed;
		});

		ctx.ui.setFooter((_tui, theme, footerData) => {
			const render = () => _tui.requestRender();
			requestPromptRender = render;
			const unsub = footerData.onBranchChange(render);
			const unsubFastMode = onFastModeChange(render);
			return {
				dispose: () => {
					unsub();
					unsubFastMode();
					if (requestPromptRender === render) requestPromptRender = undefined;
				},
				invalidate() {},
				render(width: number): string[] {
					const sm = ctx.sessionManager;
					const entries = [...sm.getEntries()];
					const totals = computeUsage(entries);

					let latestHitRate: number | undefined;
					for (const entry of entries) {
						if (entry.type === "message" && entry.message?.role === "assistant") {
							const u = (entry.message as any).usage;
							const prompt = (u.input ?? 0) + (u.cacheRead ?? 0) + (u.cacheWrite ?? 0);
							latestHitRate = prompt > 0 ? ((u.cacheRead ?? 0) / prompt) * 100 : undefined;
						}
					}

					let folder = formatCwd(sm.getCwd(), process.env.HOME || process.env.USERPROFILE);
					const branch = footerData.getGitBranch();
					if (branch) folder += ` (${branch})`;

					const ctxUsage = ctx.getContextUsage();
					const ctxWindow = ctxUsage?.contextWindow ?? ctx.model?.contextWindow ?? 0;
					const ctxPercent = ctxUsage?.percent;
					const ctxDisplay =
						ctxPercent == null
							? `?/${formatTokens(ctxWindow)}`
							: `${ctxPercent.toFixed(1)}%/${formatTokens(ctxWindow)}`;

					const leftParts: string[] = [theme.fg("dim", folder)];

					if (totals.cost) leftParts.push(theme.fg("dim", `$${totals.cost.toFixed(3)}`));

					if (totals.cacheRead > 0 || totals.cacheWrite > 0) {
						const cacheStr =
							latestHitRate != null
								? `${latestHitRate.toFixed(1)}%/${formatTokens(totals.cacheRead)}`
								: `${formatTokens(totals.cacheRead)}`;
						leftParts.push(theme.fg("dim", cacheStr));
					}

					let compactionStr: string;
					if (ctxPercent != null && ctxPercent > 90) compactionStr = theme.fg("error", ctxDisplay);
					else if (ctxPercent != null && ctxPercent > 70) compactionStr = theme.fg("warning", ctxDisplay);
					else compactionStr = ctxDisplay;
					leftParts.push(theme.fg("dim", compactionStr));

					const left = leftParts.join("  ");

					const modelName = ctx.model?.id || "no-model";
					let right = modelName;
					if (ctx.model?.reasoning) {
						const level = ctx.thinkingLevel || "off";
						right = level === "off" ? `${modelName} • thinking off` : `${modelName} • ${level}`;
					}
					if (footerData.getAvailableProviderCount() > 1 && ctx.model) {
						const withProvider = `(${ctx.model.provider}) ${right}`;
						if (visibleWidth(left) + 2 + visibleWidth(withProvider) <= width) right = withProvider;
					}

					const leftW = visibleWidth(left);
					const rightW = visibleWidth(right);
					let line: string;
					if (leftW + 2 + rightW <= width) {
						const pad = " ".repeat(width - leftW - rightW);
						line = left + pad + theme.fg("dim", right);
					} else {
						const avail = width - leftW - 2;
						if (avail > 0) {
							const truncated = truncateToWidth(right, avail, "");
							const pad = " ".repeat(Math.max(0, width - leftW - visibleWidth(truncated)));
							line = left + pad + theme.fg("dim", truncated);
						} else {
							line = truncateToWidth(left, width, "");
						}
					}
					return [truncateToWidth(line, width, "")];
				},
			};
		});
	});
}
