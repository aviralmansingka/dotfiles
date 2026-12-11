import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import {
	Editor,
	type EditorTheme,
	Key,
	Loader,
	Text,
	matchesKey,
	truncateToWidth,
	visibleWidth,
	wrapTextWithAnsi,
} from "@earendil-works/pi-tui";
import { Type } from "typebox";
import { openJournalInEditor, openNodeView } from "./md-log";

function openNodeViewShortcut(ctx: any): void {
	ctx?.ui?.notify?.("Opening current node…", "info");
	void openNodeView(ctx)
		.then((res) => ctx?.ui?.notify?.(res.message, res.mode === "none" ? "warning" : "info"))
		.catch((err) => ctx?.ui?.notify?.(`node view open failed: ${err?.message ?? String(err)}`, "warning"));
}

function openJournalShortcut(ctx: any): void {
	ctx?.ui?.notify?.("Opening lesson journal…", "info");
	void openJournalInEditor(ctx)
		.then((res) => ctx?.ui?.notify?.(res.message, "info"))
		.catch((err) => ctx?.ui?.notify?.(`lesson journal open failed: ${err?.message ?? String(err)}`, "warning"));
}


type ExplainStatus = "answered" | "cancelled" | "unavailable";
type Verdict = "correct" | "partially_correct" | "incorrect";
type LetterGrade = "A" | "B" | "C" | "D" | "F";

interface Refinement {
	quote: string;
	issue: string;
	correction: string;
}

interface Grading {
	verdict: Verdict;
	grade: LetterGrade;
	summary: string;
	correctAnswer: string;
	refinements: Refinement[];
}

interface ExplainDetails {
	status: ExplainStatus;
	title?: string;
	question: string;
	context?: string;
	answer?: string;
	grading?: Grading;
	message?: string;
}

const ExplainParams = Type.Object({
	title: Type.String({
		description:
			"REQUIRED. Short title for this question. Keep it under 40 characters. Name the node under test and the teaching goal. Example: 'Node E — ROV drop scope'. The panel shows it as the heading. The journal records it as the entry heading. Headings carry no timestamp.",
	}),
	question: Type.String({
		description:
			"The single question. The user must answer it in their own words. Ask exactly one question per tool call. Force precise terminology. Ask 'name the kernel construct and explain why'. Do not ask 'what do you think about X'.",
	}),
	expected: Type.String({
		description:
			"The claims a correct answer must contain. Write them in your own words. The grader fork grades the user's prose against this list. Include the exact terminology you expect and the misconceptions to watch for. The panel does not show it.",
	}),
	details: Type.Optional(
		Type.String({ description: "Optional extra context or instructions. The panel shows it under the question." }),
	),
	stage: Type.Optional(
		Type.Union([Type.Literal("probe"), Type.Literal("teach")], {
			description:
				"Set to 'probe' for a cold Phase-1 probe. Probe entries land in the separate probe log (<session>-probes.md), never in the teaching journal. Omit or use 'teach' for a teaching check. The default is 'teach'.",
		}),
	),
});

const GRADER_SYSTEM_PROMPT = `You are grading a learner's free-text answer to a technical question. The teacher supplies the claims a correct answer must contain ("expected"). Grade the learner's answer against those claims, not against your own general knowledge.

Output ONLY a JSON object — no markdown fences, no prose before or after — with exactly these keys:

{
  "verdict": "correct" | "partially_correct" | "incorrect",
  "grade": "A" | "B" | "C" | "D" | "F",
  "summary": "one terse sentence, <=15 words: why this verdict",
  "correctAnswer": "the correct answer, <=40 words, precise terminology — composed from the expected claims, not your outside knowledge",
  "refinements": [
    {
      "quote": "an exact substring copied from the learner's answer",
      "issue": "what is wrong or loose, <=10 words, no preamble",
      "correction": "the precise term or claim only — no explanation, no sentence"
    }
  ]
}

Grading rules:
- "correct" means every required claim is present and accurately stated, with acceptable terminology. Minor phrasing differences are fine.
- "partially_correct" means the core idea is right but a required claim is missing, or terminology is loose enough to matter.
- "incorrect" means a required claim is wrong or the core mechanism is misunderstood.

Letter grade rubric:
- A: every required claim present, accurate, and stated with precise terminology.
- B: all required claims present and right, but terminology is loose in places.
- C: the core idea is right, but a required claim is missing or one claim is off.
- D: mostly wrong, but shows a fragment of real understanding worth building on.
- F: fundamentally wrong, a systematic misconception, or no engagement with the question.
The verdict and grade must agree: correct = A or B; partially_correct = C; incorrect = D or F.
- refinements must quote the learner's own words verbatim — never invent quotes. Include every spot where terminology is wrong, loose, or a claim is factually off. Keep issue and correction terse — labels, not prose. An empty array means nothing needs refinement.
- Do not penalize the learner for omitting things the expected claims do not require.`;

