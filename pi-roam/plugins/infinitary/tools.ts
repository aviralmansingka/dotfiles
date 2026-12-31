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
	TASK_PRIORITIES,
	TASK_RIGORS,
	TASK_STATUS,
	TaskId,
	TaskKind,
} from "./contract.ts";
import { infinitaryPlugin } from "./plugin.ts";
import { fullPath, gitMerge, openWorktree, primaryCheckout, worktreeTopic } from "./worktree.ts";

/** The task tools' code-mode namespace: what a crewmate's allowlist names (a namespace is granted whole). */
export const TASK_NAMESPACE = agentKind(TaskKind.name);

/** The tool that raises a card: its gate matches this name. */
export const EMIT_CARD = "infinitary_emit_card";

/** What a crewmate gets when the first mate names no tools, as far as the session offers them. */
export const CREW_TOOLS: readonly string[] = [TASK_NAMESPACE, "infinitary_emit_card", "read", "write", "edit", "bash"];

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

/** `value` without its fields left undefined: a wire object has none. */
function given<T extends object>(value: T): { [K in keyof T]: Exclude<T[K], undefined> } {
	const kept = Object.entries(value).filter(([, field]) => field !== undefined);
	return Object.fromEntries(kept) as { [K in keyof T]: Exclude<T[K], undefined> };
}

/** A project's key as tasks carry it: 2 to 6 letters or digits, in capitals. */
export function projectKey(project: string): string {
	const key = project.trim().toUpperCase();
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
			"what done looks like, `project` is the project's short key (WEB), `repo` its folder, `parent` a task's key. " +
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
			"waiting (on a card), idle, done or dropped. Answers `{}`.",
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
			"Answers `{ tasks }`, each with its id, key, title, status, crewmate, branch and card.",
		parameters: obj({ status: opt(Status), project: opt(str({ max: 20 })), workspace: opt(WorkspaceId) }),
		structuredOutputSchema: obj({ tasks: arr(TaskRow) }),
		replay: "safe",
		execute: async ({ status, project, workspace }, api, context) => {
			const wanted = project === undefined ? undefined : projectKey(project);
			const args = given({ kind: TASK_NAMESPACE, workspace });
			// The rows of this kind only, as asked: their ids are tasks'.
			const rows = await nested<{ thing: TaskId; name: string; may: string[] }[]>(api, THINGS, args, context);
			const tasks = await chord(
				(ctx) =>
					Promise.all(
						rows
							.filter(({ may }) => may.includes("read"))
							.map(async ({ thing, name }) => {
								const read = await getThingWith(TaskKind, thing, "read", ctx);
								return {
									task: thing,
									key: read.key.value,
									title: name,
									project: read.project.value,
									status: read.status.value,
									priority: read.priority.value,
									parent: read.parent.value,
									crew: read.crew.value,
									branch: read.branch.value,
									card: read.card.value,
								};
							}),
					),
				context,
			);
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

/** A task's title: its name in the session's things list, else in its own place's. */
async function titleOf(task: TaskId, ctx: Ctx<PiRoamPrincipal>): Promise<string | undefined> {
	const nameAt = async (workspace: WorkspaceId) => {
		const things = await ctx.get(ThingsList, { workspace, kind: TaskKind.name, from: "" });
		const listed = await things.list.watch(ctx);
		const name = listed.value.rows.find(({ thing }) => thing === task)?.name;
		await listed.stop();
		return name;
	};
	if (ctx.principal?.kind !== "worker") throw new Error("infinitary: a session worker's call only");
	return (
		(await nameAt(ctx.principal.session)) ??
		(await nameAt((await ctx.get(ThingPlace, { thing: task })).workspace.value))
	);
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
		};
	}, context);
}

