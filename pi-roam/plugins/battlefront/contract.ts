// The plugin's names that more than one facet uses: the app and the board's HTTP route.
import { battlefrontPlugin } from "./plugin.ts";

/** The Battlefront app (`aviral.battlefront.app`): the missions kanban board. */
export const BattlefrontApp = battlefrontPlugin.app("app");

/** The board's JSON route (`/x/aviral.battlefront/board`). */
export const BOARD_PATH = battlefrontPlugin.route("board");
