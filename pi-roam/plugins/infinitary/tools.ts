// What the agents do with tasks and cards. The task kind's tools (create, update, list) are behind code mode in its
// namespace, for the first mate and the crew. The direct tools: raising a card (both), and dispatching, steering and
// landing (the main conversation only, as the subagents' own spawn is).

import { createHash } from "node:crypto";
import {
	agentKind,
	agentTool,
	arr,
	type Context,
	type Ctx,
	invalid,
	type JsonObject,
	type JsonValue,
	lit,
	obj,
	oneOf,
	opt,
	type PiRoamPrincipal,
	type RequestId,
	SessionRequestWrites,
	type Static,
	str,
	ThingPlace,
	ThingsList,
	Workspace,
	WorkspaceId,
	withTicks,
} from "@earendil-works/pi-roam/v1";
import {
	chord,
	defineDoc,
	hook,
	RequestSettled,
	raiseAsAgents,
	type ToolExecutionApi,
	ToolTask,
	withRequestInvocation,
} from "@earendil-works/pi-roam/v1/worker";
import {
	answered,
	defineTool,
	getThing,
	getThingWith,
	MAKER_NOTE,
	makeAsAgents,
	type SessionObjects,
	WORKSPACE_FROM,
} from "@earendil-works/pi-roam/v1/worker/harness";
import {
	Card,
	CardAction,
	type CardAnswer,
	type CardInput,
	cardActionsProblem,
	TASK_PRIORITIES,
	TASK_RIGORS,
	TASK_STATUS,
	TaskId,
	TaskKind,
} from "./contract.ts";
import { infinitaryPlugin } from "./plugin.ts";
import { branchTip, fullPath, gitMerge, openWorktree, primaryCheckout, worktreeTopic } from "./worktree.ts";

/** The task tools' code-mode namespace: what a crewmate's allowlist names (a namespace is granted whole). */
export const TASK_NAMESPACE = agentKind(TaskKind.name);

/** The tool that raises a card: its gate matches this name. */
export const EMIT_CARD = "infinitary_emit_card";

/** What a crewmate gets when the first mate names no tools, as far as the session offers them. */
export const CREW_TOOLS: readonly string[] = [
	TASK_NAMESPACE,
	EMIT_CARD,
	"infinitary_crew_status",
	"read",
	"write",
	"edit",
	"bash",
];

const THINGS = agentTool(Workspace.name, "things");
const TASK_FROM = `\`task\` from ${TASK_NAMESPACE}__create, ${TASK_NAMESPACE}__list or ${THINGS}`;
const Status = oneOf(...TASK_STATUS);
const Priority = oneOf(...TASK_PRIORITIES);
const Rigor = oneOf(...TASK_RIGORS);

/** Runs a tool as a nested call and answers its value; its failure is thrown with its words. */
async function nested<T>(api: ToolExecutionApi, name: string, args: JsonObject, context: Context): Promise<T> {
	const result = await api.executeTool(name, args, context);
	if (result.isError) {
		const said = (result.diagnostics ?? []).map(({ message }) => message).filter((message) => message !== "");
		throw new Error(`${name}: ${said.join("; ") || "failed"}`);
	}
	// The tool's own schema checked the value: `T` is what that schema gives.
	return result.structuredOutput as T;
}

/** A project's key as tasks carry it: 2 to 6 letters or digits, in capitals. */
export function projectKey(project: string): string {
	const key = project.trim().replace(/[a-z]/g, (letter) => letter.toUpperCase());
	if (!/^[A-Z0-9]{2,6}$/.test(key)) throw invalid("args", `project: "${project}" must be 2 to 6 letters or digits`);
	return key;
}

// --- The task kind's tools ---

/** The task kind's tools, named by their verbs. */
export function taskTools(here: SessionObjects["here"]) {
	return [create(here), update(), list()];
}

