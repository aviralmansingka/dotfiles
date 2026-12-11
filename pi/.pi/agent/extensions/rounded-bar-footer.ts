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

class RoundedEditor extends CustomEditor {
	private bottomBorder = "";

	protected renderBottomBorder(width: number, hiddenLineCount: number): string {
		this.bottomBorder = super.renderBottomBorder(width, hiddenLineCount);
		return this.bottomBorder;
	}

	render(width: number): string[] {
		if (width < 4) return super.render(width);

		const inner = super.render(width - 2);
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
					for (const ttft of [tokenSpeed.ttftMs, undefined]) {
						const label = ` ${formatSpeedLabel(tokenSpeed.rate, false, fast, ttft)} `;
						const columns = visibleWidth(label);
						if (columns <= fill.length) return fill.slice(0, -columns) + label;
					}
					return fill;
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

class TokenSpeed {
	submittedAt?: number;
	ttftMs?: number;
	thinkingAt?: number;
	private lastOutputAt?: number;
	private streamingMs = 0;
	private chars = 0;

	get rate(): number | undefined {
		if (this.streamingMs < 250) return undefined;
		return (this.chars / 4) / (this.streamingMs / 1000);
	}

	resume(now: number): void {
		if (this.thinkingAt !== undefined && this.lastOutputAt !== undefined) {
			this.lastOutputAt += now - this.thinkingAt;
		}
		this.thinkingAt = undefined;
	}

	output(chars: number): void {
		const now = performance.now();
		this.resume(now);
		if (this.lastOutputAt === undefined) {
			if (this.submittedAt !== undefined) this.ttftMs = now - this.submittedAt;
		} else if (now > this.lastOutputAt) {
			this.streamingMs += now - this.lastOutputAt;
			this.chars += chars;
		}
		this.lastOutputAt = now;
	}
}

let tokenSpeed = new TokenSpeed();

export function formatSpeedLabel(rate: number | null | undefined, exact: boolean, fast: boolean, ttftMs?: number): string {
	const speed = rate == null ? "-- tok/s" : `${exact ? "" : "~"}${Math.max(1, Math.round(rate))} tok/s`;
	const ttft = ttftMs === undefined ? "" : ` · ${(ttftMs / 1000).toFixed(1)}s TTFT`;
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

	let requestPromptRender: (() => void) | undefined;
	function startRequest(): void {
		tokenSpeed = new TokenSpeed();
		tokenSpeed.submittedAt = performance.now();
		requestPromptRender?.();
	}

	pi.on("turn_start", startRequest);
	pi.on("before_provider_request", startRequest);
	pi.on("message_start", ({ message }) => {
		if (message.role === "assistant" && tokenSpeed.submittedAt === undefined) startRequest();
	});
	pi.on("message_update", ({ message, assistantMessageEvent: update }) => {
		if (message.role !== "assistant" || !update) return;
		if (update.type === "thinking_start" || update.type === "thinking_delta") {
			tokenSpeed.thinkingAt ??= performance.now();
		} else if (update.type === "thinking_end") {
			tokenSpeed.resume(performance.now());
		} else if ((update.type === "text_delta" || update.type === "toolcall_delta") && update.delta) {
			tokenSpeed.output(update.delta.length);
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
		if (message.role !== "assistant") return;
		if (tokenSpeed.ttftMs === undefined && message.content?.some((block) =>
			(block.type === "text" && block.text) || (block.type === "toolCall" && Object.keys(block.arguments).length)
		)) {
			tokenSpeed.output(0);
			requestPromptRender?.();
		}
		tokenSpeed.submittedAt = undefined;
	});

	pi.on("session_start", (_event, ctx) => {
		tokenSpeed = new TokenSpeed();

		ctx.ui.setEditorComponent((tui, _theme, keybindings) => {
			const ed = new RoundedEditor(tui, _theme, keybindings, { embedWorkingStatus: true });
			ed.setPaddingX(1);
			return ed;
		});

		ctx.ui.setFooter((_tui, theme, footerData) => {
			requestPromptRender = () => _tui.requestRender();
			const unsub = footerData.onBranchChange(() => _tui.requestRender());
			const unsubFastMode = onFastModeChange(() => requestPromptRender?.());
			return {
				dispose: () => {
					unsub();
					unsubFastMode();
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