function createEditorTheme(theme: any): EditorTheme {
	return {
		borderColor: (s) => theme.fg("accent", s),
		selectList: {
			selectedPrefix: (t) => theme.fg("accent", t),
			selectedText: (t) => theme.fg("accent", t),
			description: (t) => theme.fg("muted", t),
			scrollInfo: (t) => theme.fg("dim", t),
			noMatch: (t) => theme.fg("warning", t),
		},
	};
}

function addWrapped(lines: string[], text: string, width: number, indent = ""): void {
	const contentWidth = Math.max(1, width - indent.length);
	for (const line of wrapTextWithAnsi(text, contentWidth)) {
		lines.push(truncateToWidth(`${indent}${line}`, width));
	}
}

function frameMerged(top: string[], bottom: string[], width: number, theme: any): string[] {
	const promptLines = bottom.length > 0 ? bottom : [""];
	if (width < 24) return [...top, ...promptLines.map((line) => truncateToWidth(` ${line}`, width))];
	const tw = width - 8;
	const bw = width - 4;
	const accent = (s: string) => theme.fg("accent", s);
	const out: string[] = [];
	out.push(`  ${accent("╭")}${accent("─".repeat(tw + 2))}${accent("╮")}`);
	for (const line of top) {
		const pad = Math.max(0, tw - visibleWidth(line));
		out.push(`  ${accent("│")} ${line}${" ".repeat(pad)} ${accent("│")}`);
	}
	const rightTee = width - 3;
	out.push(
		accent("╭") +
			accent("─") +
			accent("┴") +
			accent("─".repeat(rightTee - 3)) +
			accent("┴") +
			accent("─") +
			accent("╮"),
	);
	for (const line of promptLines) {
		const pad = Math.max(0, bw - visibleWidth(line));
		out.push(`${accent("│")} ${line}${" ".repeat(pad)} ${accent("│")}`);
	}
	out.push(accent("╰") + accent("─".repeat(width - 2)) + accent("╯"));
	return out;
}

