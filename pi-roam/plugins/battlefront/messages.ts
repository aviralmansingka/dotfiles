// The plugin's texts people read: its ticks' labels, its kind's and view's titles, its button.

import { battlefrontPlugin } from "./plugin.ts";

export const messages = battlefrontPlugin.messages({
	en: {
		kindTitle: "Counter",
		view: "Count",
		tickRead: "Read",
		tickWrite: "Count",
		increment: "+1",
	},
	de: {
		kindTitle: "Zähler",
		view: "Stand",
		tickRead: "Lesen",
		tickWrite: "Zählen",
		increment: "+1",
	},
});