/** `create`: a task in the session, or in `workspace`. */
function create(here: SessionObjects["here"]) {
	return defineTool({
		name: "create",
		description:
			`Makes a task in your session, or in a place (${WORKSPACE_FROM}). \`title\` says the work in one line, \`goal\` ` +
			"what done looks like, `project` is the project's short key (2–6 ASCII letters or digits, WEB), `repo` its folder, `parent` a task's key. " +
			`Answers \`{ task, key }\`, the key such as WEB-12. ${MAKER_NOTE}`,
		parameters: obj({
			title: str({ min: 1, max: 200 }),
			project: str({ min: 2, max: 20 }),
			goal: opt(str({ max: 4000 })),
			priority: opt(Priority),
			rigor: opt(Rigor),
			parent: opt(str({ max: 32 })),
			repo: opt(str({ max: 400 })),
			workspace: opt(WorkspaceId),
		}),
		structuredOutputSchema: obj({ task: TaskId, key: str() }),
		execute: async ({ title, project, workspace, ...rest }, _api, context) => {
			const name = title.trim();
			if (name === "") throw invalid("args", "title: say the work in one line");
			const input = { ...rest, project: projectKey(project) };
			return answered(
				await chord(async (ctx) => {
					const task = await makeAsAgents(here, workspace, TaskKind, { name, input }, ctx);
					const made = await getThingWith(TaskKind, task, "read", ctx);
					return { task, key: made.key.value };
				}, context),
			);
		},
	});
}

/** `update`: changes the fields given, and no other. */
function update() {
	return defineTool({
		name: "update",
		description:
			`Changes the fields you give of a task, and no other (${TASK_FROM}). \`status\`: backlog, queued, working, ` +
			"waiting (on a card), idle, done or dropped. Use a task key for `parent`. Dispatch sets checkout and crew fields; decision cards manage `card` (request id). Answers `{}`.",
		parameters: obj({
			task: TaskId,
			goal: opt(str({ max: 4000 })),
			status: opt(Status),
			priority: opt(Priority),
			rigor: opt(Rigor),
			parent: opt(str({ max: 32 })),
			branch: opt(str({ max: 200 })),
			worktree: opt(str({ max: 400 })),
			crew: opt(str({ max: 100 })),
			model: opt(str({ max: 120 })),
			repo: opt(str({ max: 400 })),
			card: opt(str({ max: 80 })),
		}),
		structuredOutputSchema: obj({}),
		execute: async ({ task, ...patch }, _api, context) => {
			if (Object.keys(patch).length === 0) throw invalid("args", "update: give at least one field to change");
			await chord(async (ctx) => (await getThingWith(TaskKind, task, "write", ctx)).update(patch, ctx), context);
			return answered({});
		},
	});
}

/** A task as `list` answers it. */
const TaskRow = obj({
	task: TaskId,
	key: str(),
	title: str(),
	project: str(),
	status: str(),
	priority: str(),
	parent: str(),
	crew: str(),
	branch: str(),
	card: str(),
});

/** `list`: the tasks the things tools list, each read as it is now. */
function list() {
	return defineTool({
		name: "list",
		description:
			`Lists the tasks here and above, or at a place (${WORKSPACE_FROM}), of one \`status\` or \`project\` when given. ` +
			"Answers `{ tasks }`, each with `task` (id), key, title, project, status, priority, parent, crew, branch and card.",
		parameters: obj({ status: opt(Status), project: opt(str({ max: 20 })), workspace: opt(WorkspaceId) }),
		structuredOutputSchema: obj({ tasks: arr(TaskRow) }),
		replay: "safe",
		execute: async ({ status, project, workspace }, _api, context) => {
			const wanted = project === undefined ? undefined : projectKey(project);
			const tasks = await chord(async (ctx) => {
				const rows = await taskRows(ctx, workspace);
				return rows.flatMap(({ task, name, ref }) => {
					const read = withTicks(ref, "read");
					if (!read) return [];
					return [
						{
							task,
							key: read.key.value,
							title: name,
							project: read.project.value,
							status: read.status.value,
							priority: read.priority.value,
							parent: read.parent.value,
							crew: read.crew.value,
							branch: read.branch.value,
							card: read.card.value,
						},
					];
				});
			}, context);
			return answered({
				tasks: tasks.filter(
					(row) =>
						(status === undefined || row.status === status) && (wanted === undefined || row.project === wanted),
				),
			});
		},
	});
}

// --- Reading one task ---

/** Read via the session's own grants. A crew allowlist need not include the workspace tools namespace. */
async function listedTasks(ctx: Ctx<PiRoamPrincipal>, workspace?: WorkspaceId) {
	if (ctx.principal?.kind !== "worker") throw new Error("infinitary: a session worker's call only");
	const things = await ctx.get(ThingsList, {
		workspace: workspace ?? ctx.principal.session,
		kind: TaskKind.name,
		from: "",
	});
	const listed = await things.list.watch(ctx);
	const { rows } = listed.value;
	await listed.stop();
	return rows;
}