function editorInnerLines(editor: Editor, width: number): string[] {
	const stripAnsi = (s: string) => s.replace(/\x1b\[[0-9;]*m/g, "");
	return editor
		.render(width)
		.filter((l) => !/^─+$/.test(stripAnsi(l)) && !/^─── [↑↓] \d+ more /.test(stripAnsi(l)));
}

const SHARED_UI_LOCK_KEY = "__piSharedUiLock";
function getSharedUiLock() {
	const g = globalThis as any;
	if (!g[SHARED_UI_LOCK_KEY]) {
		let chain: Promise<void> = Promise.resolve();
		g[SHARED_UI_LOCK_KEY] = {
			withLock<T>(fn: () => T | Promise<T>): Promise<T> {
				const prev = chain;
				let release: () => void;
				chain = new Promise<void>((r) => {
					release = r;
				});
				return prev.then(fn).finally(() => release!());
			},
		};
	}
	return g[SHARED_UI_LOCK_KEY] as { withLock<T>(fn: () => T | Promise<T>): Promise<T> };
}
const sharedUiLock = getSharedUiLock();

function withUILock<T>(fn: () => Promise<T>): Promise<T> {
	return sharedUiLock.withLock(fn);
}

function buildDetails(
	status: ExplainStatus,
	question: string,
	context: string | undefined,
	answer?: string,
	grading?: Grading,
	message?: string,
	title?: string,
): ExplainDetails {
	return { status, title, question, context, answer, grading, message };
}

function cancelledResult(question: string, context?: string, title?: string) {
	const message = "User cancelled explain";
	return {
		content: [{ type: "text" as const, text: message }],
		details: buildDetails("cancelled", question, context, undefined, undefined, message, title),
	};
}

function unavailableResult(question: string, message: string, context?: string, title?: string) {
	return {
		content: [{ type: "text" as const, text: message }],
		details: buildDetails("unavailable", question, context, undefined, undefined, message, title),
	};
}

function pickGraderModel(ctx: any): any {
	const override = process.env.PI_EXPLAIN_GRADER_MODEL;
	if (override !== undefined) {
		const model = ctx.modelRegistry.getAvailable().find((model: any) =>
			`${model.provider}/${model.id}` === override.trim());
		if (!model || !["claude-code", "openai", "opengateway"].includes(model.provider)) return undefined;
		return model.provider === "opengateway" || ctx.modelRegistry.isUsingOAuth(model) === true ? model : undefined;
	}
	const model = ctx.model;
	return model && ["claude-code", "openai"].includes(model.provider) && ctx.modelRegistry.isUsingOAuth(model) === true
		? model : undefined;
}

function extractGrading(raw: string): Grading | undefined {
	const start = raw.indexOf("{");
	const end = raw.lastIndexOf("}");
	if (start === -1 || end <= start) return undefined;
	try {
		const parsed = JSON.parse(raw.slice(start, end + 1));
		const verdict: Verdict =
			parsed.verdict === "correct" || parsed.verdict === "incorrect" ? parsed.verdict : "partially_correct";
		const grade: LetterGrade = ["A", "B", "C", "D", "F"].includes(parsed.grade)
			? parsed.grade
			: verdict === "correct"
				? "B"
				: verdict === "partially_correct"
					? "C"
					: "F";
		const refinements: Refinement[] = Array.isArray(parsed.refinements)
			? parsed.refinements
					.filter((r: any) => r && typeof r.quote === "string" && r.quote.length > 0)
					.map((r: any) => ({
						quote: String(r.quote),
						issue: String(r.issue ?? ""),
						correction: String(r.correction ?? ""),
					}))
			: [];
		return { verdict, grade, summary: String(parsed.summary ?? ""), correctAnswer: String(parsed.correctAnswer ?? ""), refinements };
	} catch {
		return undefined;
	}
}

interface PanelResult {
	answer: string;
	grading?: Grading;
	gradeError?: string;
}

export default function explain(pi: ExtensionAPI) {
	pi.registerTool({
		name: "explain",
		label: "explain",
		exposure: "deferred",
		description:
			"Ask the user to answer one question in their own words. This is a prose check. It is harder than quiz because there are no options to recognize. Use it to test terminology, for example 'name the kernel construct this touches and why'. Use it also to find misconceptions that multiple choice cannot reach. You MUST supply `expected`: the claims a correct answer must contain. On submit, a grader model call grades the answer against those claims. It returns a verdict (correct, partially_correct, or incorrect) and per-quote terminology refinements. You keep control of the teaching that follows. For a question with a known set of correct options, use quiz. For a question with no right answer, use ask_user_question.",
		promptSnippet:
			"Use explain to make the user answer one question in their own words. A grader fork scores the answer against your `expected` claims. It returns a verdict and terminology refinements.",
		promptGuidelines: [
			"Ask one question per call. Force precise terminology and mechanism. Ask 'why does X need Y' or 'name the construct and what it does'. Do not ask 'what do you think about X'.",
			"Always pass `title`. Keep it under 40 characters. Name the node under test and the teaching goal. Example: 'Node E — ROV drop scope'. Never use 'Question 3'. The panel and the journal entry carry this title.",
			"Write the question and the `expected` claims in Simplified Technical English at full compliance. Use short sentences, the active voice, approved verbs, and one term per concept. The general 80% relaxation does not apply to teaching prose.",
			"Always supply `expected`. List the claims a correct answer must contain. Include the exact terms you want and the misconceptions to watch for. The grader grades against this list, not against general knowledge.",
			"Prefer explain when you know roughly where the user stands and want to test the precision of their language. Prefer quiz when you are still finding the edge.",
			"Act on the verdict. When the answer is correct but loose, name the loose terms and sharpen them. When it is partially correct or incorrect, stop. Diagnose the gap, then re-ask in a different form.",
			"An empty or near-empty answer is an honest 'I don't know'. Treat it as a real gap to teach into, not a failure. Empty answers skip grading.",
			"The user can press `h` while the answer field is empty or in the verdict phase. It focuses the current lesson node in the editor pane: an in-memory buffer holding only the node the last lesson call showed. Before the first lesson, it shows the overview buffer instead — nodes, verdicts, current position. `H` (Shift+H) opens the full journal (<session>.md) at any time. The panel stays active.",
		],
		parameters: ExplainParams,

		async execute(_toolCallId, params, signal, _onUpdate, ctx) {
			const question = params.question.trim();
			const expected = params.expected.trim();
			const context = params.details?.trim() || undefined;
			const title = (params as any).title?.trim() || undefined;

			if (signal?.aborted) {
				return cancelledResult(question, context, title);
			}
			if (!question) {
				return unavailableResult(question, "explain requires a non-empty question", context, title);
			}
			if (!expected) {
				return unavailableResult(question, "explain requires `expected` (the claims a correct answer must contain)", context, title);
			}
			if (!ctx.hasUI) {
				return unavailableResult(question, "explain requires interactive mode UI", context, title);
			}
			const grade = async (answer: string): Promise<{ grading?: Grading; gradeError?: string }> => {
				const model = pickGraderModel(ctx);
				if (!model) return {
					gradeError: "no eligible grader; use an active claude-code/openai OAuth model or set PI_EXPLAIN_GRADER_MODEL to an available claude-code/openai model with OAuth or an opengateway model",
				};
				const graderPrompt =
					`Question asked of the learner:\n${question}\n\n` +
					`Expected — the claims a correct answer must contain:\n${expected}\n\n` +
					`Learner's answer (their own words):\n${answer}`;
				try {
					const response = await ctx.modelRegistry.streamSimple(
						model,
						{
							systemPrompt: GRADER_SYSTEM_PROMPT,
							messages: [{ role: "user", content: graderPrompt, timestamp: Date.now() } as any],
						},
						{ signal, maxTokens: 800, temperature: 0, reasoning: "low" },
					).result();
					const raw = response.content
						.filter((c: any) => c.type === "text")
						.map((c: any) => c.text)
						.join("\n");
					const grading = extractGrading(raw);
					if (!grading) return { gradeError: `grader returned unparseable output: ${raw.slice(0, 200)}` };
					return { grading };
				} catch (err: any) {
					if (signal?.aborted) return { gradeError: "aborted" };
					return { gradeError: `grader call failed: ${err?.message ?? String(err)}` };
				}
			};

			const graderModelId = pickGraderModel(ctx)?.id ?? "unavailable";

			return withUILock(async () => {
				const result = await ctx.ui.custom<PanelResult | null>(
					(tui: any, theme: any, _kb: any, done: (result: PanelResult | null) => void) => {
						const editor = new Editor(tui, createEditorTheme(theme));
						editor.focused = true;
						editor.disableSubmit = true;

						const loader = new Loader(
							tui,
							(s: string) => theme.fg("accent", s),
							(s: string) => theme.fg("muted", s),
							 ` grading… (${graderModelId})`,
						);

						let phase: "answering" | "grading" | "verdict" = "answering";
						let hasComposed = false;
						let grading: Grading | undefined;
						let gradeError: string | undefined;

						const verdictIcon = (g: Grading): string => {
							if (g.verdict === "correct") return theme.fg("success", `✓ correct — grade ${g.grade}`);
							if (g.verdict === "incorrect") return theme.fg("error", `✗ incorrect — grade ${g.grade}`);
							return theme.fg("warning", `◐ partially correct — grade ${g.grade}`);
						};

						const startGrading = (answer: string) => {
							phase = "grading";
							loader.start();
							tui.requestRender();
							void grade(answer).then((res) => {
								loader.stop();
								if (res.gradeError === "aborted") {
									done(null);
									return;
								}
								grading = res.grading;
								gradeError = res.gradeError;
								phase = "verdict";
								tui.requestRender();
							});
						};

						return {
							render(width: number): string[] {
								const tw = Math.max(8, width - 8);
								const bw = Math.max(8, width - 4);
								const top: string[] = [];
								const bottom: string[] = [];
								const addT = (s: string) => top.push(truncateToWidth(s, tw));
								const addB = (s: string) => bottom.push(truncateToWidth(s, bw));

								addT(theme.fg("toolTitle", theme.bold(title || " explain in your own words")));
								top.push("");
								if (title) {
									addT(theme.fg("dim", " explain in your own words"));
									top.push("");
								}
								addWrapped(top, theme.fg("text", question), tw, " ");
								if (context) {
									top.push("");
									addWrapped(top, theme.fg("muted", context), tw, " ");
								}

								if (phase === "answering") {
									top.push("");
									addT(theme.fg("dim", " Enter — submit · Ctrl+J — new line · h (empty) — node · H — journal · Esc — cancel"));
									for (const line of editorInnerLines(editor, bw)) bottom.push(line);
								} else if (phase === "grading") {
									top.push("");
									addWrapped(top, theme.fg("dim", editor.getText().trim()), tw, " ");
									top.push("");
									for (const line of loader.render(tw)) top.push(line);
									top.push("");
									addT(theme.fg("dim", " H — journal · Esc — abort grading"));
								} else {
									top.push("");
									addWrapped(top, theme.fg("dim", editor.getText().trim()), tw, " ");
									top.push("");
									if (grading) {
										addT(` ${verdictIcon(grading)}`);
										if (grading.summary) {
											top.push("");
											addWrapped(top, theme.fg("text", grading.summary), tw, " ");
										}
										if (grading.verdict !== "correct" && grading.correctAnswer) {
											top.push("");
											addT(theme.fg("muted", " correct answer:"));
											addWrapped(top, theme.fg("success", grading.correctAnswer), tw, "  ");
										}
										if (grading.refinements.length > 0) {
											top.push("");
											addT(theme.fg("muted", " terminology:"));
											for (const r of grading.refinements) {
												addWrapped(top, theme.fg("warning", `“${r.quote}”`), tw, "  ");
												const note = [r.issue, r.correction && `→ ${r.correction}`]
													.filter(Boolean)
													.join(" — ");
												if (note) addWrapped(top, theme.fg("dim", note), tw, "    ");
											}
										}
									} else {
										addT(theme.fg("warning", ` grading unavailable — ${gradeError ?? "unknown error"}`));
										addT(theme.fg("dim", " (returned ungraded; the agent will evaluate your answer itself)"));
									}
									top.push("");
									addT(theme.fg("dim", " Enter — continue · h — node · H — journal"));
								}
								return frameMerged(top, bottom, width, theme);
							},

							invalidate: () => {
								editor.invalidate();
							},

							handleInput(data: string) {
								if (matchesKey(data, "shift+h")) {
									openJournalShortcut(ctx);
									return;
								}
								if (phase === "answering") {
									if (matchesKey(data, "h") && !hasComposed) {
										openNodeViewShortcut(ctx);
										return;
									}
									if (matchesKey(data, Key.enter)) {
										const answer = editor.getText().trim();
										if (!answer) {
											done({ answer: "" });
											return;
										}
										startGrading(answer);
										return;
									}
									if (matchesKey(data, Key.escape)) {
										done(null);
										return;
									}
									editor.handleInput(data);
									hasComposed ||= editor.getText() !== "";
									return;
								}
								if (phase === "grading") {
									if (matchesKey(data, Key.escape)) {
										loader.stop();
										done(null);
									}
									return;
								}
								if (matchesKey(data, "h")) {
									openNodeViewShortcut(ctx);
									return;
								}
								if (matchesKey(data, Key.enter) || matchesKey(data, Key.escape)) {
									done({ answer: editor.getText().trim(), grading, gradeError });
								}
							},
						};
					}
				);

				if (result === null) {
					return cancelledResult(question, context, title);
				}
				let text: string;
				if (result.answer) {
					text = `Question: ${question}\nUser's answer (their own words):\n${result.answer}`;
					if (result.grading) {
						const g = result.grading;
						text += `\n\nGrader verdict: ${g.verdict.toUpperCase()} (grade: ${g.grade})\n${g.summary}`;
						if (g.correctAnswer) text += `\nCorrect answer: ${g.correctAnswer}`;
						if (g.refinements.length > 0) {
							text += `\nTerminology refinements:`;
							for (const r of g.refinements) {
								text += `\n- "${r.quote}" — ${r.issue}${r.correction ? ` → ${r.correction}` : ""}`;
							}
						}
						text += `\n\nVerdict is advisory — you own the final call and the follow-up.`;
					} else {
						text +=
							`\n\n(Grader fork unavailable: ${result.gradeError ?? "unknown error"}. Evaluate the prose ` +
							`yourself against your expected claims.)`;
					}
				} else {
					text = `Question: ${question}\nUser submitted an EMPTY answer — treat this as an honest "I don't know": a genuine gap to teach into, not a failure.`;
				}
				return {
					content: [{ type: "text" as const, text }],
					details: buildDetails("answered", question, context, result.answer || undefined, result.grading, undefined, title),
				};
			});
		},

		renderCall(args, theme) {
			let text = theme.fg("toolTitle", theme.bold("explain "));
			if (args.title) text += theme.fg("accent", String(args.title)) + " ";
			text += theme.fg("muted", String(args.question ?? ""));
			return new Text(text, 0, 0);
		},

		renderResult(result, _options, theme) {
			const details = result.details as ExplainDetails | undefined;
			if (!details) {
				const first = result.content[0];
				return new Text(first?.type === "text" ? first.text : "", 0, 0);
			}
			if (details.status === "cancelled") {
				return new Text(theme.fg("warning", details.message || "Cancelled"), 0, 0);
			}
			if (details.status === "unavailable") {
				return new Text(theme.fg("warning", details.message || "Unavailable"), 0, 0);
			}
			const lines: string[] = [];
			let heading = theme.fg("toolTitle", theme.bold("explain "));
			if (details.title) heading += theme.fg("accent", details.title) + " ";
			lines.push(heading + theme.fg("text", details.question));
			if (details.answer) {
				lines.push(theme.fg("muted", "─ answer ─"));
				for (const line of details.answer.split("\n")) {
					lines.push(theme.fg("dim", ` ${line}`));
				}
			} else {
				lines.push(theme.fg("warning", " (empty answer — treated as “I don't know”)"));
			}
			if (details.grading) {
				const g = details.grading;
				const icon =
					g.verdict === "correct"
						? theme.fg("success", `✓ correct — grade ${g.grade}`)
						: g.verdict === "incorrect"
							? theme.fg("error", `✗ incorrect — grade ${g.grade}`)
							: theme.fg("warning", `◐ partially correct — grade ${g.grade}`);
				lines.push(theme.fg("muted", "─ grader ─"));
				lines.push(` ${icon}`);
				if (g.summary) lines.push(theme.fg("dim", ` ${g.summary}`));
				if (g.verdict !== "correct" && g.correctAnswer) lines.push(theme.fg("success", ` correct: ${g.correctAnswer}`));
				for (const r of g.refinements) {
					lines.push(theme.fg("warning", `  “${r.quote}”`));
					const note = [r.issue, r.correction && `→ ${r.correction}`].filter(Boolean).join(" — ");
					if (note) lines.push(theme.fg("dim", `    ${note}`));
				}
			}
			return new Text(lines.join("\n"), 0, 0);
		},
	});
}
