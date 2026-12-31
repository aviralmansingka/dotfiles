// The agents' side of the plugin. Alone: names, card rules, dispatch rules, the crewmate's brief, and landing in a
// temporary repo. With an agent on a faux model (`testHarness`): the task tools, and a card whose call parks until the
// machine's owner settles it.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, afterEach, before, beforeEach, describe, it } from "node:test";
import { fileURLToPath } from "node:url";
import {
	type Ctx,
	BACKGROUND_CONTEXT as context,
	type PiRoamPrincipal,
	Request,
	RequestInbox,
	until,
} from "@earendil-works/pi-roam/v1";
import {
	owner,
	TEST_MODEL_PROVIDER,
	type TestHarness,
	type TestServer,
	testHarness,
	testServer,
	within,
} from "@earendil-works/pi-roam/v1/testing";
import { fauxAssistantMessage, fauxText, fauxToolCall } from "@earendil-works/pi-roam/v1/worker";
import type { TaskId } from "../contract.ts";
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
import { gitMerge, parseWorktree, primaryCheckout, slugify, worktreeTopic } from "../worktree.ts";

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
		assert.equal(worktreeTopic("WEB-12", "Fix login"), "task/web-12-fix-login");
		assert.equal(worktreeTopic("WEB-12", "fix/Login loop"), "fix/web-12-login-loop");
		assert.equal(worktreeTopic("WEB-12", "and/or $(rm -rf /)"), "task/web-12-and-or-rm-rf");
		assert.equal(worktreeTopic("WEB-12", "--cleanup"), "task/web-12-cleanup");
	});

	it("takes project keys of 2 to 6 letters or digits, in capitals", () => {
		assert.equal(projectKey(" web "), "WEB");
		for (const wrong of ["w", "toolong", "a-b", ""]) assert.throws(() => projectKey(wrong), /2 to 6/);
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
		assert.equal(cardActionsProblem([action("a"), action("b"), action("c")]), undefined);
		assert.match(cardActionsProblem([action("a")])!, /2 or 3/);
		assert.match(cardActionsProblem(["a", "b", "c", "d"].map((id) => action(id)))!, /2 or 3/);
	});

	it("have ids of their own, one default at most, and labels within 120 characters", () => {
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

	it("aborts a merge that conflicts, and leaves the repo as it was", async () => {
		commit("a.txt", "three\n");
		const head = git("rev-parse", "HEAD");
		await assert.rejects(land(), /does not merge into main[\s\S]*CONFLICT/);
		assert.equal(git("status", "--porcelain"), "");
		assert.equal(git("rev-parse", "HEAD"), head);
	});
});

describe("with an agent", () => {
	let t: TestServer;
	let h: TestHarness;
	before(async () => {
		t = await testServer({ plugins: [ROOT, TEST_MODEL_PROVIDER] }, context);
		h = await testHarness(t, { plugins: [ROOT] }, context);
	});
	after(async () => {
		try {
			await h?.close(context);
		} finally {
			await t?.close(context);
		}
	});

	const calling = (tool: string, args: object) => [
		fauxAssistantMessage([fauxToolCall(tool, args as never)], { stopReason: "toolUse" }),
		fauxAssistantMessage([fauxText("Done.")]),
	];
	const asOwner = async <T>(fn: (ctx: Ctx<PiRoamPrincipal>) => Promise<T>) =>
		(await t.client(await owner(t, context), context)).root(fn, context);

	/** The card on the owner's deck: waits for it. */
	const card = () =>
		asOwner(async (ctx) => {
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
	const last = () => h.results().at(-1)!;
	const DECISION = {
		title: "Merge WEB-1?",
		actions: [
			{ id: "merge", label: "Merge into main", default: true },
			{ id: "discard", label: "Delete the branch", danger: true },
		],
	};

	it("makes, changes and lists tasks from a script", async () => {
		h.respond(
			calling("codemode", {
				code:
					'const { task, key } = await tools.aviral__infinitary__task__create({ title: "Fix login", project: "web" }); ' +
					'await tools.aviral__infinitary__task__update({ task, status: "queued" }); ' +
					'const all = await tools.aviral__infinitary__task__list({ project: "WEB", status: "queued" }); ' +
					'const none = await tools.aviral__infinitary__task__list({ status: "done" }); ' +
					"return { key, all: all.tasks.map((row) => [row.key, row.title, row.status]), none: none.tasks };",
			}),
		);
		assert.equal((await h.ask("Plan it.", context)).status, "done");
		const { text } = last();
		assert.deepEqual(JSON.parse(text.slice(text.indexOf("{"))), {
			key: "WEB-1",
			all: [["WEB-1", "Fix login", "queued"]],
			none: [],
		});
		assert.match(h.sections().get("infinitary") ?? "", /first mate/);
	});

	it("parks a decision until the captain answers, also across a restart, and answers the choice", async () => {
		h.respond(calling("infinitary_emit_card", DECISION));
		const run = h.ask("Ask.", context).catch(() => undefined);
		const request = await card();
		await h.restart(context);
		await run;
		await asOwner(async (ctx) =>
			(await ctx.get(Request, { request })).answer!({ answer: { action: "merge", reply: "Go" } }, ctx),
		);
		const { durable } = await h.harness(context);
		const settled = await durable.conversation(1 as never, context);
		await settled!.waitForIdle(context);
		assert.equal(last().isError, false);
		assert.deepEqual(JSON.parse(last().text), { request, status: "resolved", action: "merge", reply: "Go" });
	});

	it("answers a decline as no choice", async () => {
		h.respond(calling("infinitary_emit_card", DECISION));
		const run = h.ask("Ask.", context);
		const request = await card();
		await asOwner(async (ctx) => (await ctx.get(Request, { request })).decline!({}, ctx));
		assert.equal((await run).status, "done");
		assert.deepEqual(JSON.parse(last().text), { request, status: "declined" });
	});

	it("raises a note without waiting, and no card with one action", async () => {
		h.respond(calling("infinitary_emit_card", { title: "WEB-1 is live" }));
		assert.equal((await h.ask("Tell.", context)).status, "done");
		assert.equal(JSON.parse(last().text).status, "open");
		h.respond(calling("infinitary_emit_card", { ...DECISION, actions: DECISION.actions.slice(0, 1) }));
		assert.equal((await h.ask("Ask.", context)).status, "done");
		assert.equal(last().isError, true);
		assert.match(last().text, /2 or 3 actions/);
	});
});