async function taskRows(ctx: Ctx<PiRoamPrincipal>, workspace?: WorkspaceId) {
	const rows = await listedTasks(ctx, workspace);
	return Promise.all(
		rows.map(async ({ thing, name }) => {
			const task = thing as TaskId; // ThingsList is filtered to TaskKind.
			return { task, name, ref: await getThing(TaskKind, task, ctx) };
		}),
	);
}

async function titleOf(task: TaskId, ctx: Ctx<PiRoamPrincipal>): Promise<string | undefined> {
	const nameAt = async (workspace?: WorkspaceId) =>
		(await listedTasks(ctx, workspace)).find((row) => row.thing === task)?.name;
	return (await nameAt()) ?? (await nameAt((await ctx.get(ThingPlace, { thing: task })).workspace.value));
}

/** A task as it is now, opened with Work, with its title. */
export type TaskNow = {
	readonly task: TaskId;
	readonly key: string;
	readonly title: string;
	readonly goal: string;
	readonly status: string;
	readonly rigor: string;
	readonly branch: string;
	readonly worktree: string;
	readonly crew: string;
	readonly repo: string;
	readonly model: string;
	readonly card: string;
};

/** Reads `task`; refused when the agents may not change it. */
function readTask(task: TaskId, context: Context): Promise<TaskNow> {
	return chord(async (ctx) => {
		const now = await getThingWith(TaskKind, task, "write", ctx);
		return {
			task,
			key: now.key.value,
			title: (await titleOf(task, ctx)) ?? now.key.value,
			goal: now.goal.value,
			status: now.status.value,
			rigor: now.rigor.value,
			branch: now.branch.value,
			worktree: now.worktree.value,
			crew: now.crew.value,
			repo: now.repo.value,
			model: now.model.value,
			card: now.card.value,
		};
	}, context);
}

/** What the update method takes. */
type TaskPatch = {
	card?: string;
	status?: string;
	branch?: string;
	worktree?: string;
	crew?: string;
	model?: string;
	repo?: string;
};

/** Changes `task`. */
async function patchTask(task: TaskId, patch: TaskPatch, context: Context): Promise<void> {
	await chord(async (ctx) => (await getThingWith(TaskKind, task, "write", ctx)).update(patch, ctx), context);
}

// --- The direct tools ---

/** The first mate's and the crew's direct tools. */
export function crewTools() {
	return [emitCard(), dispatch(), steerCrew(), crewStatus(), land()];
}

export { cardActionsProblem } from "./contract.ts";

/** What a call of the card tool raised, kept with the call: the request, and a digest of the arguments it asked with. */
type Raised = { readonly request: RequestId; readonly asked: string };

/** The memo of a card call holding its `Raised`. */
const RAISED = infinitaryPlugin.id("raised");

/** The memo of a card call whose request had ended with no wake to come: how it ended. */
const ENDED = infinitaryPlugin.id("ended");

/** How a card ended, as the tool answers it; `open`: a note, which waits for nothing. */
const CardStatus = oneOf("open", "resolved", "declined", "expired", "closed");

/** What the captain answered on a resolved card: its request's result, stored JSON. */
function cardAnswer(result: JsonValue | undefined): CardAnswer {
	if (typeof result !== "object" || result === null || Array.isArray(result)) return {};
	const { action, reply } = result as { [key: string]: JsonValue };
	return {
		...(typeof action === "string" ? { action } : {}),
		...(typeof reply === "string" ? { reply } : {}),
	};
}

/** A task's key, as the store makes it (`WEB-12`); any other `task` of a card is a task's id. */
const KEY = /^[A-Z0-9]{2,6}-\d+$/;

/** Only the tool handling a real settlement can record consent. Main and crew share this session document. */
type Approval = { repo: string; branch: string; commit: string };
const Approvals = defineDoc<{ tasks: Record<string, Approval> }>({
	kind: infinitaryPlugin.id("approvals"),
	version: 1,
	scope: "session",
	initial: () => ({ tasks: {} }),
	checkpointWhen: () => true,
});

