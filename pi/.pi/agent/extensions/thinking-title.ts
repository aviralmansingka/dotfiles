import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const TITLE_MODEL = { provider: "fireworks", id: "deepseek-v4-flash-0731" };

const MAX_TITLE_WORDS = 15;
const SPINNER_FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"];
const SPINNER_LABEL = "thinking";
const SPINNER_FRAME_MS = 100;
const HIDDEN_ROW_LABEL = "";
const GENERIC_TITLE = "reasoning through the request";
const TITLE_TIMEOUT_MS = 8000;
const MAX_TITLE_INPUT_CHARS = 4000;
const REPAINT_COALESCE_MS = 50;
const MAX_CACHED_TITLES = 512;

const TITLE_PROMPT =
	"You write titles for AI reasoning traces. Reply with exactly one " +
	"plain-text title of 10 to 15 words. No quotes, no markdown, no list " +
	"markers, no trailing punctuation. The title states what the reasoning " +
	"is about, not what it concludes.";

export function wordCount(text: string): number {
	return text.trim().split(/\s+/).filter(Boolean).length;
}

export function collapseWhitespace(text: string): string {
	return text.trim().replace(/\s+/g, " ");
}

export function capWords(text: string, max: number): string {
	const collapsed = collapseWhitespace(text);
	const words = collapsed.split(" ");
	return words.length <= max ? collapsed : words.slice(0, max).join(" ");
}

export function firstSentence(text: string): string {
	const collapsed = collapseWhitespace(text);
	const match = collapsed.match(/[^.!?]*[.!?]/);
	const sentence = match ? match[0] : collapsed;
	return sentence.replace(/[.!?]+$/, "").trim();
}

export function heuristicTitle(text: string): string {
	const capped = capWords(firstSentence(text) || GENERIC_TITLE, MAX_TITLE_WORDS);
	return capped || GENERIC_TITLE;
}

export function cleanModelTitle(raw: string): string {
	let title = collapseWhitespace(raw ?? "");
	title = title.replace(/^["'\u201C\u201D\u2018\u2019]+|["'\u201C\u201D\u2018\u2019]+$/g, "");
	title = title.replace(/^[#\->*\s]+/, "");
	title = title.replace(/[.!?]+$/, "");
	return capWords(title, MAX_TITLE_WORDS);
}

export function escapeTitle(text: string): string {
	return text.replace(/([\\`*_\[\]~#])/g, "\\$1");
}

export function hashText(text: string): string {
	const collapsed = collapseWhitespace(text);
	let hash = 0x811c9dc5;
	for (let index = 0; index < collapsed.length; index++) {
		hash ^= collapsed.charCodeAt(index);
		hash = Math.imul(hash, 0x01000193) >>> 0;
	}
	return hash.toString(16) + ":" + collapsed.length;
}

function spinnerLine(): string {
	const frame = SPINNER_FRAMES[
		Math.floor(Date.now() / SPINNER_FRAME_MS) % SPINNER_FRAMES.length
	];
	return `${frame} ${SPINNER_LABEL}`;
}

export default function (pi: ExtensionAPI) {
	const hiddenLabel = HIDDEN_ROW_LABEL;
	const titles = new Map<string, string>();
	const inFlight = new Set<string>();
	let showFullThinking = false;
	let repaintTimer: ReturnType<typeof setTimeout> | undefined;

	const scheduleRepaint = (ctx: any) => {
		if (repaintTimer) return;
		repaintTimer = setTimeout(() => {
			repaintTimer = undefined;
			try {
				ctx.ui.setHiddenThinkingLabel(hiddenLabel);
			} catch {
			}
		}, REPAINT_COALESCE_MS);
		repaintTimer.unref?.();
	};

	const requestTitle = (text: string, ctx: any) => {
		const key = hashText(text);
		if (titles.has(key) || inFlight.has(key)) return;
		const registry = ctx?.modelRegistry;
		const model = registry?.find?.(TITLE_MODEL.provider, TITLE_MODEL.id);
		if (!model || typeof registry?.complete !== "function") return;
		inFlight.add(key);
		const timeout = new Promise<never>((_, reject) => {
			const timer = setTimeout(() => reject(new Error("title call timed out")), TITLE_TIMEOUT_MS);
			timer.unref?.();
		});
		Promise.race([
			registry.complete(model, {
				systemPrompt: TITLE_PROMPT,
				messages: [{ role: "user", content: text.slice(0, MAX_TITLE_INPUT_CHARS) }],
			}, { maxTokens: MAX_TITLE_WORDS * 8 }),
			timeout,
		])
			.then((message: any) => {
				const raw = (message?.content ?? [])
					.filter((block: any) => block?.type === "text")
					.map((block: any) => block.text ?? "")
					.join(" ");
				const title = cleanModelTitle(raw);
				if (!title) return;
				if (titles.size >= MAX_CACHED_TITLES) {
					titles.delete(titles.keys().next().value as string);
				}
				titles.set(key, title);
				scheduleRepaint(ctx);
			})
			.catch(() => {
			})
			.finally(() => {
				inFlight.delete(key);
			});
	};

	const processAssistantMessage = (message: any, allRunsClosed: boolean, ctx: any) => {
		if (!message || message.role !== "assistant" || !Array.isArray(message.content)) return;
		const content = message.content;
		for (let index = 0; index < content.length; index++) {
			if (content[index]?.type !== "thinking") continue;
			let end = index;
			while (end < content.length && content[end]?.type === "thinking") end++;
			const closed = allRunsClosed || end < content.length;
			if (closed) {
				const text = content
					.slice(index, end)
					.map((block: any) => block?.thinking ?? "")
					.join("\n\n")
					.trim();
				if (text && wordCount(text) > MAX_TITLE_WORDS) requestTitle(text, ctx);
			}
			index = end - 1;
		}
	};

	pi.on("session_start", (_event, ctx) => {
		ctx.ui.setHiddenThinkingLabel(hiddenLabel);
	});

	pi.on("message_update", (event, ctx) => {
		processAssistantMessage(event.message, false, ctx);
	});

	pi.on("message_end", (event, ctx) => {
		processAssistantMessage(event.message, true, ctx);
	});

	pi.registerMarkdownTransformer((markdown: string, context: any) => {
		if (context.messageType !== "assistant-thinking") return markdown;
		if (showFullThinking) return markdown;
		const text = markdown.trim();
		if (!text) return markdown;
		const cached = titles.get(hashText(text));
		if (cached) return escapeTitle(cached);
		if (context.isStreaming) return spinnerLine();
		if (wordCount(text) <= MAX_TITLE_WORDS) return escapeTitle(collapseWhitespace(text));
		return escapeTitle(heuristicTitle(text));
	});

	pi.registerCommand("titles", {
		description: "Toggle thinking rows between titles and full text",
		handler: async (_args, ctx) => {
			showFullThinking = !showFullThinking;
			ctx.ui.setHiddenThinkingLabel(hiddenLabel);
			ctx.ui.notify(
				showFullThinking ? "Showing full thinking text" : "Showing thinking titles",
				"info",
			);
		},
	});
}
