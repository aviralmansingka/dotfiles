import assert from "node:assert/strict";
import { afterEach, beforeEach, it } from "node:test";
import { fileURLToPath } from "node:url";
import { BACKGROUND_CONTEXT as context, sessionOf, until } from "@earendil-works/pi-roam/v1";
import { raiseAsServer, Things } from "@earendil-works/pi-roam/v1/server";
import { ids, type KindServer, kindServer, refused, within } from "@earendil-works/pi-roam/v1/testing";
import { Card, TaskKind } from "../contract.ts";
import { infinitaryPlugin } from "../plugin.ts";
import server from "../server.ts";
import { TaskStore } from "../store.ts";

const ROOT = fileURLToPath(new URL("../", import.meta.url));

let k: KindServer<typeof TaskKind>;
beforeEach(async () => {
	k = await kindServer({ name: infinitaryPlugin.name, root: ROOT, server }, TaskKind, context);
});
afterEach(() => k.close());

it("numbers tasks independently by uppercase project and starts each task in the backlog", async () => {
	const ann = await k.person("Ann");
	for (const [project, key] of [
		["WEB", "WEB-1"],
		["web", "WEB-2"],
		["APP", "APP-1"],
	] as const) {
		const task = await k.thingIn(k.pi, key, { project });
		await k.holding(ann, k.pi, task, async (ref) => {
			assert.equal(ref.key!.value, key);
			assert.equal(ref.project!.value, project.toUpperCase());
			assert.equal(ref.status!.value, "backlog");
			assert.equal(ref.priority!.value, "normal");
			assert.equal(ref.rigor!.value, "standard");
		});
	}
});

it("allocates unique keys when two tasks arrive together", async () => {
	const ann = await k.person("Ann");
	const tasks = await Promise.all(["First", "Second"].map((name) => k.thingIn(k.pi, name, { project: "W2" })));
	const keys = await Promise.all(tasks.map((task) => k.holding(ann, k.pi, task, async (ref) => ref.key!.value)));
	assert.deepEqual(keys.sort(), ["W2-1", "W2-2"]);
});

it("lets a Participant change only named fields, even in concurrent updates", async () => {
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", {
		project: "WEB",
		goal: "Deploy",
		priority: "high",
		rigor: "careful",
		parent: "APP-1",
		repo: "/repo",
	});
	await k.role(k.pi, task, { kind: "person", person: ann.person }, "participant");
	await k.holding(ann, k.pi, task, async (ref, ctx) => {
		await Promise.all([
			ref.update!({ status: "working", branch: "ship", worktree: "/ship" }, ctx),
			ref.update!({ crew: "Leo", model: "fast", card: "42" }, ctx),
		]);
		await until(ref.status!, (s) => s === "working", within("status", ctx));
		await until(ref.crew!, (s) => s === "Leo", within("crew", ctx));
		assert.equal(ref.key!.value, "WEB-1");
		assert.equal(ref.goal!.value, "Deploy");
		assert.equal(ref.priority!.value, "high");
		assert.equal(ref.rigor!.value, "careful");
		assert.equal(ref.parent!.value, "APP-1");
		assert.equal(ref.repo!.value, "/repo");
		assert.equal(ref.branch!.value, "ship");
		assert.equal(ref.worktree!.value, "/ship");
		assert.equal(ref.model!.value, "fast");
		assert.equal(ref.card!.value, "42");
	});
});

it("lets a Viewer read the task but not update it", async () => {
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", { project: "WEB" });
	await k.role(k.pi, task, { kind: "person", person: ann.person }, "viewer");
	await k.holding(ann, k.pi, task, async (ref) => {
		assert.equal(ref.key!.value, "WEB-1");
		assert.equal(ref.update, undefined);
	});
});