/** Freeze the task and reviewed commit before raising, including across a crash between raise and receipt. */
type About = { task: string; priority?: string; id?: TaskId; status?: string; review?: Approval };
const ABOUT = infinitaryPlugin.id("about");
async function cardTask(named: string, actions: CardInput["actions"], ctx: Ctx<PiRoamPrincipal>): Promise<About> {
	const key = named.trim().replace(/[a-z]/g, (letter) => letter.toUpperCase());
	const found = KEY.test(key)
		? (await taskRows(ctx)).find(({ ref }) => withTicks(ref, "read")?.key.value === key)
		: { task: named.trim() as TaskId, ref: await getThing(TaskKind, named.trim() as TaskId, ctx) };
	if (!found) return { task: key };
	const read = withTicks(found.ref, "read");
	if (!read) throw invalid("args", `Cannot read task ${named}`);
	const about: About = { task: read.key.value, priority: read.priority.value };
	if (!actions?.length || !withTicks(found.ref, "write")) return about;
	if (read.card.value) throw invalid("args", `${key} already has a decision open: ${read.card.value}`);
	about.id = found.task;
	about.status = read.status.value;
	const repo = read.repo.value;
	const branch = read.branch.value;
	if (repo && branch && actions.some((a) => a.id === "merge" && !a.declines && /^Merge\b/i.test(a.label.trim()))) {
		about.review = { repo, branch, commit: await branchTip(repo, branch, read.worktree.value) };
	}
	return about;
}

async function settleTask(
	about: About,
	request: RequestId,
	action: string | undefined,
	api: ToolExecutionApi,
	context: Context,
) {
	const { id, review } = about;
	if (!id) return;
	await api.commit(async (tx) => {
		const approvals = (await tx.doc(Approvals)).tasks;
		if (action === "merge" && review) approvals[id] = review;
		else delete approvals[id];
	}, context);
	// An archived or removed task must not swallow the captain's answer.
	try {
		await chord(async (ctx) => {
			const task = await getThingWith(TaskKind, id, "write", ctx);
			if (task.card.value === request)
				await task.update(
					{ card: "", ...(task.status.value === "waiting" ? { status: about.status ?? "idle" } : {}) },
					ctx,
				);
		}, context);
	} catch (error) {
		api.diagnostic({
			severity: "warn",
			message: `${about.task}: card settled but task link could not be cleared: ${String(error)}`,
		});
	}
}

/**
 * The gate that raises the card and parks a decision until the captain settles it (`RequestSettled`, the type's
 * `notice: false`). A parked call runs its gate again on every wake, also after a restart: the same call raises the same
 * request. A note is raised and not waited for.
 */
export const CARD_GATE = hook(ToolTask, {
	beforeTool: async (call, api, context) => {
		if (call.name !== EMIT_CARD) return undefined;
		// The call's arguments passed the tool's schema: Durable checks them before its hooks.
		const { why, ...input } = call.arguments as CardInput & { why?: string };
		if (!input.title.trim()) return { block: "title: give the card a title" };
		const problem = cardActionsProblem(input.actions);
		if (problem !== undefined) return { block: `actions: ${problem}` };
		const asked = createHash("sha256").update(JSON.stringify(call.arguments)).digest("hex");
		const before = await api.memo<Raised>(RAISED, context);
		if (before !== undefined && before.asked !== asked)
			return { block: "The card changed after it was raised. Raise it again as a new card." };
		const decision = input.actions !== undefined && input.actions.length > 0;
		if (before !== undefined) {
			if (!decision || (await api.readSignal(RequestSettled, before.request, context)) !== undefined)
				return undefined;
		}
		const invocation = { conversationId: api.conversationId, callId: call.id, taskId: api.taskId };
		let receipt: Awaited<ReturnType<typeof raiseAsAgents>>;
		let about = await api.memo<About>(ABOUT, context);
		try {
			if (!about && input.task !== undefined) {
				const named = input.task;
				const current = await chord((ctx) => cardTask(named, input.actions, ctx), context);
				about = await api.memo<About>(ABOUT, current, context);
			}
			if (about) {
				input.task = about.task;
				if (input.priority === undefined && about.priority) input.priority = about.priority;
				// Show the actual source even if the agent omitted it. Details render as text, not agent HTML.
				if (about.review && input.actions) {
					const { branch, commit } = about.review;
					input.actions = input.actions.map((choice) => {
						if (choice.id !== "merge") return choice;
						const detail = [choice.detail, `${branch} @ ${commit}`].filter(Boolean).join(" · ");
						if (detail.length > 600)
							throw invalid("args", "Shorten the Merge detail to leave room for the reviewed branch and commit");
						return { ...choice, detail };
					});
				}
			}
			receipt = await raiseAsAgents(
				Card,
				// The task's priority, unless the call gives one; its key, also when the call gives its id.
				{
					input,
					why: why ?? "Waiting on the captain",
				},
				withRequestInvocation(invocation, context),
			);
		} catch (error) {
			// A pass while the type isn't back (this plugin reloading) waits on the card already raised.
			if (before === undefined) throw error;
			return { sleep: { signals: [RequestSettled.key(before.request)] } };
		}
		if (before === undefined) await api.memo<Raised>(RAISED, { request: receipt.request, asked }, context);
		if (!decision) return undefined;
		if (before === undefined && receipt.status === "open") {
			if (about?.id) {
				try {
					await patchTask(about.id, { card: receipt.request, status: "waiting" }, context);
				} catch (error) {
					// No parked caller will receive this answer if the hook fails. Withdraw instead of leaving a live card.
					await chord(async (ctx) => {
						if (ctx.principal?.kind !== "worker") throw error;
						const writes = await ctx.get(SessionRequestWrites, { session: ctx.principal.session });
						await writes.withdraw({ request: receipt.request }, ctx);
					}, context);
					throw error;
				}
			}
		}
		if (receipt.status !== "open" && receipt.status !== "resolved") {
			// Ended with no wake to come (the session was archived while it waited): answered now, never parked for good.
			await api.memo<string>(ENDED, receipt.status, context);
			return undefined;
		}
		return { sleep: { signals: [RequestSettled.key(receipt.request)] } };
	},
});

