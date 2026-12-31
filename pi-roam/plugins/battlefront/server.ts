// The board on the server: `GET /x/aviral.battlefront/board` reads the mission bus by running the mission CLI's
// `mission list --json` on this machine and answers the cards the app draws. The bus stays the ledger; nothing here
// writes to it.
import { execFile } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { contribute, defineFacet } from "@earendil-works/pi-roam/v1";
import { Http, type HttpResponse } from "@earendil-works/pi-roam/v1/server";
import { boardOf } from "./board.ts";
import { BOARD_PATH } from "./contract.ts";
import { battlefrontPlugin } from "./plugin.ts";

const run = promisify(execFile);

/** How long one CLI answer is kept, so a page poll and a person share one run. */
const CACHE_MS = 2500;

async function missionList(): Promise<unknown> {
	const binary = process.env.MISSION_BIN ?? "mission";
	const args = ["list", "--json"];
	try {
		const { stdout } = await run(binary, args, {
			env: process.env,
			timeout: 20_000,
			maxBuffer: 64 * 1024 * 1024,
			cwd: join(homedir(), "dotfiles"),
		});
		return JSON.parse(stdout);
	} catch (error) {
		const code = (error as { code?: unknown }).code;
		if (code !== "ENOENT") throw error;
		const fallback = join(homedir(), ".local", "bin", "mission");
		const { stdout } = await run(fallback, args, {
			env: process.env,
			timeout: 20_000,
			maxBuffer: 64 * 1024 * 1024,
			cwd: join(homedir(), "dotfiles"),
		});
		return JSON.parse(stdout);
	}
}

export default defineFacet((host) => {
	contribute(host, battlefrontPlugin.id("board"), (self) => {
		let cached: { at: number; value: unknown } | undefined;
		let waiting: Promise<unknown> | undefined;
		const read = async (): Promise<unknown> => {
			const now = Date.now();
			if (cached !== undefined && now - cached.at < CACHE_MS) return cached.value;
			waiting ??= missionList()
				.then((value) => {
					cached = { at: Date.now(), value };
					return value;
				})
				.finally(() => {
					waiting = undefined;
				});
			return waiting;
		};
		self.contribute(Http, {
			routes: {
				[`GET ${BOARD_PATH}`]: {
					handler: async (): Promise<HttpResponse> => {
						try {
							const value = await read();
							const parsed = value as { ok?: unknown; error?: unknown };
							if (parsed.ok === false) {
								return { kind: "json", value: { ok: false, error: "mission list failed" }, status: 502 };
							}
							return {
								kind: "json",
								value: { ok: true, at: Date.now(), board: JSON.parse(JSON.stringify(boardOf(value))) },
							};
						} catch (error) {
							const message = error instanceof Error ? error.message : String(error);
							return { kind: "json", value: { ok: false, error: message }, status: 502 };
						}
					},
				},
			},
		});
	});
});
