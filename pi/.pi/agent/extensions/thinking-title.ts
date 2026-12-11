import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const MAX_TITLE_WORDS = 15;
const SPINNER_FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"];
const SPINNER_LABEL = "thinking";
const SPINNER_FRAME_MS = 100;
const HIDDEN_ROW_LABEL = "";
const GENERIC_TITLE = "reasoning through the request";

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

export function escapeTitle(text: string): string {
	return text.replace(/([\\`*_\[\]~#])/g, "\\$1");
}

function spinnerLine(): string {
	const frame = SPINNER_FRAMES[
		Math.floor(Date.now() / SPINNER_FRAME_MS) % SPINNER_FRAMES.length
	];
	return `${frame} ${SPINNER_LABEL}`;
}

export default function (pi: ExtensionAPI) {
	const hiddenLabel = HIDDEN_ROW_LABEL;
	let showFullThinking = false;

	pi.on("session_start", (_event, ctx) => {
		ctx.ui.setHiddenThinkingLabel(hiddenLabel);
	});

	pi.registerMarkdownTransformer((markdown: string, context: any) => {
		if (context.messageType !== "assistant-thinking") return markdown;
		if (showFullThinking) return markdown;
		const text = markdown.trim();
		if (!text) return markdown;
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