function emitCard() {
	return defineTool({
		name: EMIT_CARD,
		direct: true,
		callers: ["model"],
		description:
			"Puts one card on the captain's deck. A decision has 2 or 3 actions: mark one `default`, and let each label say " +
			"what follows from it. The call then waits and answers what the captain chose: `{ request, status, action?, " +
			"reply? }`. Only the chosen action id is consent. A reply accompanies that action; Decline sends no text. " +
			"For a git merge use id `merge`, label starting with Merge, and attach the task after committing. " +
			"Status declined, expired or closed means no choice was made: go on without it, and never take it as a yes. A note " +
			"has no actions: a finished result the captain should see; it answers at once with status open. `title` is the " +
			"ask in one line; `body` is semantic HTML with the evidence; `task` is the task's key (WEB-12) or " +
			`id from ${TASK_NAMESPACE}__create or ${TASK_NAMESPACE}__list. One open decision per task. ` +
			"A reachable task sets priority unless overridden. Never raise progress cards.",
		parameters: obj({
			title: str({ min: 1, max: 200 }),
			body: opt(str({ max: 100_000 })),
			task: opt(str({ min: 1, max: 64 })),
			priority: opt(Priority),
			actions: opt(arr(CardAction, { max: 3 })),
			why: opt(str({ min: 1, max: 400 })),
		}),
		structuredOutputSchema: obj({ request: str(), status: CardStatus, action: opt(str()), reply: opt(str()) }),
		// It only reads what its gate raised and what the captain settled: `CARD_GATE` ran before it.
		replay: "safe",
		execute: async ({ actions }, api, context) => {
			const raised = await api.memo<Raised>(RAISED, context);
			if (raised === undefined) throw new Error("infinitary: the card was not raised (its gate did not run)");
			const { request } = raised;
			if (actions === undefined || actions.length === 0) return answered({ request, status: "open" });
			const settled = await api.readSignal(RequestSettled, request, context);
			const value = settled?.kind === "value" ? settled.value : undefined;
			const status = value?.status ?? (await api.memo<Static<typeof CardStatus>>(ENDED, context));
			if (!status) throw new Error(`infinitary: card ${request} woke with no settlement`);
			const answer = status === "resolved" ? cardAnswer(value?.result) : {};
			const about = await api.memo<About>(ABOUT, context);
			if (about?.id) await settleTask(about, request, answer.action, api, context);
			return answered({ request, status, ...answer });
		},
	});
}

/** What `pi__subagents__tools__list` answers the main agent. */
type CrewList = {
	readonly agents: readonly {
		readonly name: string;
		readonly state: "working" | "idle" | "failed" | "stopped";
		readonly model: { readonly model: string } | null;
		readonly location: { readonly folder: string } | null;
	}[];
	readonly tools?: readonly { readonly name: string }[];
};

/** How a crewmate proves its work, by the task's rigor. */
const PROOF: Readonly<Record<string, string>> = {
	quick: "Run the narrowest check that can fail.",
	standard: "Run the project's tests and checks for what you changed.",
	careful: "Reproduce the problem first, add a test that fails without your change, then run the full test suite.",
};

