// Infinitary's page in a real browser on a real Pi: a task's page; the card's body drawn without what could run; the
// deck with nothing in it, through its cards (order, next, put aside, list), and an answer that reaches the request;
// the rail's row. Needs Chrome or Chromium (`CHROMIUM_BIN` names one it doesn't find by itself).
import assert from "node:assert/strict";
import { it } from "node:test";
import { componentPage } from "@earendil-works/pi-roam/v1/testing/component";
import { homePath, PageView, usePageView } from "@earendil-works/pi-roam/v1/web";
import type { RailModel } from "@earendil-works/pi-roam/v1/web/coding";
import { waitFor } from "@testing-library/dom";
import { CardBody, CardForm } from "../card-form.tsx";
import { type CardInput, DeckApp, TaskKind, TaskView } from "../contract.ts";
import { reseat } from "../deck-data.ts";
import { CARDS_SECTION } from "../rail.tsx";
import { bringCards, outcomeOf } from "./cards.node.ts";

const MERGE: CardInput = {
	title: "Merge the login fix?",
	task: "WEB-2",
	body: "<p>All <strong>12 tests</strong> pass.</p>",
	actions: [
		{ id: "merge", label: "Merge", detail: "Squash onto main", default: true },
		{ id: "drop", label: "Throw away", danger: true },
	],
};
const NOTE: CardInput = { title: "The audit is done", task: "WEB-1" };
const OUTAGE: CardInput = { title: "Roll back now?", task: "OPS-1", priority: "urgent" };

const deckAddress = homePath([], DeckApp);

/** The title of the card that shows. */
const top = () => document.querySelector("[data-infinitary-top]")?.getAttribute("aria-label");

/** The deck of a participant with `cards` waiting, drawn at its address as the page draws an app. */
async function deckWith(cards: readonly CardInput[]) {
	let requests: Awaited<ReturnType<typeof bringCards>> = [];
	const page = await componentPage({
		as: "participant",
		address: async ({ team, person }) => {
			requests = await bringCards(team, person, cards);
			return deckAddress;
		},
	});
	page.render(<Shown />);
	await page.screen.findByRole("heading", { name: "Cards" });
	return { page, requests };
}

/** What the page's address shows. */
function Shown() {
	return <PageView current page={usePageView()} />;
}

it("shows a task, with a dash for what it doesn't have", async () => {
	const page = await componentPage({ as: "participant" });
	const task = await page.make(TaskKind, { input: { project: "WEB", goal: "Fix the login", priority: "high" } });
	page.show(task, TaskView);
	await page.screen.findByText("Fix the login");
	await page.screen.findByRole("heading", { name: /^WEB-\d+$/ });
	await page.screen.findByText("High");
	assert.ok(page.screen.getAllByText("—").length > 0);
});

it("draws a card's evidence, and nothing in it that runs or calls out", async () => {
	const page = await componentPage({});
	page.render(
		<CardBody
			html={`<h2>Result</h2><table> <tr> <td colspan="2">12 passed</td> </tr> </table>
				<script>window.ran = 1</script><img src="https://example.com/x.png" alt="shot" onerror="window.ran = 1">
				<a href="javascript:window.ran = 1">bad</a> <a href="https://example.com">good</a>
				<iframe srcdoc="x"></iframe><custom-tag onclick="window.ran = 1">kept</custom-tag>`}
		/>,
	);
	await page.screen.findByText("12 passed");
	const body = document.querySelector("[data-infinitary-body]");
	assert.equal(body?.querySelectorAll("script, iframe, custom-tag, [onerror], [onclick], [src]").length, 0);
	assert.equal(page.screen.getByText("bad").getAttribute("href"), null);
	assert.equal(page.screen.getByText("good").getAttribute("href"), "https://example.com");
	assert.match(body?.textContent ?? "", /kept/);
});

it("is one line that opens the whole card where it is compact, and offers no action once settled", async () => {
	const page = await componentPage({});
	let opened = 0;
	const card = (compact: boolean, settled?: string) => (
		<CardForm
			canAnswer={settled === undefined}
			card="1"
			compact={compact}
			failed={false}
			input={MERGE}
			onAnswer={() => {}}
			onDecline={() => {}}
			openSheet={() => opened++}
			pending={false}
			settled={settled}
		/>
	);
	page.render(card(true));
	await page.user.click(await page.screen.findByRole("button", { name: "WEB-2 · Merge the login fix?" }));
	assert.equal(opened, 1);
	page.render(card(false, "You picked: Merge"));
	await page.screen.findByText("You picked: Merge");
	assert.equal(page.screen.queryAllByRole("button").length, 0);
});

