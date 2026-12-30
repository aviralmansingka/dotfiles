import assert from "node:assert/strict";
import test from "node:test";
import { dividerFor, paneHistory } from "../keys.ts";

test("use the nearest divider on the correct axis", () => {
	const row = { matches: (selector) => selector === '[data-pane-divider][data-direction="row"]' };
	const column = { matches: (selector) => selector === '[data-pane-divider][data-direction="column"]' };
	const parentElement = { closest: () => ({ previousElementSibling: row }) };
	const pane = { closest: () => ({ nextElementSibling: column, parentElement }) };
	assert.equal(dividerFor(pane, "ArrowLeft"), row);
	assert.equal(dividerFor(pane, "ArrowDown"), column);
	assert.equal(dividerFor(null, "ArrowRight"), null);
});

test("focus toggles between visible panes in the same layout", () => {
	const history = paneHistory();
	const pane = (layout) => ({
		closest(selector) { return selector === "[data-pane-body]" ? this : layout; },
		getClientRects: () => [{}],
	});
	const first = pane(1);
	const second = pane(1);
	history.remember(first);
	history.remember(second);
	history.remember(second);
	assert.equal(history.previous(), first);
	history.remember(first);
	assert.equal(history.previous(), second);
	second.getClientRects = () => [];
	assert.equal(history.previous(), null);
	history.remember(pane(2));
	assert.equal(history.previous(), null);
});