/** A crewmate's first message: all it knows of its task. */
export function crewBrief(
	{ task, key, title, goal, rigor }: Pick<TaskNow, "task" | "key" | "title" | "goal" | "rigor">,
	{ branch, path }: { readonly branch: string; readonly path: string },
	brief?: string,
): string {
	return [
		`You are the crewmate for ${key}: ${title}`,
		`Goal: ${goal || title}`,
		...(brief === undefined || brief.trim() === "" ? [] : [`From the first mate: ${brief.trim()}`]),
		"",
		`Working copy: ${path}`,
		`Branch: ${branch}`,
		`Task id: ${task} (for ${TASK_NAMESPACE}__update)`,
		`Rigor: ${rigor || "standard"}. Use the project's own tests and checks. ${PROOF[rigor] ?? PROOF.standard}`,
		"",
		"Rules:",
		"- Edit files only in the working copy. Never touch another checkout.",
		"- Before you edit, read the repo's AGENTS.md and CLAUDE.md where they exist, and follow them.",
		"- Do this task and nothing else. Report other problems; do not fix them.",
		"- Commit your work on the branch. Do not merge, push or change branches: the first mate lands the work.",
		"- If you are blocked or the goal is unclear, message `main` with pi__subagents__tools__send. Do not guess.",
		"",
		"When the work is done:",
		"1. Gather proof: what was true before, what is true now, and the output of the checks you ran. Say what failed.",
		"2. Check that all changes are committed. A decision sets the task to waiting until it settles.",
		`3. Raise one card with ${EMIT_CARD} (task: "${task}") with that proof in its body. A change to land is a`,
		"   decision: Merge (id merge, default), Discard (danger) and Ask for changes. A finding with nothing to decide",
		"   is a note. Only a chosen action is consent, never the reply text.",
		"4. A decision waits for the captain and answers the action and reply. For changes: set the status to working, do",
		"   them and raise a new card. A declined, expired or closed card is no yes: land and discard nothing.",
		"5. Set the task's status to idle. End with a short final answer that names the captain's choice: it is your report",
		"   to the first mate, who merges or discards.",
	].join("\n");
}

/** `base`, or the first of `base-2`, `base-3`, ... that no crewmate in `taken` has. */
export function freeName(base: string, taken: ReadonlySet<string>): string {
	let name = base;
	for (let n = 2; taken.has(name); n++) name = `${base}-${n}`;
	return name;
}

/** Why `task` can't be dispatched now, given the crew's rows; `undefined`: it can. */
export function dispatchProblem(
	{ key, status, crew }: Pick<TaskNow, "key" | "status" | "crew">,
	agents: CrewList["agents"],
): string | undefined {
	if (status === "done" || status === "dropped") return `${key} is ${status}: set its status to queued to reopen it`;
	if (crew !== "" && agents.some(({ name, state }) => name === crew && state === "working"))
		return `${crew} is still working on ${key}: use infinitary_steer_crew`;
	if (status !== "backlog" && status !== "queued")
		return `${key} is ${status}: steer the current crewmate or set the status to queued to send another`;
	return undefined;
}

