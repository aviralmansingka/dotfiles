// The deck's tile on Home: it opens the cards.
import { homePath, useMessages } from "@earendil-works/pi-roam/v1/web";
import type { HomeTileProps, PixelGlyph } from "@earendil-works/pi-roam/v1/web/home";
import { useLayoutEffect } from "react";
import { DeckApp } from "./contract.ts";
import { webMessages } from "./web-messages.ts";

/** A stack of cards on the brand's pixel grid: each cell its row, column and color. */
const STACK: PixelGlyph = {
	columns: 5,
	cells: [
		[0, 2, "blue"],
		[0, 3, "blue"],
		[0, 4, "blue"],
		[1, 4, "blue"],
		[2, 0, "coral"],
		[2, 1, "coral"],
		[2, 2, "coral"],
		[2, 4, "blue"],
		[3, 0, "coral"],
		[3, 1, "coral"],
		[3, 2, "coral"],
		[4, 0, "coral"],
		[4, 1, "coral"],
		[4, 2, "coral"],
	],
};

/** Tells Home the tile before the page paints, and draws nothing itself. */
export function DeckTile({ onTile }: HomeTileProps) {
	const { t } = useMessages(webMessages);
	const title = t("deck");
	useLayoutEffect(() => {
		onTile({ title, glyph: STACK, path: homePath([], DeckApp) });
	}, [onTile, title]);
	return null;
}
