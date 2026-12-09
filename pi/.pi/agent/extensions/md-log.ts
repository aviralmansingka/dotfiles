import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import {
	appendFileSync,
	existsSync,
	mkdirSync,
	readdirSync,
	readFileSync,
	statSync,
	writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, extname, join, resolve } from "node:path";

import { openEditor } from "./nvim-open";
import {
	ensureEditorReady,
	focusNodeBuffer,
	isEditorMissing,
	showNodeBuffer,
	showOverviewBuffer,
} from "./focus-buffer";

const JOURNAL_TOOLS = new Set(["quiz", "explain", "problem", "conclude"]);
const PRACTICE_TOOLS = new Set(["problem", "conclude"]);
const PROBE_STAGE = "probe";

export function journalPathFor(sessionFile: string): string {
	const ext = extname(sessionFile);
	const stem = sessionFile.slice(0, sessionFile.length - ext.length);
	return `${stem || sessionFile}.md`;
}

export function probesPathFor(journal: string): string {
	return /\.md$/.test(journal)
		? journal.replace(/\.md$/, "-probes.md")
		: `${journal}-probes.md`;
}

export function resolveJournalPath(ctx: any): string | undefined {
	const override = process.env.PI_LESSON_JOURNAL;
	if (override) return resolve(ctx?.cwd ?? process.cwd(), override);
	try {
		const file = ctx?.sessionManager?.getSessionFile?.();
		return typeof file === "string" && file.startsWith("/")
			? journalPathFor(resolve(file))
			: undefined;
	} catch {
		return undefined;
	}
}

function entryStamp(): string {
	const iso = new Date().toISOString();
	return `${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`;
}