function dispatch() {
	return defineTool({
		name: "infinitary_dispatch",
		direct: true,
		callers: ["model"],
		scope: "main",
		description:
			`Sends a crewmate to work on a task (${TASK_FROM}) in a git worktree of its own, and sets the task to working. ` +
			"`repo` is the project's folder on this machine (default: the task's, else yours); `topic` replaces the title in " +
			"the branch name; `model` is a model id of your own provider; `brief` adds what the goal leaves out; `tools` is an " +
			`allowlist from pi__subagents__tools__list; include ${TASK_NAMESPACE}, ${EMIT_CARD}, read and bash. ` +
			"Send backlog or queued tasks only. Dispatch independent tasks in parallel. The crewmate reports as a " +
			"message: end your turn, never poll. Answers `{ task, key, branch, worktree, crew, tools }`.",
		parameters: obj({
			task: TaskId,
			repo: opt(str({ min: 1, max: 400 })),
			topic: opt(str({ min: 1, max: 200 })),
			model: opt(str({ min: 1, max: 120 })),
			tools: opt(arr(str({ min: 1 }))),
			brief: opt(str({ max: 20_000 })),
		}),
		structuredOutputSchema: obj({
			task: TaskId,
			key: str(),
			branch: str(),
			worktree: str(),
			crew: str(),
			tools: arr(str()),
		}),
		execute: async ({ task, repo, topic, model, tools, brief }, api, context) => {
			const now = await readTask(task, context);
			const crew = await nested<CrewList>(api, "pi__subagents__tools__list", {}, context);
			const problem = dispatchProblem(now, crew.agents);
			if (problem !== undefined) throw invalid("args", problem);

			// All that can be refused is refused before the working copy is made.
			const offered = new Set((crew.tools ?? []).map(({ name }) => name));
			const allowed = (tools ?? CREW_TOOLS).filter((name) => offered.has(name));
			const missing = [TASK_NAMESPACE, EMIT_CARD, "read", "bash"].filter((name) => !allowed.includes(name));
			if (missing.length)
				throw invalid(
					"args",
					`tools: the crew brief requires ${missing.join(", ")}; check the allowlist and available tools`,
				);
			const agent = await api.agent(context);
			if (model !== undefined && agent.model === undefined)
				throw invalid("args", "model: you have no model provider of your own to take it from");

			if (model !== undefined && agent.model && !api.models.getModel(agent.model.provider, model))
				throw invalid("args", `model: ${model} is not available from ${agent.model.provider}`);
			const folder = repo ?? (now.repo || agent.cwd);
			if (folder === undefined) throw invalid("args", "repo: give the project's folder");
			const primary = await primaryCheckout(fullPath(folder, agent.cwd));
			// A task sent before keeps its branch, whatever its title is now.
			const branch =
				topic === undefined && now.branch !== "" ? now.branch : worktreeTopic(now.key, topic ?? now.title);
			if (!branch.split("/")[1]?.startsWith(`${now.key.toLowerCase()}-`))
				throw invalid("args", `Branch ${branch} does not belong to ${now.key}`);
			const copy = await openWorktree({ repo: primary, topic: branch });
			if (crew.agents.some((row) => row.state === "working" && row.location?.folder === copy.path))
				throw invalid("args", `${copy.path} already has a working crewmate`);

			const name = freeName(`crew-${now.key.toLowerCase()}`, new Set(crew.agents.map((row) => row.name)));
			// Claim before spawn so a second dispatch loses the transaction and an early crew update is not overwritten.
			await patchTask(
				task,
				{
					status: "working",
					branch: copy.branch,
					worktree: copy.path,
					crew: name,
					repo: primary,
					model: model ?? agent.model?.modelId ?? "",
				},
				context,
			);
			let spawned: { name: string; tools: string[]; note?: string };
			try {
				spawned = await nested<typeof spawned>(
					api,
					"pi__subagents__tools__spawn",
					{
						name,
						context: "fresh",
						task: crewBrief(now, copy, brief),
						tools: allowed,
						location: { folder: copy.path },
						...(model === undefined || agent.model === undefined
							? {}
							: { model: { provider: agent.model.provider, model, thinking: agent.thinkingLevel } }),
					},
					context,
				);
				if (spawned.note) throw new Error(spawned.note); // fresh spawns report a model that never ran
			} catch (error) {
				const said = error instanceof Error ? error.message : String(error);
				try {
					await patchTask(
						task,
						{
							status: now.status,
							branch: now.branch,
							worktree: now.worktree,
							crew: now.crew,
							repo: now.repo,
							model: now.model,
						},
						context,
					);
				} catch (rollback) {
					throw new Error(
						`${now.key}: spawn failed (${said}); could not restore task (${String(rollback)}). Check ${name} in ${copy.path}.`,
					);
				}
				throw new Error(
					`${now.key}: could not dispatch ${name}: ${said}. Task restored; checkout retained at ${copy.path}. Check crew status before retrying.`,
				);
			}
			return answered({
				task,
				key: now.key,
				branch: copy.branch,
				worktree: copy.path,
				crew: spawned.name,
				tools: spawned.tools,
			});
		},
	});
}

function steerCrew() {
	return defineTool({
		name: "infinitary_steer_crew",
		direct: true,
		callers: ["model"],
		scope: "main",
		description:
			"Messages a crewmate by name from infinitary_dispatch or infinitary_crew_status: new facts, a correction or an answer. A working one reads it at its " +
			"next step, an idle or archived one resumes with it. Returns `{ sent: true }`; its answer comes as a message.",
		parameters: obj({ name: str({ min: 1, max: 200 }), message: str({ min: 1 }) }),
		structuredOutputSchema: obj({ sent: lit(true) }),
		execute: async ({ name, message }, api, context) => {
			await nested(api, "pi__subagents__tools__send", { to: name, message }, context);
			return answered({ sent: true });
		},
	});
}

