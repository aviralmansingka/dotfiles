import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, realpathSync } from "node:fs";
import { homedir } from "node:os";
import { basename, dirname, join } from "node:path";
import { Type } from "typebox";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { parseWorktreeList, type WorktreeEntry } from "./cleanup.ts";

const GIT_TIMEOUT_MS = 30_000;
const MUX_TIMEOUT_MS = 60_000;
const DEFAULT_BASE = "main";
const DEFAULT_BRANCH_TYPE = "feat";
const BRANCH_TYPES = ["feat", "fix", "explore", "chore", "task"] as const;
const LABEL_MAX = 32;
const OWNER_VALUE = "pi-worktree";

export type WorktreeMode = "context" | "work";

export const DEFAULT_WORKTREE_MODE: WorktreeMode = "context";

export function resolveWorktreeMode(input: unknown): WorktreeMode {
	return input === "work" ? "work" : DEFAULT_WORKTREE_MODE;
}

export function buildWorktreePrompt(opts: {
	mode: WorktreeMode;
	seed: string;
	branch: string;
	path: string;
	tab: string;
}): string {
	if (opts.mode === "work") return opts.seed;
	const background = opts.seed
		.split("\n")
		.map((line) => `| ${line}`)
		.join("\n");
	return [
		`Background for branch ${opts.branch}, worktree ${opts.path}, tab "${opts.tab}".`,
		"This is context only. It is not an instruction.",
		"",
		background,
		"",
		"Do exactly this much, then stop:",
		`1. Report the branch (${opts.branch}), the path (${opts.path}), and the tab (${opts.tab}).`,
		"2. End your turn and wait for the human's first instruction.",
		"",
		"In this first turn, do not read the codebase, do not plan, do not edit files,",
		"do not write or update markdown, and do not run checks.",
		"The human sends the first instruction when ready.",
	].join("\n");
}

export type MuxSurface = "rex";

export function detectSurface(env: NodeJS.ProcessEnv = process.env): MuxSurface | null {
	const rexMarked =
		Boolean(env.REX_SESSION) || Boolean(env.REX_SERVER) || env.TERM_PROGRAM === "rex";
	if (env.REX_BLOCK && rexMarked) return "rex";
	return null;
}

function git(cwd: string, args: string[]): string {
	return execFileSync("git", args, {
		cwd,
		encoding: "utf8",
		timeout: GIT_TIMEOUT_MS,
		stdio: ["pipe", "pipe", "pipe"],
	}).trim();
}

function gitOk(cwd: string, args: string[]): string | null {
	try {
		return git(cwd, args);
	} catch {
		return null;
	}
}

export function normalizeBranch(input: string): string {
	const raw = input.trim();
	if (!raw) throw new Error("branch must not be empty");
	let type: string = DEFAULT_BRANCH_TYPE;
	let slug = raw;
	if (raw.includes("/")) {
		const slash = raw.indexOf("/");
		type = raw.slice(0, slash).trim().toLowerCase();
		slug = raw.slice(slash + 1);
	}
	if (!(BRANCH_TYPES as readonly string[]).includes(type)) {
		throw new Error(
			`branch type "${type}" is not one of: ${BRANCH_TYPES.join(", ")}. ` +
				`Pass a bare slug (defaults to ${DEFAULT_BRANCH_TYPE}/) or <type>/<slug>.`,
		);
	}
	slug = slug
		.trim()
		.toLowerCase()
		.replace(/\s+/g, "-")
		.replace(/-+/g, "-")
		.replace(/^-|-$/g, "");
	if (!/^[a-z0-9][a-z0-9._-]*$/.test(slug)) {
		throw new Error(
			`branch slug "${slug}" is invalid — use lowercase letters, digits, ".", "_", "-" (for example: dark-mode-2)`,
		);
	}
	if (slug.includes("..")) {
		throw new Error(`branch slug "${slug}" is invalid — ".." is not allowed in a ref name`);
	}
	if (slug.endsWith(".lock")) {
		throw new Error(`branch slug "${slug}" is invalid — refs cannot end in ".lock"`);
	}
	return `${type}/${slug}`;
}

