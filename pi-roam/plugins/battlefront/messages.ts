// The plugin's texts people read: the app's title, the Home tile, and the board's labels.

import { battlefrontPlugin } from "./plugin.ts";

export const messages = battlefrontPlugin.messages({
	en: {
		app: "Battlefront",
		tile: "Battlefront",
		loading: "Loading the board…",
		refresh: "Refresh",
		empty: "No missions here.",
		done: "Done",
	},
});
