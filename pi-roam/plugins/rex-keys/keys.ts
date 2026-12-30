export function dividerFor(active: Element | null, key: string) {
	const row = key === "ArrowLeft" || key === "ArrowRight";
	const selector = `[data-pane-divider][data-direction="${row ? "row" : "column"}"]`;
	let cell = active?.closest("[data-share]");
	while (cell) {
		const divider = [cell.nextElementSibling, cell.previousElementSibling].find((item) => item?.matches(selector));
		if (divider) return divider;
		cell = cell.parentElement?.closest("[data-share]");
	}
	return null;
}

export function paneHistory() {
	let current: Element | null = null;
	let previous: Element | null = null;
	return {
		remember(active: Element | null) {
			const body = active?.closest("[data-pane-body]");
			if (body && body !== current) {
				previous = current;
				current = body;
			}
		},
		previous() {
			if (!previous?.getClientRects().length) return null;
			return previous.closest("[data-pane-layout]") === current?.closest("[data-pane-layout]") ? previous : null;
		},
	};
}
