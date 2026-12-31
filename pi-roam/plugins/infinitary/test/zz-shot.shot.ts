import { it } from "node:test";
import { fileURLToPath } from "node:url";
import { BACKGROUND_CONTEXT as context, sessionOf } from "@earendil-works/pi-roam/v1";
import { makeThing, makeWorkspace, Things } from "@earendil-works/pi-roam/v1/server";
import { SessionWorkspace } from "@earendil-works/pi-roam/v1/sessions";
import { agentAsks, DESKTOP, PHONE, openPage, owner } from "@earendil-works/pi-roam/v1/testing";
import { Card, TaskKind } from "../contract.ts";
it("shot", async () => {
	for (const [name, viewport, colorScheme] of [["d", DESKTOP, "light"], ["p", PHONE, "dark"]] as const) {
	const p = await openPage({ plugins: [fileURLToPath(new URL("../", import.meta.url))], as: owner, viewport, colorScheme, ownServer: "shots", allowWarnings: "shots" }, context);
	const { host } = p.server;
	const by = { kind: "person", person: p.as.person } as const;
	const ids = await host.root(async (ctx) => {
		const things = await ctx.get(Things, {});
		const pi = await things.pi({}, ctx);
		const made = await makeWorkspace(things, SessionWorkspace, { workspace: pi, name: "First mate", input: {}, by }, ctx);
		const task = await makeThing(things, TaskKind, { workspace: pi, name: "Fix login", input: { project: "WEB", goal: "Fix the login redirect.\nThe page returns to /home.", priority: "high", repo: "/Users/a/web" }, by }, ctx);
		return { pi, session: sessionOf(made.workspace), task: task.thing };
	}, context);
	const cards = [
		{ title: "Merge the login redirect fix into main?", task: "WEB-12", priority: "high", body: "<p>The redirect now keeps the path. <strong>42 tests pass.</strong></p><h2>What changed</h2><ul><li><code>auth/redirect.ts</code> reads the path</li><li>One new test</li></ul><table><thead><tr><th>Check</th><th>Result</th></tr></thead><tbody><tr><td>Unit</td><td>42 of 42</td></tr><tr><td>Types</td><td>Clean</td></tr></tbody></table><pre><code>npm test\n# pass 42</code></pre>", actions: [{ id: "merge", label: "Merge", detail: "Squash onto main and close the task.", default: true }, { id: "change", label: "Ask for changes", declines: true }, { id: "drop", label: "Throw away", danger: true, detail: "Deletes the branch." }] },
		{ title: "The dependency audit is done", task: "OPS-3", body: "No known issues." },
	];
	for (const input of cards) await agentAsks(host, ids.session, Card, { input, why: "" }, context);
	const shot = async (path: string, wait: string, file: string) => {
		await p.open(path);
		await p.browser.wait(`document.querySelector('${wait}') !== null`);
		await new Promise((r) => setTimeout(r, 700));
		await p.browser.screenshot(`/tmp/deckshot-${name}-${file}.png`);
	};
	await shot("/?app=aviral.infinitary.deck", "[data-infinitary-card]", "stack");
	await shot("/-/~list?app=aviral.infinitary.deck", "[data-infinitary-row]", "list");
	await shot(`/w/${ids.pi}/t/${ids.task}?view=aviral.infinitary.task`, "body", "task");
	await shot("/", "body", "home");
	await shot("/?app=pi.coding.app", "body", "coding");
	console.log(p.browser.errors, p.server.errors);
	await p.close(context).catch((e) => console.log("close", String(e).slice(0, 300)));
	}
});