export function labelFor(branch: string): string {
	const slug = branch.slice(branch.indexOf("/") + 1);
	return slug.length > LABEL_MAX ? slug.slice(0, LABEL_MAX) : slug;
}

export function primaryCheckout(worktrees: WorktreeEntry[]): string {
	const first = worktrees.find((w) => !w.bare);
	if (!first) throw new Error("git worktree list reported no checkout");
	return first.path;
}

function neutralWorktreeRoot(primary: string): string {
	return join(realHome(), ".local", "share", "rex", "worktrees", basename(primary));
}

function legacyWorktreeRoot(primary: string): string {
	return join(realHome(), ".herdr", "worktrees", basename(primary));
}

export function worktreeRoot(primary: string): string {
	const legacy = legacyWorktreeRoot(primary);
	return existsSync(legacy) ? legacy : neutralWorktreeRoot(primary);
}

function realHome(): string {
	try {
		return realpathSync(homedir());
	} catch {
		return homedir();
	}
}

export function worktreePathFor(primary: string, branch: string): string {
	return join(worktreeRoot(primary), branch.replace(/\//g, "-"));
}

export function ownershipKey(branch: string): string {
	return `branch.${branch}.piWorktree`;
}

function isOwned(repo: string, branch: string): boolean {
	const value = gitOk(repo, ["config", "--local", "--get", ownershipKey(branch)]);
	return typeof value === "string" && value.trim() !== "";
}

function markOwned(repo: string, branch: string): void {
	git(repo, ["config", "--local", ownershipKey(branch), OWNER_VALUE]);
}

export type WorktreeDecision =
	| { action: "create-fresh"; base: string }
	| { action: "create-branch" }
	| { action: "open"; path: string }
	| { action: "refuse"; reason: string };

export function decideWorktreeAction(opts: {
	branch: string;
	base: string;
	worktrees: WorktreeEntry[];
	branchExists: boolean;
	owned: boolean;
	checkoutExists: (path: string) => boolean;
}): WorktreeDecision {
	const existing = opts.worktrees.find(
		(w) => !w.bare && !w.detached && w.branch === opts.branch,
	);
	if (existing) {
		if (!opts.owned) {
			return {
				action: "refuse",
				reason:
					`branch ${opts.branch} is checked out at ${existing.path} but was not created by the worktree tool. ` +
					`Refusing to take it over — work there directly or pick another branch name.`,
			};
		}
		if (!opts.checkoutExists(existing.path)) {
			return {
				action: "refuse",
				reason:
					`branch ${opts.branch} is registered at ${existing.path} but that directory is gone. ` +
					`Run \`git worktree prune\` in the repo, then call worktree again.`,
			};
		}
		return { action: "open", path: existing.path };
	}
	if (opts.branchExists) {
		if (!opts.owned) {
			return {
				action: "refuse",
				reason:
					`branch ${opts.branch} already exists but was not created by the worktree tool. ` +
					`Refusing to check it out — pick another branch name.`,
			};
		}
		return { action: "create-branch" };
	}
	return { action: "create-fresh", base: opts.base };
}

function mux(bin: "rex", args: string[]): string {
	try {
		return execFileSync(bin, args, {
			encoding: "utf8",
			timeout: MUX_TIMEOUT_MS,
			stdio: ["pipe", "pipe", "pipe"],
		});
	} catch (error: any) {
		const stderr = typeof error?.stderr === "string" ? error.stderr.trim() : "";
		throw new Error(`${bin} ${args.join(" ")} failed: ${stderr || error?.message || String(error)}`);
	}
}

function rexJson(args: string[]): Record<string, any> | null {
	try {
		const out = mux("rex", args).trim();
		return out ? (JSON.parse(out) as Record<string, any>) : null;
	} catch {
		return null;
	}
}

export function rexSessionForBlock(blockId: string): string | null {
	if (!blockId) return null;
	const info = rexJson(["block", "inspect", blockId, "--json"]);
	const id = info?.session_id;
	return typeof id === "string" && id.trim() !== "" ? id.trim() : null;
}

export function rexTabLabel(branch: string): string {
	return `π ${labelFor(branch)}`;
}

function rexWindowByLabel(session: string, label: string): string | null {
	const listed = rexJson(["window", "ls", "-s", session, "--json"]);
	const hit = (listed?.windows ?? []).find(
		(entry: any) => entry?.label === label && typeof entry?.window_id === "string" && entry.window_id,
	);
	return typeof hit?.window_id === "string" ? hit.window_id : null;
}

function rexWindowBlock(session: string, windowId: string): string | null {
	const info = rexJson(["window", "inspect", "-s", session, windowId, "--json"]);
	const block = info?.focused_block_id ?? info?.layers?.[0]?.blocks?.[0]?.block_id;
	return typeof block === "string" && block !== "" ? block : null;
}

export function openRexTab(
	session: string,
	branch: string,
	cwd: string,
	prompt: string,
): { window: string; pane: string; created: boolean } {
	const label = rexTabLabel(branch);
	const existing = rexWindowByLabel(session, label);
	if (existing) {
		return { window: existing, pane: rexWindowBlock(session, existing) ?? "", created: false };
	}
	const out = mux("rex", [
		"window", "new", "-s", session, label,
		"--focus=false", "-c", cwd, "--json", "--", "pi",
		prompt,
	]);
	let parsed: any;
	try {
		parsed = JSON.parse(out);
	} catch {
		throw new Error(`rex window new ${label} returned non-JSON output: ${out.slice(0, 200)}`);
	}
	const windowId = parsed?.window_id;
	const pane = parsed?.block_ids?.[0] ?? parsed?.initial_windows?.[0]?.block_ids?.[0];
	if (typeof windowId !== "string" || !windowId || typeof pane !== "string" || !pane) {
		throw new Error(`rex window new ${label} returned no window or block id`);
	}
	return { window: windowId, pane, created: true };
}

const WorktreeParams = Type.Object({
	branch: Type.String({
		description:
			"Branch for the worktree: a bare slug like 'dark-mode' (becomes feat/dark-mode) or a full " +
			`'<type>/<slug>' with type one of ${BRANCH_TYPES.join(", ")}. An existing worktree/branch ` +
			"owned by this tool is reused; anything else the tool does not own is refused.",
	}),
	base: Type.Optional(
		Type.String({
			description:
				`Base branch for a NEW worktree (default "${DEFAULT_BASE}", the repo's local main; ` +
				"must exist locally). Ignored when reusing or checking out an existing branch.",
		}),
	),
	task: Type.String({
		description:
			"Required. The context or the task for the worktree: the topic being worked on in " +
			"`context` mode, or the concrete job (goal, relevant context, checks) in `work` mode. " +
			"New Rex tabs start seeded with this text. Missing, empty, and whitespace-only input " +
			"is refused. Use the current checkout or a `subagent` instead when no Pi tab is needed.",
	}),
	mode: Type.Optional(
		Type.Union([Type.Literal("context"), Type.Literal("work")], {
			description:
			'"context" (default): seed the tab with `task` as background only; it reports the ' +
			'branch, the path and the tab, then waits for the human. "work": `task` is a job and ' +
			"the tab starts it.",
		}),
	),
});

const DESCRIPTION =
	"Open a Pi tab in a linked Git worktree based on local main. Use this when the user needs to " +
	"review, steer, or resume work in its own tab and the work benefits from Git isolation. Honor " +
	"explicit worktree requests and repository checkout rules. The default `mode: \"context\"` " +
	"seeds the tab with `task` as background and makes it wait for the human; pass " +
	"`mode: \"work\"` only when the human asked for the job to start now. For other bounded " +
	"work, use the current checkout or a subagent. On `main`, prefer this tool: it opens the " +
	"owning tab. In a linked worktree, open no other tab; dispatch an interactive subagent with " +
	"`cwd` set to that checkout. Pass a concrete `task` and check `details.dispatched`. If false, " +
	"steer a running Pi with the returned line or continue at `details.cwd`, never in the parent " +
	"checkout. Tear down with /cleanup after the work ships.";

export default function worktreeExtension(pi: ExtensionAPI): void {
	pi.registerTool({
		name: "worktree",
		label: "worktree",
		description: DESCRIPTION,
		promptSnippet:
			"Open an isolated Pi tab for human follow-up or when the user or repo requires it. " +
			"Pass a concrete `task`; the default context mode seeds the tab and waits for the human.",
		parameters: WorktreeParams,
		annotations: {
			readOnlyHint: false,
			destructiveHint: false,
			idempotentHint: true,
		},
		async execute(_toolCallId, params, _signal, _onUpdate, ctx) {
			const fail = (
				message: string,
				details: Record<string, unknown> = {},
			) => ({
				content: [{ type: "text" as const, text: message }],
				isError: true,
				details: { error: message, ...details },
			});

			const task = typeof params.task === "string" ? params.task.trim() : "";
			if (!task) {
				return fail(
					"The worktree tool needs a non-empty `task`: the context or task for the new " +
						"tab. In the default context mode it is background the tab waits on; in work " +
						"mode it is the job it starts. Use the current checkout, or `subagent` with a " +
						"`cwd`, when no Pi tab is needed.",
				);
			}
			const tabMode = resolveWorktreeMode(params.mode);

			const surface = detectSurface();
			if (!surface) {
				return fail(
					"The worktree tool requires a session inside Rex. " +
					"Start pi in one, or create the worktree by hand with `git worktree add`.",
				);
			}

			const sessionCwd = typeof ctx?.cwd === "string" ? ctx.cwd : process.cwd();
			let repo: string;
			try {
				repo = git(sessionCwd, ["rev-parse", "--show-toplevel"]);
			} catch {
				return fail(`${sessionCwd} is not inside a Git repository.`);
			}

			let branch: string;
			try {
				branch = normalizeBranch(params.branch);
			} catch (error: any) {
				return fail(error?.message ?? String(error));
			}
			const base = (params.base ?? DEFAULT_BASE).trim();
			if (base === branch) {
				return fail(`base and branch are both ${branch} — pick a different branch name.`);
			}
			if (gitOk(repo, ["rev-parse", "--verify", `refs/heads/${base}`]) === null) {
				return fail(
					`base branch "${base}" does not exist locally in ${repo}. ` +
						`Pass base: "<branch>" or create the branch first.`,
			);
			}

			const worktrees = parseWorktreeList(git(repo, ["worktree", "list", "--porcelain"]));
			const branchExists =
				gitOk(repo, ["rev-parse", "--verify", `refs/heads/${branch}`]) !== null;
			const decision = decideWorktreeAction({
				branch,
				base,
				worktrees,
				branchExists,
				owned: isOwned(repo, branch),
				checkoutExists: existsSync,
			});
			if (decision.action === "refuse") {
				return fail(decision.reason, { branch });
			}

			const primary = primaryCheckout(worktrees);
			let mode: "created" | "created-existing" | "reused";
			let worktreePath: string;
			let rootPane: string | null = null;
			let workspaceId: string | null = null;
			let surfaceSession: string | null = null;
			let startedPi = false;
			let warning: string | null = null;

			if (surface === "rex") {
				const target = worktreePathFor(primary, branch);
				try {
					if (decision.action === "open") {
						worktreePath = decision.path;
						mode = "reused";
					} else {
						mkdirSync(dirname(target), { recursive: true });
						if (decision.action === "create-branch") {
							git(repo, ["worktree", "add", target, branch]);
							mode = "created-existing";
						} else {
							git(repo, ["worktree", "add", "-b", branch, target, base]);
							markOwned(repo, branch);
							mode = "created";
						}
						worktreePath = target;
					}
				} catch (error: any) {
					return fail(error?.message ?? String(error), { branch, base, surface });
				}

				const rexSessionId =
					process.env.REX_SESSION?.trim() ||
					rexSessionForBlock(process.env.REX_BLOCK?.trim() ?? "");
				if (!rexSessionId) {
					return fail(
						`The worktree is ready at ${worktreePath} (branch ${branch}), but Rex named no session ` +
							`for this pane, so no tab could be opened. Start one with ` +
							`\`rex window new ${rexTabLabel(branch)} -c ${worktreePath} -- pi\`.`,
						{ branch, path: worktreePath, surface },
					);
				}
				const prompt = buildWorktreePrompt({
					mode: tabMode,
					seed: task,
					branch,
					path: worktreePath,
					tab: rexTabLabel(branch),
				});
				try {
					const opened = openRexTab(rexSessionId, branch, worktreePath, prompt);
					rootPane = opened.pane;
					surfaceSession = rexSessionId;
					startedPi = opened.created;
				} catch (error: any) {
					return fail(
						`The worktree is ready at ${worktreePath} (branch ${branch}), but its tab could not be ` +
							`opened: ${error?.message ?? String(error)}. Start one with ` +
							`\`rex window new ${rexTabLabel(branch)} -c ${worktreePath} -- pi\`.`,
						{ branch, path: worktreePath, surface },
					);
				}
			}

			const label = labelFor(branch);
			const where = `in the repository session as tab "${rexTabLabel(branch)}" (${rootPane}), unfocused`;
			const reopenHint = `its tab \`${rexTabLabel(branch)}\` in this session`;
			const startHint = startedPi
				? ""
				: `\n- pi: not started (the surface was reused; run \`pi\` there if it is idle)`;
			const dispatched = startedPi;
			const steer = rootPane
				? `\`rex send -b ${rootPane} '<text>' && rex send-key -b ${rootPane} enter\``
				: null;
			const noun = tabMode === "context" ? "context" : "task";
			const modeLine =
				tabMode === "context"
					? "\n- mode: context (background seed only; the tab waits for the human)"
					: "";
			const seedLine =
				tabMode === "context" ? `\n- seed: ${task.replace(/\n/g, "\n  ")}` : "";
			const taskLine = dispatched
				? tabMode === "context"
					? "\n- context: dispatched to that tab's pi as background; it reports the branch, path and tab, then waits"
					: "\n- task: dispatched to that tab's pi at startup"
				: `\n- ${noun}: not sent (the tab already existed)${steer ? ` — steer it with ${steer}` : ""}`;
			const steerLine = steer ? `\n- steer it: ${steer}` : "";
			const closing = dispatched
				? tabMode === "context"
					? `That tab holds the context and is standing by: nothing has run there yet. Do not edit the ` +
						`parent checkout: keep the work in this worktree, and send the human's first instruction with ` +
						`the steer line. Tear down with /cleanup from a session in that worktree, or reopen it any ` +
						`time with ${reopenHint}.`
					: `That tab is working the task. Do not edit the parent checkout: keep the work in this ` +
						`worktree, and send follow-ups with the steer line. Tear down with /cleanup from a session ` +
						`in that worktree, or reopen it any time with ${reopenHint}.`
				: `No ${tabMode === "context" ? "instruction" : "task"} was sent and no subagent runs there. ` +
					`Do not edit the parent checkout: run commands ` +
					`as \`cd ${worktreePath} && …\`, read and edit with absolute paths under it, or dispatch a ` +
					`worker with \`subagent\` and \`cwd: ${worktreePath}\`. Tear down with /cleanup from a session ` +
					`in that worktree, or reopen it any time with ${reopenHint}.`;
			return {
				content: [
					{
						type: "text" as const,
						text:
							`Worktree ${mode === "reused" ? "reused" : "created"}; session ${where}.\n` +
							`- branch: ${branch}${mode === "created" ? ` (from ${base})` : ""}\n` +
							`- path: ${worktreePath}${startHint}${modeLine}${seedLine}${taskLine}${steerLine}` +
							(warning ? `\n- warning: ${warning}` : "") +
							`\n\n${closing}`,
					},
				],
				details: {
					branch,
					base: mode === "created" ? base : null,
					path: worktreePath,
					cwd: worktreePath,
					pane: rootPane,
					block: rootPane,
					workspace: workspaceId ?? null,
					session: surfaceSession,
					label,
					tab: rexTabLabel(branch),
					surface,
					mode,
					task,
					promptMode: tabMode,
					seed: task,
					dispatched,
					startedPi,
					warning,
				},
			};
		},
	});
}