function crewStatus() {
	return defineTool({
		name: "infinitary_crew_status",
		direct: true,
		callers: ["model"],
		description:
			"Answers `{ crew }`: each crewmate's name, state (working, idle, failed or stopped), model and folder. For a question " +
			"about the crew, never to poll: a crewmate's report reaches you as a message.",
		parameters: obj({}),
		structuredOutputSchema: obj({
			crew: arr(obj({ name: str(), state: str(), model: opt(str()), folder: opt(str()) })),
		}),
		replay: "safe",
		execute: async (_args, api, context) => {
			const { agents } = await nested<CrewList>(api, "pi__subagents__tools__list", {}, context);
			return answered({
				crew: agents.map(({ name, state, model, location }) => ({
					name,
					state,
					...(model === null ? {} : { model: model.model }),
					...(location === null ? {} : { folder: location.folder }),
				})),
			});
		},
	});
}

function land() {
	return defineTool({
		name: "infinitary_land",
		direct: true,
		callers: ["model"],
		scope: "main",
		description:
			`Merges a task's branch into its repo's default branch and sets the task to done (${TASK_FROM}). Only after the ` +
			"captain clicked Merge (id `merge`) on this task's decision in this session, for its current commit. Refuses if the repo or the working copy has changes, " +
			"the repo is on another branch, or the merge conflicts. It does not push. Answers `{ key, into, commit }`.",
		parameters: obj({ task: TaskId, message: opt(str({ min: 1, max: 4000 })) }),
		structuredOutputSchema: obj({ key: str(), into: str(), commit: str() }),
		execute: async ({ task, message }, api, context) => {
			const now = await readTask(task, context);
			if (!now.branch || !now.repo || !now.worktree)
				throw invalid("args", `${now.key} needs a branch, repo and worktree to land: dispatch it first`);
			const approval = (await api.snapshot(Approvals, context))?.tasks[task];
			if (
				now.card ||
				now.status === "waiting" ||
				now.status === "done" ||
				now.status === "dropped" ||
				!approval ||
				approval.repo !== now.repo ||
				approval.branch !== now.branch
			)
				throw invalid(
					"args",
					`${now.key}: need the captain's Merge choice on a decision for this active task in this session`,
				);
			const merged = await gitMerge({
				approvedCommit: approval.commit,
				repo: await primaryCheckout(fullPath(now.repo, undefined)),
				branch: now.branch,
				message: message ?? `Merge ${now.key}: ${now.title}`,
				worktree: now.worktree,
			});
			try {
				await api.commit(async (tx) => {
					delete (await tx.doc(Approvals)).tasks[task];
				}, context);
				await patchTask(task, { status: "done" }, context);
			} catch (error) {
				const said = error instanceof Error ? error.message : String(error);
				throw new Error(
					`${now.key} is merged into ${merged.into} (${merged.commit}), but not set to done: ${said}`,
				);
			}
			return answered({ key: now.key, ...merged });
		},
	});
}

/** The Infinitary protocol: a section of every conversation's prompt, the main agent's and a crewmate's. */
export const PROMPT_TEXT = `Infinitary protocol:
The person is the captain. As main agent (first mate), plan and delegate; do not do project work yourself.
- Answer plain questions directly. For every work request use ${TASK_NAMESPACE}__create: one outcome per task,
  a clear goal and the project's short key (WEB gives WEB-12).
- Send independent tasks in parallel with infinitary_dispatch, one crewmate and worktree per task. Hold dependent
  tasks. Then end your turn: reports arrive as messages. Never poll. Use infinitary_steer_crew for corrections.
- Bring decisions and results to the captain only through ${EMIT_CARD}. Never send progress cards.
  Put evidence in the body: why, changes and checks. A note has no actions. A decision has 2 or 3 actions with
  clear consequences and exactly one default. It parks your call: dispatch independent work first.
- Crew raise their own cards. Do not duplicate them. Only a clicked action is consent, never a reply or passing tests.
  Declined, expired or closed means no consent. Use infinitary_land only after the captain clicks Merge on the task's
  card. Steer for changes. Keep status accurate with ${TASK_NAMESPACE}__update: done for results, dropped for discard.
As a crewmate follow your brief, work only in your working copy and never dispatch, merge or push.
`;
