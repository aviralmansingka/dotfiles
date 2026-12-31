import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { boardOf, laneOf } from "../board.ts";

describe("the battlefront board", () => {
	it("puts each mission in the lane of the Go missionboard", () => {
		assert.equal(laneOf({ status: "succeeded" }), "done");
		assert.equal(laneOf({ status: "canceled" }), "done");
		assert.equal(laneOf({ status: "failed" }), "call");
		assert.equal(laneOf({ status: "waiting" }), "call");
		assert.equal(laneOf({ status: "running" }), "running");
		assert.equal(laneOf({ status: "parked" }), "running");
		assert.equal(laneOf({ status: "merging" }), "running");
		assert.equal(laneOf({ status: "stopped" }), "ready");
		assert.equal(laneOf({ status: "ready" }), "ready");
		assert.equal(laneOf({ status: "ready", pending_checkpoint: "C01" }), "call");
	});

	it("builds one card per record with steps, ticket and review", () => {
		const board = boardOf({
			ok: true,
			data: [
				{
					handle: "sandbox/harness-smoke",
					mission: {
						repo: "sandbox",
						title: "Smoke-test the trooper harnesses",
						goal: "Prove each harness runs.",
						steps: [
							{ id: "S01", title: "Probe each harness binary" },
							{ id: "S02", title: "Claim and heartbeat a step" },
						],
					},
					state: {
						status: "waiting",
						current_step: "S02",
						pending_checkpoint: "C01",
						steps: { S01: { status: "passed" }, S02: { status: "passed" } },
						ticket: { tracker: "github", id: "900", url: "https://github.com/acme/app/issues/900" },
					},
					pending_review: { id: "C01", question: "Do the beats look right?" },
					next_command: 'mission accept sandbox/harness-smoke C01 --note "ok"',
				},
				{ handle: "sandbox/idle", mission: { repo: "sandbox", title: "Idle" }, state: { status: "ready" } },
			],
		});
		assert.equal(board.cards.length, 2);
		const smoke = board.cards[0];
		assert.equal(smoke.lane, "call");
		assert.equal(smoke.passed, 2);
		assert.equal(smoke.total, 2);
		assert.equal(smoke.pendingReview?.question, "Do the beats look right?");
		assert.equal(smoke.ticket?.url, "https://github.com/acme/app/issues/900");
		assert.equal(board.cards[1].lane, "ready");
	});
});
