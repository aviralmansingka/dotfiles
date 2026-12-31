// The counter kind (`aviral.battlefront.counter`): a number. Read sees it; Write adds one and includes Read. An Editor of a
// place may make one there. Data only: every facet imports it.
import { editor, int, method, participant, viewer } from "@earendil-works/pi-roam/v1";
import { messages } from "./messages.ts";
import { battlefrontPlugin } from "./plugin.ts";

/** A counter's one view (`aviral.battlefront.counter`). */
export const CounterView = battlefrontPlugin.view("counter");

/** A counter: its count and a method adding one. */
export const CounterKind = battlefrontPlugin.thing("counter", {
	version: 1,
	make: { atLeast: editor },
	state: { count: int() },
	methods: {
		/** Adds one to the count. */
		increment: method(),
	},
	ticks: {
		read: { label: messages.message("tickRead"), gives: ["count"], atLeast: viewer },
		write: { label: messages.message("tickWrite"), gives: ["read", "increment"], atLeast: participant },
	},
});