function escapeLabel(label: string): string {
	return label.replace(/([*_`])/g, "\\$1");
}

function demoteHeadings(body: string): string {
	return body
		.split("\n")
		.map((line) => (line.match(/^#{1,5} /) ? `#${line}` : line))
		.join("\n");
}

export function formatLessonEntry(title: string, body: string): string {
	return [
		`## ${title.trim()}`,
		"",
		`_Lesson · ${entryStamp()}_`,
		"",
		demoteHeadings(body.trim()),
		"",
	].join("\n");
}

interface QuizDetails {
	status: string;
	title?: string;
	question: string;
	context?: string;
	mode?: string;
	answers?: Array<{ index: number; label: string }>;
	correctIndices?: number[];
	options?: Array<{ index: number; label: string }>;
	correct?: boolean;
	dontKnow?: boolean;
	thinking?: string;
	note?: string;
	explanation?: string;
	followUp?: string;
	message?: string;
}

function quizVerdict(details: QuizDetails): string {
	if (details.dontKnow) return "◐ Other — I don't know";
	if (details.status === "answered") return details.correct ? "✓ Correct" : "✗ Incorrect";
	return details.status;
}

export function formatQuizEntry(details: QuizDetails): string {
	const lines: string[] = [];
	const mode = details.mode === "multi-select" ? "multi-select" : "Quiz";
	lines.push(`## ${details.title?.trim() || mode}`);
	lines.push("");
	lines.push(`_${mode} · ${quizVerdict(details)} · ${entryStamp()}_`);
	lines.push("");
	lines.push(`**Question:** ${details.question.trim()}`);
	if (details.context?.trim()) {
		lines.push("");
		lines.push(`**Context:** ${details.context.trim()}`);
	}
	lines.push("");
	const displayed = details.options?.length
		? details.options
		: (details.answers ?? []);
	const selected = new Set((details.answers ?? []).map((a) => a.index));
	const correct = new Set(details.correctIndices ?? []);
	for (const opt of displayed) {
		const label = escapeLabel(opt.label);
		const num = `**${opt.index}.**`;
		if (correct.has(opt.index) && selected.has(opt.index)) {
			lines.push(`- ✓ ${num} ${label}`);
		} else if (correct.has(opt.index)) {
			lines.push(`- ✓ ${opt.index}. ${label}`);
		} else if (selected.has(opt.index)) {
			lines.push(`- ✗ ${num} ${label}`);
		} else {
			lines.push(`- ${opt.index}. ${label}`);
		}
	}
	if (details.thinking?.trim()) {
		lines.push("");
		lines.push("**Your thinking:**");
		lines.push("");
		lines.push(`> ${details.thinking.trim().replace(/\n/g, "\n> ")}`);
	}
	if (details.note?.trim()) {
		lines.push("");
		lines.push(`**Note:** ${details.note.trim()}`);
	}
	if (details.explanation) {
		lines.push("");
		lines.push(`**Why:** ${details.explanation.trim()}`);
	}
	if (details.followUp) {
		lines.push("");
		lines.push(`**Follow-up:** ${details.followUp.trim()}`);
	}
	lines.push("");
	return lines.join("\n");
}

interface ExplainDetails {
	status: string;
	title?: string;
	question: string;
	context?: string;
	answer?: string;
	grading?: {
		verdict: string;
		grade: string;
		summary: string;
		correctAnswer: string;
		refinements?: Array<{ quote: string; issue: string; correction: string }>;
	};
	message?: string;
}

function explainVerdict(details: ExplainDetails): string {
	const g = details.grading;
	if (!g) return details.status;
	const glyph =
		g.verdict === "correct" ? "✓" : g.verdict === "incorrect" ? "✗" : "◐";
	return `${glyph} ${g.verdict.replace(/_/g, " ")} — grade ${g.grade}`;
}

export function formatExplainEntry(details: ExplainDetails): string {
	const lines: string[] = [];
	lines.push(`## ${details.title?.trim() || "Explain"}`);
	lines.push("");
	lines.push(`_Explain · ${explainVerdict(details)} · ${entryStamp()}_`);
	lines.push("");
	lines.push(`**Question:** ${details.question.trim()}`);
	lines.push("");
	if (details.answer?.trim()) {
		lines.push("**Your answer:**");
		lines.push("");
		lines.push(`> ${details.answer.trim().replace(/\n/g, "\n> ")}`);
	} else if (details.status === "answered") {
		lines.push("**Your answer:** _(no answer — honest \"I don't know\")_");
	}
	const g = details.grading;
	if (g) {
		lines.push("");
		lines.push(`**Correct answer:** ${g.correctAnswer}`);
		if (g.summary) lines.push(`**Why:** ${g.summary}`);
		for (const r of g.refinements ?? []) {
			lines.push(`  - “${r.quote}” — ${r.issue} → ${r.correction}`);
		}
	}
	lines.push("");
	return lines.join("\n");
}

interface ProblemDetails {
	status: string;
	title?: string;
	statement?: string;
	mode?: string;
	targets?: string[];
	attempt?: number;
	work?: string;
}

export function formatProblemEntry(details: ProblemDetails): string {
	const lines: string[] = [];
	lines.push(`## ${details.title?.trim() || "Problem"}`);
	lines.push("");
	const meta = [
		"Problem",
		details.mode,
		details.attempt ? `attempt ${details.attempt}` : undefined,
		entryStamp(),
	].filter(Boolean);
	lines.push(`_${meta.join(" · ")}_`);
	lines.push("");
	lines.push("**Statement:**");
	lines.push("");
	lines.push((details.statement ?? "").trim());
	if (details.targets?.length) {
		lines.push("");
		lines.push(`**Targets:** ${details.targets.join(", ")}`);
	}
	lines.push("");
	lines.push("**Your working:**");
	lines.push("");
	if (details.work?.trim()) {
		lines.push(`> ${details.work.trim().replace(/\n/g, "\n> ")}`);
	} else {
		lines.push("> _(submitted empty)_");
	}
	lines.push("");
	return lines.join("\n");
}

interface ConcludeDetails {
	status: string;
	title?: string;
	outcome?: string;
	solution?: string;
	attempts?: number;
	targets?: string[];
	mode?: string;
	verdict?: string;
}

export function formatConcludeEntry(details: ConcludeDetails): string {
	const attempts = details.attempts ?? 0;
	const outcome = details.outcome || "concluded";
	const lines: string[] = [];
	lines.push(`## ${details.title?.trim() || "Problem"}`);
	lines.push("");
	lines.push(`_Problem concluded · ${outcome} · ${entryStamp()}_`);
	lines.push("");
	lines.push(`**Outcome:** ${outcome} · ${attempts} attempt${attempts === 1 ? "" : "s"}`);
	if (details.verdict?.trim()) {
		lines.push("");
		lines.push(`**Verdict:** ${details.verdict.trim()}`);
	}
	if (details.targets?.length) {
		lines.push("");
		lines.push(`**Targets:** ${details.targets.join(", ")}`);
	}
	lines.push("");
	lines.push("**Model solution (committed before posing):**");
	lines.push("");
	lines.push((details.solution ?? "").trim());
	lines.push("");
	return lines.join("\n");
}

function appendEntry(path: string | undefined, entry: string, header: string): void {
	if (!path) return;
	try {
		if (!existsSync(path)) {
			mkdirSync(dirname(path), { recursive: true });
			writeFileSync(path, `# ${header}\n\n_Created ${new Date().toISOString()}_\n\n`, "utf-8");
		}
		appendFileSync(path, `\n---\n\n${entry}`, "utf-8");
	} catch {
	}
}

const currentNode = new Map<string, string>();
const probeCalls = new Map<string, boolean>();

function focusKey(ctx: any): string {
	const journal = resolveJournalPath(ctx);
	if (!journal) return "session";
	const base = journal.split("/").pop() ?? "session";
	return base.replace(/\.md$/, "");
}

interface OverviewNode {
	title: string;
	verdicts: string[];
}

export function buildOverview(journal: string | undefined): string {
	journal = arcJournal(journal);
	const probesNote = journal
		? `Probes live in ${probesPathFor(journal).split("/").pop()}. `
		: "";
	if (!journal || !existsSync(journal)) {
		return [
			"No lesson history yet — the probe phase has not produced teaching nodes.",
			"",
			`${probesNote}The journal is created with the first lesson.`,
		].join("\n");
	}

	const ordered: OverviewNode[] = [];
	let lastHeading: string | undefined;
	let lastLessonNode: string | undefined;
	for (const line of readFileSync(journal, "utf-8").split("\n")) {
		const heading = line.match(/^## (.+)$/);
		if (heading) {
			lastHeading = heading[1].trim();
			continue;
		}
		if (/^_Lesson · /.test(line)) {
			if (!lastHeading) continue;
			lastLessonNode = lastHeading;
			ordered.push({ title: lastHeading, verdicts: [] });
			continue;
		}
		const m = line.match(/^_(?:Quiz|multi-select|Explain) · (✓|✗|◐)/);
		if (!m) continue;
		const owner = lastLessonNode
			? ordered.find((n) => n.title === lastLessonNode)
			: undefined;
		if (owner) owner.verdicts.push(m[1]);
	}

	if (ordered.length === 0) {
		return [
			"No lesson history yet — the probe phase has not produced teaching nodes.",
			"",
			`${probesNote}The journal is created with the first lesson.`,
		].join("\n");
	}

	const lines: string[] = [];
	lines.push(`Current position: ${ordered[ordered.length - 1].title}`);
	lines.push("");
	lines.push("Node progress:");
	for (const node of ordered) {
		const marks = node.verdicts.length > 0 ? node.verdicts.join("") : "—";
		lines.push(`- ${node.title} ${marks}`);
	}
	lines.push("");
	lines.push(
		`${probesNote}The full transcript stays in the journal; earlier node buffers remain open in nvim for cycling.`,
	);
	return lines.join("\n");
}

function lessonBodyFromJournal(journal: string | undefined, node: string): string | undefined {
	if (!journal || !existsSync(journal)) return undefined;
	const text = readFileSync(journal, "utf-8");
	const start = text.indexOf(`\n## ${node}\n`);
	if (start === -1) return undefined;
	const end = text.indexOf("\n---\n", start);
	return text.slice(start + 1, end === -1 ? undefined : end).trim();
}

function journalHasLessons(path: string): boolean {
	try {
		if (!existsSync(path)) return false;
		return /^_Lesson \u00b7 /m.test(readFileSync(path, "utf-8"));
	} catch {
		return false;
	}
}

function arcJournal(journal: string | undefined): string | undefined {
	if (!journal) return undefined;
	if (journalHasLessons(journal)) return journal;
	try {
		const dir = dirname(journal);
		const candidates = readdirSync(dir)
			.filter((f) => f.endsWith(".md") && !f.endsWith("-probes.md"))
			.map((f) => join(dir, f))
			.filter((f) => f !== journal && journalHasLessons(f));
		if (candidates.length === 0) return journal;
		candidates.sort(
			(a, b) =>
				statSync(b).mtimeMs - statSync(a).mtimeMs ||
				(a < b ? 1 : a > b ? -1 : 0),
		);
		return candidates[0];
	} catch {
		return journal;
	}
}

export function lastLessonFromJournal(journal: string | undefined): string | undefined {
	if (!journal || !existsSync(journal)) return undefined;
	let lastHeading: string | undefined;
	let lastLesson: string | undefined;
	for (const line of readFileSync(journal, "utf-8").split("\n")) {
		const heading = line.match(/^## (.+)$/);
		if (heading) {
			lastHeading = heading[1].trim();
			continue;
		}
		if (/^_Lesson \u00b7 /.test(line) && lastHeading) lastLesson = lastHeading;
	}
	return lastLesson;
}

export async function presentLesson(
	ctx: any,
	title: string,
	body: string,
): Promise<{ mode: "buffer" | "journal" | "none"; message: string }> {
	const key = focusKey(ctx);
	let buffer = showNodeBuffer(key, title, title, body);
	if (!buffer.ok && isEditorMissing(buffer.message)) {
		const launched = await openEditor(ctx?.cwd ?? process.cwd(), [], "library:md-log");
		if (launched.ok && (await ensureEditorReady())) {
			buffer = showNodeBuffer(key, title, title, body);
		}
	}
	if (buffer.ok) {
		return {
			mode: "buffer",
			message: `${buffer.message} — the learner's side buffer holds only this node`,
		};
	}
	const journal = await openJournalInEditor(ctx);
	if (!journal.ok) return { mode: "none", message: `${buffer.message}; ${journal.message}` };
	return {
		mode: "journal",
		message: `${buffer.message}; opened the journal instead — ${journal.message}`,
	};
}

export async function openNodeView(
	ctx: any,
): Promise<{ mode: "node" | "overview" | "journal" | "none"; message: string }> {
	const journal = resolveJournalPath(ctx);
	const key = focusKey(ctx);
	const arc = arcJournal(journal);
	const node =
		(journal ? currentNode.get(journal) : undefined) ?? lastLessonFromJournal(arc);

	const attempt = (): { mode: "node" | "overview" | "none"; message: string } => {
		if (node) {
			const buffer = focusNodeBuffer(key, node);
			if (buffer.ok) return { mode: "node", message: buffer.message };
			const body = lessonBodyFromJournal(arc, node);
			if (body) {
				const rebuilt = showNodeBuffer(key, node, node, body);
				if (rebuilt.ok) {
					return { mode: "node", message: `${rebuilt.message} (rebuilt from the journal)` };
				}
			}
		}
		const title = `${key} — lesson arc overview`;
		const overview = showOverviewBuffer(key, title, buildOverview(arc));
		if (overview.ok) {
			return { mode: "overview", message: `${overview.message} — nodes, verdicts, current position` };
		}
		return { mode: "none", message: overview.message };
	};

	let view = attempt();
	if (view.mode === "none" && isEditorMissing(view.message)) {
		const launched = await openEditor(ctx?.cwd ?? process.cwd(), [], "library:md-log");
		if (launched.ok && (await ensureEditorReady())) view = attempt();
	}
	if (view.mode !== "none") return view;

	const file = await openJournalInEditor(ctx);
	if (!file.ok) return { mode: "none", message: `${view.message}; ${file.message}` };
	return { mode: "journal", message: `${view.message}; opened the journal — ${file.message}` };
}

export async function openJournalInEditor(
	ctx: any,
): Promise<{ message: string; ok: boolean; launched: boolean }> {
	const journalPath = resolveJournalPath(ctx);
	if (!journalPath) {
		return { message: "No lesson journal for this session", ok: false, launched: false };
	}
	if (!existsSync(journalPath)) {
		return {
			message: `Lesson journal not written yet (${journalPath})`,
			ok: false,
			launched: false,
		};
	}
	const result = await openEditor(ctx?.cwd ?? process.cwd(), [journalPath], "library:md-log");
	return {
		message: `${result.message} — lesson journal ${journalPath}`,
		ok: result.ok,
		launched: result.launched,
	};
}

export function resolveVaultDir(): string {
	return process.env.PI_VAULT_DIR ?? join(homedir(), "vault");
}

export function buildExtractionPrompt(journalPath: string, vaultDir: string): string {
	const propositions = join(vaultDir, "2_knowledge", "propositions");
	const skill = join(homedir(), ".agents", "skills", "professor", "artifacts.md");
	return [
		"Turn this session's teaching journal into proposition notes in the vault.",
		"",
		`Journal: ${journalPath}`,
		`Propositions directory: ${propositions}`,
		`Contract: the "Knowledge extraction" section of ${skill}`,
		"",
		"Read the journal fully before you write anything. The source is the session journal only",
		"(the lessons plus the teaching quiz/explain verdicts) — never the probe log, never the session transcript.",
		"",
		"Extract every proposition the teaching established: one claim each, minimal and precise.",
		"Extract every chain: the premises used together, and what they imply.",
		"",
		`Link or create: for each proposition, grep ${propositions} for its statement and its aliases`,
		"before you create anything. On a match, append the new verbatim alias and the new source to that note.",
		"Never touch the review fields of an existing note, and never change its statement, its name, or its id.",
		"On no match, create the missing note — and create premise notes too when a chain names one that does not exist.",
		"Conservative rule: duplicates are acceptable, wrong merges are not.",
		"",
		"Follow the contract for the frontmatter, the body, and the Chains section.",
		"Report one line: created N notes, updated M.",
	].join("\n");
}

export async function openProbesInEditor(
	ctx: any,
): Promise<{ message: string; ok: boolean; launched: boolean }> {
	const journalPath = resolveJournalPath(ctx);
	if (!journalPath) {
		return { message: "No probe log for this session", ok: false, launched: false };
	}
	const probesPath = probesPathFor(journalPath);
	if (!existsSync(probesPath)) {
		return {
			message: `Probe log not written yet (${probesPath})`,
			ok: false,
			launched: false,
		};
	}
	const result = await openEditor(ctx?.cwd ?? process.cwd(), [probesPath], "library:md-log");
	return {
		message: `${result.message} — probe log ${probesPath}`,
		ok: result.ok,
		launched: result.launched,
	};
}

export default function mdLog(pi: ExtensionAPI) {
	pi.registerCommand("lessons", {
		description: "Open this session's lesson journal in the editor pane",
		handler: async (_args: string, ctx: any) => {
			const result = await openJournalInEditor(ctx);
			ctx?.ui?.notify?.(result.message, result.ok ? "info" : "warning");
		},
	});
	pi.registerCommand("probes", {
		description: "Open this session's probe log in the editor pane",
		handler: async (_args: string, ctx: any) => {
			const result = await openProbesInEditor(ctx);
			ctx?.ui?.notify?.(result.message, result.ok ? "info" : "warning");
		},
	});
	pi.registerCommand("extract", {
		description: "Turn this session's journal into proposition notes in the vault",
		handler: async (_args: string, ctx: any) => {
			const journal = resolveJournalPath(ctx);
			if (!journal) {
				ctx.ui.notify("No session journal yet.", "warning");
				return;
			}
			pi.sendUserMessage(buildExtractionPrompt(journal, resolveVaultDir()));
		},
	});

	pi.registerShortcut("ctrl+h", {
		description: "Open the current node buffer (overview before the first lesson)",
		handler: async (ctx: any) => {
			const result = await openNodeView(ctx);
			ctx?.ui?.notify?.(result.message, result.mode === "none" ? "warning" : "info");
		},
	});

	pi.on("tool_execution_start", (event, ctx) => {
		if (event.toolName === "lesson") {
			const args = event.args as { title?: string; body?: string } | undefined;
			if (!args?.title || !args.body) return;
			const journal = resolveJournalPath(ctx);
			appendEntry(journal, formatLessonEntry(args.title, args.body), "Lesson journal");
			if (journal) currentNode.set(journal, args.title);
			return;
		}
		if (PRACTICE_TOOLS.has(event.toolName)) return;
		if (JOURNAL_TOOLS.has(event.toolName)) {
			const args = event.args as { stage?: string } | undefined;
			probeCalls.set(event.toolCallId, args?.stage === PROBE_STAGE);
		}
	});

	pi.on("tool_execution_end", (event, ctx) => {
		if (!JOURNAL_TOOLS.has(event.toolName)) return;
		const details = event.result?.details;
		if (PRACTICE_TOOLS.has(event.toolName)) {
			if (event.toolName === "problem" && details?.status === "submitted") {
				appendEntry(resolveJournalPath(ctx), formatProblemEntry(details as ProblemDetails), "Lesson journal");
			} else if (event.toolName === "conclude" && details?.status === "concluded") {
				appendEntry(resolveJournalPath(ctx), formatConcludeEntry(details as ConcludeDetails), "Lesson journal");
			}
			return;
		}
		if (!details?.question) return;
		const entry =
			event.toolName === "quiz"
				? formatQuizEntry(details as QuizDetails)
				: formatExplainEntry(details as ExplainDetails);
		const journal = resolveJournalPath(ctx);
		const isProbe = probeCalls.get(event.toolCallId) ?? false;
		probeCalls.delete(event.toolCallId);
		appendEntry(
			isProbe ? (journal ? probesPathFor(journal) : undefined) : journal,
			entry,
			isProbe ? "Probe log" : "Lesson journal",
		);
	});
}
