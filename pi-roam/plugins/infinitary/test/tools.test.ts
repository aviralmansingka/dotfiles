// The agents' side of the plugin. Alone: names, card rules, dispatch rules, the crewmate's brief, and landing in a
// temporary repo. With an agent (a real server and session worker, a scripted model): the task
// tools, and a card whose call parks until the machine's owner settles it.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
	cpSync,
	existsSync,
	mkdirSync,
	mkdtempSync,
	readFileSync,
	realpathSync,
	rmSync,
	symlinkSync,
	writeFileSync,
} from "node:fs";
import { homedir, tmpdir } from "node:os";
import { basename, join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import {
	type Ctx,
	BACKGROUND_CONTEXT as context,
	idOf,
	type JsonObject,
	type PiRoamPrincipal,
	type Reference,
	Request,
	type RequestId,
	RequestInbox,
	type SessionId,
	sessionOf,
	ThingsList,
	until,
	uuidv7,
	type WorkspaceId,
	withTicks,
} from "@earendil-works/pi-roam/v1";
import { Project } from "@earendil-works/pi-roam/v1/coding";
import { makeThing, makeWorkspace, Things } from "@earendil-works/pi-roam/v1/server";
import { AgentConversation, AgentKind, SessionWorkspace } from "@earendil-works/pi-roam/v1/sessions";
import {
	callAnswer,
	callsAnswer,
	ids,
	owner,
	type PagePerson,
	TEST_MODEL_PROVIDER,
	type TestServer,
	testModelProvider,
	testServer,
	within,
} from "@earendil-works/pi-roam/v1/testing";
import type { ConversationView, EntryRecord } from "@earendil-works/pi-roam/v1/web";
import { type TaskId, TaskKind } from "../contract.ts";
import {
	CREW_TOOLS,
	cardActionsProblem,
	crewBrief,
	crewTools,
	dispatchProblem,
	freeName,
	projectKey,
	TASK_NAMESPACE,
} from "../tools.ts";
import { branchTip, gitMerge, parseWorktree, primaryCheckout, slugify, worktreeTopic } from "../worktree.ts";

const ROOT = fileURLToPath(new URL("../", import.meta.url));

describe("names", () => {
	it("slugs a title in short kebab case, cut at a word", () => {
		assert.equal(slugify("  Fix the Café's login!  "), "fix-the-cafe-s-login");
		assert.equal(slugify("日本"), "task");
		const long = slugify("Replace the whole authentication middleware everywhere");
		assert.equal(long, "replace-the-whole-authentication");
		assert.equal(slugify("x".repeat(60)).length, 40);
	});

	it("makes a topic the worktree helper takes, whatever the title holds", () => {
		assert.equal(worktreeTopic("WEB-12", "fixx"), "task/web-12-fixx");
		assert.equal(worktreeTopic("WEB-12", "Fix login"), "task/web-12-fix-login");
		assert.equal(worktreeTopic("WEB-12", "fix/Login loop"), "fix/web-12-login-loop");
		assert.equal(worktreeTopic("WEB-12", "and/or $(rm -rf /)"), "task/web-12-and-or-rm-rf");
		assert.equal(worktreeTopic("WEB-12", "--cleanup"), "task/web-12-cleanup");
	});

	it("takes project keys of 2 to 6 letters or digits, in capitals", () => {
		assert.equal(projectKey(" web "), "WEB");
		for (const wrong of ["w", "toolong", "a-b", "ßa", ""]) assert.throws(() => projectKey(wrong), /2 to 6/);
	});

	it("reads only a whole answer of the worktree helper", () => {
		const made = { branch: "task/web-1-x", path: "/w", status: "create" };
		assert.deepEqual(parseWorktree(JSON.stringify(made)), made);
		assert.throws(() => parseWorktree("oops"), /no JSON/);
		assert.throws(() => parseWorktree("null"), /no branch/);
	});

	it("gives a second crewmate of a task a name of its own", () => {
		assert.equal(freeName("crew-web-1", new Set()), "crew-web-1");
		assert.equal(freeName("crew-web-1", new Set(["crew-web-1", "crew-web-1-2"])), "crew-web-1-3");
	});
});

describe("a card's actions", () => {
	const action = (id: string, more = {}) => ({ id, label: `Do ${id}`, ...more });

	it("are none (a note), two or three", () => {
		assert.equal(cardActionsProblem(undefined), undefined);
		assert.equal(cardActionsProblem([]), undefined);
		assert.equal(cardActionsProblem([action("a", { default: true }), action("b")]), undefined);
		assert.equal(cardActionsProblem([action("a", { default: true }), action("b"), action("c")]), undefined);
		assert.match(cardActionsProblem([action("a")])!, /2 or 3/);
		assert.match(cardActionsProblem(["a", "b", "c", "d"].map((id) => action(id)))!, /2 or 3/);
	});

	it("have ids of their own, one default, and labels within 120 characters", () => {
		assert.match(cardActionsProblem([action("a"), action("b")])!, /exactly one default/);
		assert.match(cardActionsProblem([action(" "), action("b")])!, /nonblank id/);
		assert.match(cardActionsProblem([action("a"), action("a")])!, /id of its own/);
		assert.match(cardActionsProblem([action("a", { default: true }), action("b", { default: true })])!, /default/);
		assert.match(cardActionsProblem([action("a"), action("b", { label: "x".repeat(121) })])!, /120/);
		assert.match(cardActionsProblem([action("a"), action("b", { label: " " })])!, /label/);
	});
});

describe("dispatch", () => {
	const agents = [{ name: "crew-web-1", state: "working" as const, model: null, location: null }];

	it("takes a waiting task once, and refuses a settled one or one being worked on", () => {
		assert.equal(dispatchProblem({ key: "WEB-1", status: "backlog", crew: "" }, []), undefined);
		assert.equal(dispatchProblem({ key: "WEB-1", status: "queued", crew: "crew-web-1" }, []), undefined);
		assert.match(dispatchProblem({ key: "WEB-1", status: "done", crew: "" }, [])!, /reopen/);
		assert.match(dispatchProblem({ key: "WEB-1", status: "queued", crew: "crew-web-1" }, agents)!, /still working/);
		assert.match(dispatchProblem({ key: "WEB-1", status: "waiting", crew: "crew-web-1" }, [])!, /steer/);
	});

	it("briefs the crewmate with all it needs, in about 30 lines", () => {
		const task = {
			task: "t1" as TaskId,
			key: "WEB-12",
			title: "Fix login",
			goal: "Login works offline",
			rigor: "careful",
		};
		const text = crewBrief(task, { branch: "task/web-12-fix-login", path: "/work/web-12" }, "Start in auth.ts");
		for (const part of [
			"WEB-12: Fix login",
			"Login works offline",
			"/work/web-12",
			"task/web-12-fix-login",
			"Rigor: careful",
			"Start in auth.ts",
			"AGENTS.md",
			"CLAUDE.md",
			"infinitary_emit_card",
			"t1",
		])
			assert.ok(text.includes(part), `the brief says ${part}`);
		assert.ok(text.split("\n").length <= 32);
		assert.ok(!crewBrief(task, { branch: "b", path: "/p" }).includes("From the first mate"));
	});

	it("keeps dispatch, steer and land to the main conversation, and the crew's tools open to it", () => {
		const scopes = new Map(crewTools().map((tool) => [tool.name, (tool as { scope?: string }).scope]));
		for (const name of ["infinitary_dispatch", "infinitary_steer_crew", "infinitary_land"])
			assert.equal(scopes.get(name), "main");
		assert.equal(scopes.get("infinitary_emit_card"), undefined);
		assert.equal(TASK_NAMESPACE, "aviral__infinitary__task");
		assert.ok(CREW_TOOLS.includes(TASK_NAMESPACE) && CREW_TOOLS.includes("infinitary_emit_card"));
	});
});

describe("landing", () => {
	let repo: string;
	const git = (...args: string[]) => execFileSync("git", args, { cwd: repo, encoding: "utf8", stdio: "pipe" }).trim();
	const commit = (file: string, text: string) => {
		writeFileSync(join(repo, file), text);
		git("add", file);
		git("commit", "-m", `write ${file}`);
	};
	beforeEach(() => {
		repo = realpathSync(mkdtempSync(join(tmpdir(), "infinitary-")));
		git("init", "-b", "main");
		for (const [key, value] of [
			["user.name", "Test"],
			["user.email", "test@example.com"],
			["commit.gpgsign", "false"],
			["core.hooksPath", "/dev/null"],
		] as const)
			git("config", key, value);
		commit("a.txt", "one\n");
		git("checkout", "-b", "task/web-1-x");
		commit("a.txt", "two\n");
		git("checkout", "main");
	});
	afterEach(() => rmSync(repo, { recursive: true, force: true }));
	const land = (branch = "task/web-1-x") => gitMerge({ repo, branch, message: "Merge WEB-1: X" });

	it("merges the branch with a merge commit, once", async () => {
		assert.equal(await primaryCheckout(repo), repo);
		const { into, commit: made } = await land();
		assert.equal(into, "main");
		assert.equal(git("rev-parse", "HEAD"), made);
		assert.equal(git("log", "-1", "--format=%s"), "Merge WEB-1: X");
		assert.equal(readFileSync(join(repo, "a.txt"), "utf8"), "two\n");
		await assert.rejects(land(), /nothing to merge/);
	});

	it("refuses uncommitted changes, another branch and an unknown one", async () => {
		await assert.rejects(land("task/none"), /no task branch/);
		writeFileSync(join(repo, "b.txt"), "new\n");
		await assert.rejects(land(), /uncommitted changes/);
		rmSync(join(repo, "b.txt"));
		git("checkout", "task/web-1-x");
		await assert.rejects(land(), /not main/);
	});

	it("rejects a branch that changed after review", async () => {
		const branch = "task/web-1-x";
		const approvedCommit = await branchTip(repo, branch);
		git("checkout", branch);
		commit("a.txt", "not reviewed");
		git("checkout", "main");
		await assert.rejects(gitMerge({ repo, branch, message: "Merge", approvedCommit }), /changed since review/);
		assert.equal(readFileSync(join(repo, "a.txt"), "utf8"), "one\n");
	});

	it("aborts a merge that conflicts, and leaves the repo as it was", async () => {
		commit("a.txt", "three\n");
		const head = git("rev-parse", "HEAD");
		await assert.rejects(land(), /does not merge into main[\s\S]*CONFLICT/);
		assert.equal(git("status", "--porcelain"), "");
		assert.equal(git("rev-parse", "HEAD"), head);
	});
});

describe("with an agent", () => {
	let plugin: string;
	let t: TestServer;
	let captain: PagePerson;
	let pi: WorkspaceId;
	// A copy without its page, its packages linked: a test's build refuses the API's own files (`/v1/worker/harness`)
	// while they lie inside the plugin's folder, as an installed `node_modules` does. In Pi they lie outside it.
	before(() => {
		plugin = join(realpathSync(mkdtempSync(join(tmpdir(), "infinitary-plugin-"))), "infinitary");
		const left = new Set(["node_modules", "test"]);
		cpSync(ROOT, plugin, {
			recursive: true,
			filter: (file) => !left.has(basename(file)) && !file.endsWith(".tsx"),
		});
		symlinkSync(join(ROOT, "node_modules"), join(plugin, "node_modules"));
	});
	after(() => rmSync(join(plugin, ".."), { recursive: true, force: true }));
	beforeEach(async () => {
		t = await testServer({ plugins: [plugin, TEST_MODEL_PROVIDER] }, context);
		captain = await owner(t, context);
		pi = await t.host.root(async (ctx) => (await ctx.get(Things, {})).pi({}, ctx), context);
	});
	afterEach(async () => t?.close(context));

	const asCaptain = async <T>(fn: (ctx: Ctx<PiRoamPrincipal>) => Promise<T>) =>
		(await t.client(captain, context)).root(fn, context);

	/** A session whose model answers `script` in turn, then "Done.". */
	async function sessionWith(script: readonly string[], workspace = pi): Promise<SessionId> {
		const args = { workspace, by: captain, script: [...script, "Done."] };
		const provider = await testModelProvider(t, args, context);
		const model = { provider, model: ids.model("faux-1"), thinking: "off" } as const;
		return t.host.root(async (ctx) => {
			const by = { kind: "person", person: captain.person } as const;
			const draft = { workspace, name: "Deck", input: { model }, by };
			const made = await makeWorkspace(await ctx.get(Things, {}), SessionWorkspace, draft, ctx);
			return sessionOf(made.workspace);
		}, context);
	}

	/** The session's main conversation, as the captain holds it. */
	async function mainOf(session: SessionId, ctx: Ctx<PiRoamPrincipal>) {
		const things = await ctx.get(ThingsList, { workspace: session, kind: AgentKind.name, from: "" });
		const [row] = (await until(things.list, ({ rows }) => rows.length > 0, within("the agent", ctx))).rows;
		const agent = await ctx.get(AgentKind.contract, { workspace: session, thing: idOf(AgentKind, row!)! });
		const main = (await until(agent.main, (key) => key !== null, within("the main conversation", ctx)))!;
		return ctx.get(AgentConversation, { session, conversation: main });
	}

	const send = (session: SessionId) =>
		asCaptain(async (ctx) => {
			const feed = withTicks(await mainOf(session, ctx), "send")!;
			await feed.submit({ parts: ["Go."], whenBusy: "steer", requestId: uuidv7() }, ctx);
		});

	const textOf = (entry: EntryRecord | undefined) => {
		const content = entry?.model?.[0]?.content ?? [];
		return typeof content === "string" ? content : content.map((part) => ("text" in part ? part.text : "")).join("");
	};

	/** What the session's tools answered, once its agent said "Done.". */
	const results = (session: SessionId) =>
		asCaptain(async (ctx) => {
			const read = withTicks(await mainOf(session, ctx), "read")!;
			const done = (view: ConversationView | null) =>
				view?.entries.some((entry) => entry.kind === "pi.assistant" && textOf(entry) === "Done.") ?? false;
			const view = await until(read.view, (now) => done(now as ConversationView | null), within("the answer", ctx));
			const entries = (view as ConversationView).entries;
			assert.ok(
				!entries.some(({ kind }) => kind === "pi.things.request-status"),
				"a card starts no turn of its own",
			);
			return entries.filter(({ kind }) => kind === "pi.tool-result").map(textOf);
		});

	/** The card on the captain's deck: waits for it. */
	const card = () =>
		asCaptain(async (ctx) => {
			const inbox = await ctx.get(RequestInbox, {});
			const watching = await inbox.revision.watch(ctx);
			try {
				for (;;) {
					const revision = inbox.revision.value;
					const [row] = (await inbox.actionablePage({ limit: 10 }, ctx)).rows;
					if (row !== undefined) return row.request;
					await until(inbox.revision, (now) => now !== revision, within("the card", ctx));
				}
			} finally {
				await watching.stop();
			}
		});
	const request = <T>(id: RequestId, fn: (held: Reference<typeof Request>, ctx: Ctx<PiRoamPrincipal>) => Promise<T>) =>
		asCaptain(async (ctx) => fn(await ctx.get(Request, { request: id }), ctx));

	const DECISION: JsonObject & { actions: JsonObject[] } = {
		title: "Merge WEB-1?",
		actions: [
			{ id: "merge", label: "Merge into main", default: true },
			{ id: "discard", label: "Delete the branch", danger: true },
		],
	};
	const PLAN = callAnswer("codemode", {
		code:
			'const { task, key } = await tools.aviral__infinitary__task__create({ title: "Fix login", project: "web", priority: "urgent" }); ' +
			'await tools.aviral__infinitary__task__update({ task, status: "queued" }); ' +
			'const all = await tools.aviral__infinitary__task__list({ project: "WEB", status: "queued" }); ' +
			'const none = await tools.aviral__infinitary__task__list({ status: "done" }); ' +
			"return { key, all: all.tasks.map((row) => [row.key, row.title, row.status]), none: none.tasks };",
	});

	it("makes, changes and lists tasks, and a card about one takes its priority unless given", async () => {
		const session = await sessionWith([
			PLAN,
			callAnswer("infinitary_emit_card", { ...DECISION, task: "web-1" }),
			callAnswer("infinitary_emit_card", { ...DECISION, task: "WEB-1", priority: "low" }),
		]);
		await send(session);
		const asked: unknown[] = [];
		for (const action of ["merge", "discard"]) {
			const id = await card();
			await request(id, async (held, ctx) => {
				asked.push((await held.read!({}, ctx)).input);
				await held.answer!({ answer: { action } }, ctx);
			});
		}
		assert.deepEqual(asked, [
			{ ...DECISION, task: "WEB-1", priority: "urgent" },
			{ ...DECISION, task: "WEB-1", priority: "low" },
		]);
		const [planned, first, second] = await results(session);
		assert.deepEqual(JSON.parse(planned!.slice(planned!.indexOf("{"))), {
			key: "WEB-1",
			all: [["WEB-1", "Fix login", "queued"]],
			none: [],
		});
		assert.equal(JSON.parse(first!).action, "merge");
		assert.equal(JSON.parse(second!).action, "discard");
	});

	it("parks a decision until the captain answers, also across a restart", async () => {
		const session = await sessionWith([callAnswer("infinitary_emit_card", DECISION)]);
		await send(session);
		const id = await card();
		t = await t.restart(context);
		await request(id, (held, ctx) => held.answer!({ answer: { action: "merge", reply: "Go" } }, ctx));
		const [answer] = await results(session);
		assert.deepEqual(JSON.parse(answer!), { request: id, status: "resolved", action: "merge", reply: "Go" });
	});

	it("keeps separate requests for two calls in one model turn", async () => {
		const session = await sessionWith([
			callsAnswer(
				["First", "Second"].map((title) => ({ tool: "infinitary_emit_card", args: { ...DECISION, title } })),
			),
		]);
		await send(session);
		const ids = new Set<RequestId>();
		for (let i = 0; i < 2; i++) {
			const id = await card();
			ids.add(id);
			await request(id, (held, ctx) => held.decline!({}, ctx));
		}
		assert.equal(ids.size, 2);
		assert.deepEqual(new Set((await results(session)).map((text) => JSON.parse(text).request)), ids);
	});

	it("answers a decline as no choice", async () => {
		const session = await sessionWith([callAnswer("infinitary_emit_card", DECISION)]);
		await send(session);
		const id = await card();
		await request(id, (held, ctx) => held.decline!({}, ctx));
		assert.deepEqual(JSON.parse((await results(session))[0]!), { request: id, status: "declined" });
	});

	it("raises a note without waiting, and no card with one action", async () => {
		const session = await sessionWith([
			callAnswer("infinitary_emit_card", { title: "WEB-1 is live" }),
			callAnswer("infinitary_emit_card", { ...DECISION, actions: DECISION.actions.slice(0, 1) }),
		]);
		await send(session);
		const [note, refused] = await results(session);
		assert.deepEqual(JSON.parse(note!), { request: await card(), status: "open" });
		assert.match(refused!, /2 or 3 actions/);
	});

	const HELPER = join(homedir(), ".config", "pi", "worktree.mjs");
	it("sends a crewmate into a worktree of its own, then lands its branch", { skip: !existsSync(HELPER) }, async () => {
		// The helper puts worktrees under the home folder: this one's is temporary, for the session's worker too.
		const home = realpathSync(mkdtempSync(join(tmpdir(), "infinitary-home-")));
		const before = process.env.HOME;
		const helper = realpathSync(HELPER);
		try {
			mkdirSync(join(home, ".config", "pi"), { recursive: true });
			symlinkSync(helper, join(home, ".config", "pi", "worktree.mjs"));
			process.env.HOME = home;
			const repo = join(home, "site");
			const git = (cwd: string, ...args: string[]) =>
				execFileSync("git", args, { cwd, encoding: "utf8", stdio: "pipe" }).trim();
			mkdirSync(repo);
			git(repo, "init", "-b", "main");
			git(repo, "config", "user.name", "Test");
			git(repo, "config", "user.email", "test@example.com");
			git(repo, "commit", "--allow-empty", "-m", "start");
			const { project, task } = await t.host.root(async (ctx) => {
				const things = await ctx.get(Things, {});
				const by = { kind: "person", person: captain.person } as const;
				const folder = ids.folder(repo);
				const at = await makeWorkspace(
					things,
					Project,
					{ workspace: pi, name: "Site", input: { folder }, by },
					ctx,
				);
				const input = { project: "WEB", goal: "Login works", repo };
				const made = await makeThing(
					things,
					TaskKind,
					{ workspace: at.workspace, name: "Fix login", input, by },
					ctx,
				);
				return { project: at.workspace, task: made.thing };
			}, context);

			const session = await sessionWith(
				[
					callAnswer("infinitary_dispatch", { task, tools: ["read"] }),
					callAnswer("infinitary_dispatch", { task, model: "missing" }),
					callAnswer("infinitary_dispatch", { task }),
					callAnswer("infinitary_dispatch", { task }),
				],
				project,
			);
			await send(session);
			const [missing, unavailable, sent, duplicate] = await results(session);
			assert.match(missing!, /crew brief requires/);
			assert.match(unavailable!, /not available/);
			assert.match(duplicate!, /steer|still working/);
			const copy = join(home, ".local", "share", "rex", "worktrees", "site", "task-web-1-fix-login");
			const { tools, ...rest } = JSON.parse(sent!);
			assert.deepEqual(rest, {
				task,
				key: "WEB-1",
				branch: "task/web-1-fix-login",
				worktree: copy,
				crew: "crew-web-1",
			});
			for (const tool of CREW_TOOLS) assert.ok(tools.includes(tool), `the crewmate has ${tool}`);
			assert.equal(git(copy, "branch", "--show-current"), rest.branch);

			writeFileSync(join(copy, "login.ts"), "export {};\n");
			const land = callAnswer("infinitary_land", { task });
			const decision = callAnswer("infinitary_emit_card", { ...DECISION, task });
			const early = await sessionWith([land, decision, land], project);
			await send(early);
			const answerMerge = async () => {
				const id = await card();
				await asCaptain(async (ctx) => {
					const held = withTicks(await ctx.get(TaskKind.contract, { workspace: project, thing: task }), "read")!;
					await until(held.card, (value) => value === id, within("the open card on the task", ctx));
					assert.equal(held.status.value, "waiting");
					assert.equal(held.model.value, "faux-1");
				});
				await request(id, async (held, ctx) => {
					const input = (await held.read!({}, ctx)).input;
					assert.match(JSON.stringify(input), new RegExp(git(copy, "rev-parse", "HEAD")));
					await held.answer!({ answer: { action: "merge" } }, ctx);
				});
			};
			await answerMerge();
			const [denied, , dirty] = await results(early);
			assert.match(denied!, /Merge choice/);
			assert.match(dirty!, /working copy .* has uncommitted changes/);
			git(copy, "add", ".");
			git(copy, "commit", "-m", "fix login");
			// A real restricted crewmate raises the card; only the main conversation lands it.
			const provider = await testModelProvider(
				t,
				{
					workspace: project,
					by: captain,
					name: "Review crew",
					script: [
						callAnswer("codemode", {
							code: `const {tasks}=await tools.aviral__infinitary__task__list({}); await tools.aviral__infinitary__task__update({task:tasks[0].task,status:"idle"});`,
						}),
						callAnswer("infinitary_crew_status", {}),
						decision,
						"Reviewed",
					],
				},
				context,
			);
			const review = callAnswer("codemode", {
				code: `return await tools.pi__subagents__tools__spawn(${JSON.stringify({ name: "review", task: "Review", location: { folder: copy }, tools: CREW_TOOLS, model: { provider, model: "faux-1", thinking: "off" }, wait: true })});`,
			});
			const state = callAnswer("codemode", {
				code: "return (await tools.aviral__infinitary__task__list({})).tasks[0].status",
			});
			const landing = await sessionWith([land, review, state, land], project);
			await send(landing);
			await answerMerge();
			const [noApproval, report, afterReview, landed] = await results(landing);
			assert.match(afterReview!, /idle/);
			assert.match(report!, /Reviewed/);
			assert.match(noApproval!, /Merge choice/);
			assert.equal(JSON.parse(landed!).into, "main");
			assert.equal(git(repo, "log", "-1", "--format=%s"), "Merge WEB-1: Fix login");
			assert.ok(existsSync(join(repo, "login.ts")));
			const status = await asCaptain(async (ctx) => {
				const held = await ctx.get(TaskKind.contract, { workspace: project, thing: task });
				assert.equal(withTicks(held, "read")!.card.value, "");
				return withTicks(held, "read")!.status.value;
			});
			assert.equal(status, "done");
		} finally {
			process.env.HOME = before;
			rmSync(home, { recursive: true, force: true });
		}
	});
});
