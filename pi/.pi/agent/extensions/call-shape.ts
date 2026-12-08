import { isAbsolute, relative } from "node:path";
import { type ExtensionAPI } from "@earendil-works/pi-coding-agent";

// ────────────────────────────────────────────────────────────────────────────
// call-shape — tool_call guards for the call conventions the renderer and
// stored transcripts rely on. Each guard blocks a call that breaks a
// mechanical rule and returns the fix as its reason, so the model re-issues
// the call; the rule lives here instead of in APPEND_SYSTEM.md prose.
//
// 1. Title comment: bash and python calls open with one `#` comment line,
//    mcpScript calls with one `//` line (before any `// @options:`
//    directive). tool-call-renderer-public.ts lifts it as the row title.
// 2. Relative edit paths: an edit `path` inside the session cwd is sent
//    relative, so stored calls carry the short, worktree-stable form.
// ────────────────────────────────────────────────────────────────────────────

const TITLED: Record<string, { field: string; marker: string }> = {
	bash: { field: "command", marker: "#" },
	python: { field: "code", marker: "#" },
	mcpScript: { field: "code", marker: "//" },
};

const MIN_TITLE_WORDS = 3;

/** Why a script source lacks a valid title line, or undefined when it has one. */
export function titleProblem(source: string, marker: string): string | undefined {
	const first = source.split("\n").find((line) => line.trim())?.trim() ?? "";
	if (!first.startsWith(marker) || (marker === "#" && first.startsWith("#!"))) {
		return `the first line is not a \`${marker}\` comment`;
	}
	const text = first.slice(marker.length).trim();
	if (marker === "//" && text.startsWith("@options")) {
		return "the `// @options:` directive comes before the title comment";
	}
	if (text.split(/\s+/).filter(Boolean).length < MIN_TITLE_WORDS) {
		return `the title comment has fewer than ${MIN_TITLE_WORDS} words`;
	}
	if (text.endsWith(".")) return "the title comment ends with a period";
	return undefined;
}

/** The cwd-relative form of an absolute path inside cwd, else undefined. */
export function relativeInside(path: string, cwd: string): string | undefined {
	if (!isAbsolute(path)) return undefined;
	const rel = relative(cwd, path);
	if (!rel || rel.startsWith("..") || isAbsolute(rel)) return undefined;
	return rel;
}

export default function callShape(pi: ExtensionAPI) {
	pi.on("tool_call", (event: any, ctx: any) => {
		const titled = TITLED[event.toolName];
		if (titled) {
			const source = event.input?.[titled.field];
			if (typeof source !== "string") return;
			const problem = titleProblem(source, titled.marker);
			if (!problem) return;
			return {
				block: true,
				reason:
					`Blocked: ${problem}. Re-send the same call with one \`${titled.marker} <intent>\` line first: ` +
					"start with a verb, 10 to 15 words, no closing period. The row header shows it as the call title.",
			};
		}
		if (event.toolName === "edit") {
			const path = event.input?.path;
			const rel = typeof path === "string" ? relativeInside(path, ctx?.cwd ?? process.cwd()) : undefined;
			if (!rel) return;
			return {
				block: true,
				reason: `Blocked: send the edit path relative to the session cwd. Re-send the same edit with path=${rel}.`,
			};
		}
	});
}