it("refuses an invalid project, priority or rigor before allocating a key", async () => {
	await refused(k.thingIn(k.pi, "Ship", { project: "" }), "invalid");
	for (const project of ["A", "A-B", "ß"]) {
		await refused(k.thingIn(k.pi, "Ship", { project }), "invalid", "invalidProject");
	}
	await refused(k.thingIn(k.pi, "Ship", { project: "WEB", priority: "first" }), "invalid", "invalidPriority");
	await refused(k.thingIn(k.pi, "Ship", { project: "WEB", rigor: "full" }), "invalid", "invalidRigor");
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", { project: "WEB" });
	await k.holding(ann, k.pi, task, async (ref) => assert.equal(ref.key!.value, "WEB-1"));
});

it("refuses invalid updates without writing any fields", async () => {
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", { project: "WEB" });
	await k.holding(ann, k.pi, task, async (ref, ctx) => {
		await refused(ref.update!({ status: "unknown", goal: "Overwrite" }, ctx), "invalid", "invalidStatus");
		await refused(ref.update!({ priority: "top" }, ctx), "invalid", "invalidPriority");
		await refused(ref.update!({ rigor: "strict" }, ctx), "invalid", "invalidRigor");
		assert.equal(ref.status!.value, "backlog");
		assert.equal(ref.goal!.value, "");
	});
});

it("clears a deleted task without reusing its key", async (t) => {
	const task = await k.thingIn(k.pi, "Old", { project: "WEB" });
	const store = await k.host.get(TaskStore, {}, context);
	await k.things.remove({ workspace: k.pi, thing: task }, context);
	await t.waitFor(async () => assert.deepEqual((await store.rows.one.page({ task }, 1, context)).items, []));
	await store.clear({ task }, context);
	const next = await k.thingIn(k.pi, "New", { project: "WEB" });
	assert.equal((await store.rows.one.page({ task: next }, 1, context)).items[0]?.key, "WEB-2");
});

it("registers Card so the server can raise a decision for an agent", async () => {
	const workspace = await k.workspace(ids.session("s1"));
	await k.person("Ann", workspace);
	const things = await k.host.get(Things, {}, context);
	const receipt = await raiseAsServer(
		things,
		Card,
		{
			workspace,
			by: { kind: "agent", session: sessionOf(workspace) },
			input: {
				title: "Deploy?",
				actions: [
					{ id: "ship", label: "Deploy", default: true },
					{ id: "stop", label: "Stop", default: false },
				],
			},
			why: "Review",
		},
		context,
	);
	assert.equal(receipt.status, "open");
});

it("refuses a reply alone or an action that was not offered", () => {
	const input = {
		title: "Deploy?",
		actions: [
			{ id: "ship", label: "Deploy", default: true },
			{ id: "stop", label: "Stop", default: false },
		],
	};
	assert.throws(() => Card.ruleFor({ ...input, actions: input.actions.slice(0, 1) }), /2 or 3/);
	assert.throws(() => Card.validateAnswer(input, { reply: "merge" }), /Choose one/);
	assert.throws(() => Card.validateAnswer(input, { action: "merge" }), /Choose one/);
	Card.validateAnswer(input, { action: "ship" });
});

it("lets only one simultaneous dispatch claim a task", async () => {
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", { project: "WEB" });
	await k.holding(ann, k.pi, task, async (ref, ctx) => {
		const claims = await Promise.allSettled(
			["crew-a", "crew-b"].map((crew) => ref.update!({ crew, worktree: "/copy", status: "working" }, ctx)),
		);
		assert.equal(claims.filter((result) => result.status === "fulfilled").length, 1);
	});
});

it("keeps the first decision link when a task gets two decisions", async () => {
	const ann = await k.person("Ann");
	const task = await k.thingIn(k.pi, "Ship", { project: "WEB" });
	await k.holding(ann, k.pi, task, async (ref, ctx) => {
		await ref.update!({ card: "a", status: "waiting" }, ctx);
		await refused(ref.update!({ card: "b", status: "waiting" }, ctx), "invalid", "openDecision");
		assert.equal(ref.card!.value, "a");
	});
});
