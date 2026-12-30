import { defineFacet, plugin, Translations } from "@earendil-works/pi-roam/v1";
import { type Command, command, pageHold, useCommand } from "@earendil-works/pi-roam/v1/web";
import { useEffect, useRef } from "react";
import { dividerFor, paneHistory } from "./keys.ts";

const rex = plugin("aviral.rex-keys");
const messages = rex.messages({
	en: {
		previous: "Focus the previous pane",
		left: "Move the pane divider left",
		right: "Move the pane divider right",
		up: "Move the pane divider up",
		down: "Move the pane divider down",
	},
	de: {
		previous: "Vorherigen Bereich fokussieren",
		left: "Trennlinie nach links verschieben",
		right: "Trennlinie nach rechts verschieben",
		up: "Trennlinie nach oben verschieben",
		down: "Trennlinie nach unten verschieben",
	},
});

const previous: Command = { id: rex.id("previous-pane"), title: messages.message("previous"), keys: ["ctrl+a ;"] };

function resizeCommand(direction: "left" | "right" | "up" | "down"): Command {
	return {
		id: rex.id(`resize-${direction}`),
		title: messages.message(direction),
		keys: [`ctrl+a shift+${direction}`],
	};
}

const left = resizeCommand("left");
const right = resizeCommand("right");
const up = resizeCommand("up");
const down = resizeCommand("down");

function resize(key: string) {
	const divider = dividerFor(document.activeElement, key);
	divider?.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
}

function RexKeys() {
	const history = useRef(paneHistory());
	useEffect(() => {
		const remember = () => history.current.remember(document.activeElement);
		remember();
		window.addEventListener("focusin", remember);
		return () => window.removeEventListener("focusin", remember);
	}, []);
	useCommand(previous, () => {
		history.current.previous()?.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
	});
	useCommand(left, () => resize("ArrowLeft"));
	useCommand(right, () => resize("ArrowRight"));
	useCommand(up, () => resize("ArrowUp"));
	useCommand(down, () => resize("ArrowDown"));
	return null;
}

export default defineFacet((_host, self) => {
	self.contribute(Translations, messages.translations);
	for (const action of [previous, left, right, up, down]) command(self, action);
	pageHold(self, RexKeys);
});