it("keeps the card that shows while others come, and moves on when it goes", () => {
	// Casts: the function only compares the ids.
	const ids = (...names: string[]) => names as unknown as Parameters<typeof reseat>[1];
	const [a, b, c, d] = ids("a", "b", "c", "d");
	const first = reseat({ current: undefined, order: [] }, ids("a", "b", "c"));
	assert.equal(first.current, a);
	const second = { ...first, current: b };
	assert.equal(reseat(second, ids("a", "b", "c")), second);
	assert.equal(reseat(second, ids("d", "a", "b", "c")).current, b, "a more urgent one came");
	assert.equal(reseat(second, ids("d", "a", "c")).current, c, "the next one, not the first");
	assert.equal(reseat({ ...first, current: c }, ids("d", "a", "b")).current, d, "none after it: the first");
	assert.equal(reseat(second, []).current, undefined);
});

it("says all clear with no cards", async () => {
	const { page } = await deckWith([]);
	await page.screen.findByText("All clear");
});

it("shows the most urgent card first, then the oldest, and goes through them", async () => {
	const { page } = await deckWith([NOTE, MERGE, OUTAGE]);
	await waitFor(() => assert.equal(top(), OUTAGE.title));
	await page.screen.findByText("1 of 3");
	await page.loaded(); // the card's form moves the buttons below it
	await page.user.click(page.screen.getByRole("button", { name: "Next" }));
	assert.equal(top(), NOTE.title);
	await page.loaded();
	await page.user.click(page.screen.getByRole("button", { name: "Put aside" }));
	await page.screen.findByText("1 put aside");
	assert.equal(top(), MERGE.title);
	await page.screen.findByText("2 of 2");
	await page.user.click(page.screen.getByRole("button", { name: "List" }));
	await waitFor(() => assert.equal(document.querySelectorAll("[data-infinitary-row]").length, 3));
	assert.deepEqual(
		Array.from(document.querySelectorAll("[data-infinitary-key]"), (key) => key.textContent),
		["OPS-1", "WEB-1", "WEB-2"],
	);
	await page.user.click(page.screen.getByText(NOTE.title));
	await waitFor(() => assert.equal(top(), NOTE.title));
	await page.screen.findByText("2 of 3");
	await page.loaded();
});

it("sends the action with the reply, and shows the next card", async () => {
	const { page, requests } = await deckWith([MERGE, NOTE]);
	const merge = await page.screen.findByRole("button", { name: "Merge" });
	await page.user.type(page.screen.getByRole("textbox", { name: "Reply" }), "ship it");
	await page.user.click(merge);
	await waitFor(() => assert.equal(top(), NOTE.title));
	const settled = await outcomeOf(requests[0]!);
	assert.equal(settled.kind, "resolved");
	assert.deepEqual(settled.result, { action: "merge", reply: "ship it" });
	const ok = await page.screen.findByRole("button", { name: "Got it" });
	assert.equal(page.screen.queryByRole("textbox"), null);
	assert.equal(page.screen.queryByRole("button", { name: "Decline" }), null);
	await page.user.click(ok);
	await page.screen.findByText("All clear");
	assert.deepEqual((await outcomeOf(requests[1]!)).result, { action: "ok" });
});

it("counts the cards in the rail, with a link to them", async () => {
	const page = await componentPage({ as: "participant" });
	await bringCards(page.team, page.person, [MERGE, NOTE]);
	// Cast: the section reads nothing of the rail.
	page.render(<CARDS_SECTION.component model={{} as RailModel} root={page.pi} />);
	const link = await page.screen.findByRole("link", { name: "Cards · 2" });
	assert.equal(link.getAttribute("href"), deckAddress);
});

it("declines without sending typed text as an action", async () => {
	const { page, requests } = await deckWith([MERGE]);
	await page.user.type(await page.screen.findByRole("textbox"), "merge");
	assert.equal((await outcomeOf(requests[0]!)).kind, "open");
	await page.user.click(page.screen.getByRole("button", { name: "Decline" }));
	await page.screen.findByText("All clear");
	const outcome = await outcomeOf(requests[0]!);
	assert.equal(outcome.kind, "declined");
	assert.ok(!("why" in outcome));
});