/** What the update method takes. */
type TaskPatch = {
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

/** What is wrong with a card's actions, in words the model can act on; `undefined`: nothing. */
export function cardActionsProblem(actions: CardInput["actions"]): string | undefined {
	if (actions === undefined || actions.length === 0) return undefined;
	if (actions.length !== 2 && actions.length !== 3) return "a decision has 2 or 3 actions; a note has none";
	if (new Set(actions.map(({ id }) => id)).size !== actions.length) return "each action needs an id of its own";
	if (actions.filter((action) => action.default === true).length > 1) return "only one action may be the default";
	if (actions.some(({ label }) => label.trim() === "")) return "each action needs a label that says what follows";
	if (actions.some(({ label }) => label.length > 120)) return "a label has at most 120 characters: use `detail`";
	return undefined;
}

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

/**
 * The key and priority of the task a card names by its key or its id, so the deck orders the card as its task. A key no
 * task here or above has stays as it is, without a priority (its task may live elsewhere); an id must be reachable.
 */
async function cardTask(named: string, ctx: Ctx<PiRoamPrincipal>): Promise<{ task: string; priority?: string }> {
	const key = named.trim().toUpperCase();
	if (!KEY.test(key)) {
		const read = await getThingWith(TaskKind, named.trim() as TaskId, "read", ctx);
		return { task: read.key.value, priority: read.priority.value };
	}
	if (ctx.principal?.kind !== "worker") throw new Error("infinitary: a session worker's call only");
	const things = await ctx.get(ThingsList, { workspace: ctx.principal.session, kind: TaskKind.name, from: "" });
	const listed = await things.list.watch(ctx);
	const { rows } = listed.value;
	await listed.stop();
	const tasks = await Promise.all(
		// The list holds this kind only: its ids are tasks'.
		rows.map(async ({ thing }) => withTicks(await getThing(TaskKind, thing as TaskId, ctx), "read")),
	);
	const found = tasks.find((read) => read?.key.value === key);
	return found === undefined ? { task: key } : { task: key, priority: found.priority.value };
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
		try {
			const { task } = input;
			const about = task === undefined ? {} : await chord((ctx) => cardTask(task, ctx), context);
			receipt = await raiseAsAgents(
				Card,
				// The task's priority, unless the call gives one; its key, also when the call gives its id.
				{
					input: { ...input, ...about, ...(input.priority === undefined ? {} : { priority: input.priority }) },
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
			"reply? }`, `action` the id of the action, `reply` what they typed (a reply without an action is an instruction). " +
			"Status declined, expired or closed means no choice was made: go on without it, and never take it as a yes. A note " +
			"has no actions: a finished result the captain should see; it answers at once with status open. `title` is the " +
			"ask in one line; `body` is semantic HTML with the evidence; `task` is the task's key (WEB-12) or " +
			"id, and gives the card the task's priority unless you give one. Never raise a card for progress.",
		parameters: obj({
			title: str({ min: 1, max: 200 }),
			body: opt(str({ max: 100_000 })),
			task: opt(str({ min: 1, max: 64 })),
			priority: opt(Priority),
			actions: opt(arr(CardAction, { max: 6 })),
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
			if (settled?.kind === "value") {
				const { status, result } = settled.value;
				return answered({ request, status, ...(status === "resolved" ? cardAnswer(result) : {}) });
			}
			const ended = await api.memo<Static<typeof CardStatus>>(ENDED, context);
			if (ended === undefined) throw new Error(`infinitary: card ${request} woke with no settlement`);
			return answered({ request, status: ended });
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
		`Rigor: ${rigor || "standard"}. ${PROOF[rigor] ?? PROOF.standard}`,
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
		"2. Set the task's status to waiting.",
		`3. Raise one card with ${EMIT_CARD} (task: "${key}") with that proof in its body. A change to land is a`,
		"   decision, for example Merge (default), Discard (danger) and Ask for changes. A finding with nothing to decide",
		"   is a note.",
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
	if (crew !== "" && status !== "backlog" && status !== "queued")
		return `${key} is ${status} with ${crew}: steer that crewmate, or set the status to queued to send another`;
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
			"allowlist from pi__subagents__tools__list. Dispatch independent tasks in parallel. The crewmate reports as a " +
			"message: end your turn, never poll. Answers the key, branch, worktree, crewmate and the tools it got.",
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
			if (allowed.length === 0) throw invalid("args", "tools: this session offers none of them to a crewmate");
			const agent = await api.agent(context);
			if (model !== undefined && agent.model === undefined)
				throw invalid("args", "model: you have no model provider of your own to take it from");

			const folder = repo ?? (now.repo || agent.cwd);
			if (folder === undefined) throw invalid("args", "repo: give the project's folder");
			const primary = await primaryCheckout(fullPath(folder, agent.cwd));
			// A task sent before keeps its branch, whatever its title is now.
			const branch =
				topic === undefined && now.branch !== "" ? now.branch : worktreeTopic(now.key, topic ?? now.title);
			const copy = await openWorktree({ repo: primary, topic: branch });

			const name = freeName(`crew-${now.key.toLowerCase()}`, new Set(crew.agents.map((row) => row.name)));
			const spawned = await nested<{ name: string; tools: string[] }>(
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
			const patch = given({
				status: "working",
				branch: copy.branch,
				worktree: copy.path,
				crew: spawned.name,
				repo: primary,
				model,
			});
			try {
				await patchTask(task, patch, context);
			} catch (error) {
				const said = error instanceof Error ? error.message : String(error);
				throw new Error(`${spawned.name} is working in ${copy.path}, but ${now.key} was not updated: ${said}`);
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
			"Messages a crewmate by name (crew-web-12): new facts, a correction or an answer. A working one reads it at its " +
			"next step, an idle or archived one resumes with it. Its answer comes back as a message.",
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
			"The crew now: each crewmate's name, state (working, idle, failed or stopped), model and folder. For a question " +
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
			"captain chose to merge. Refused with nothing changed while the repo or the working copy has uncommitted changes, " +
			"the repo is on another branch, or the merge conflicts. It does not push. Answers `{ key, into, commit }`.",
		parameters: obj({ task: TaskId, message: opt(str({ min: 1, max: 4000 })) }),
		structuredOutputSchema: obj({ key: str(), into: str(), commit: str() }),
		execute: async ({ task, message }, _api, context) => {
			const now = await readTask(task, context);
			if (now.branch === "" || now.repo === "")
				throw invalid("args", `${now.key} has no branch and repo to land: dispatch it first`);
			const merged = await gitMerge({
				repo: await primaryCheckout(fullPath(now.repo, undefined)),
				branch: now.branch,
				message: message ?? `Merge ${now.key}: ${now.title}`,
				worktree: now.worktree,
			});
			try {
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
The person is the captain. The main agent is the first mate: it plans, dispatches and decides what the captain sees.
- Tasks: turn every ask for work into tasks with ${TASK_NAMESPACE}__create. Give each one outcome, a goal that says what
  done looks like, and the project's short key (WEB gives WEB-12). Answer a plain question directly, without a task.
- Dispatch: send independent tasks in parallel with infinitary_dispatch. Each crewmate gets a git worktree of its own.
  Hold back a task that needs another's result. Then end your turn: reports arrive as messages. Never poll.
- Steer: pass new facts or corrections to a crewmate with infinitary_steer_crew. infinitary_crew_status shows the crew.
- Cards: only cards reach the captain's deck (${EMIT_CARD}).
  - A decision has 2 or 3 actions and exactly one default. Each label says what follows from it.
  - A note has no actions: a finished result the captain should see.
  - Never raise a card for progress. Decide yourself what the captain does not need to decide.
- Proof: a crewmate raises its own card, with proof in the body. Do not raise a second card for the same work.
- Your own decision card holds your turn until the captain answers. Dispatch first, then ask.
- Settle: a crewmate's report names the captain's choice. On merge use infinitary_land; else set the task to dropped or
  steer the crewmate. A declined, expired or closed card is never a yes: go on without that choice.
- Keep each task's status true with ${TASK_NAMESPACE}__update.
A crewmate (a subagent with a task) follows its brief: it works only in its own working copy and never dispatches.
`;
