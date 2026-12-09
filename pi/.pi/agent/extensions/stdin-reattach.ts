import { closeSync, constants as fsConstants, fstatSync, openSync, readlinkSync } from "node:fs";
import { execFileSync } from "node:child_process";
import tty from "node:tty";
import { getSystemErrorName } from "node:util";
import { Text } from "@earendil-works/pi-tui";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const ARMED = Symbol.for("pi-extensions/stdin-reattach");
const EXIT_CODE = 129;
const OPEN_RETRY_MS = 50;
const OPEN_RETRY_TOTAL_MS = 3000;

export default function stdinReattach(pi: ExtensionAPI) {
	if (!process.stdin.isTTY) return;
	if ((globalThis as Record<symbol, unknown>)[ARMED]) return;
	(globalThis as Record<symbol, unknown>)[ARMED] = true;

	const ttyName = (): string | undefined => {
		try {
			const link = readlinkSync("/dev/fd/0");
			if (link.startsWith("/dev/")) return link;
		} catch {
		}
		try {
			const st = fstatSync(0);
			if (st.isCharacterDevice?.()) {
				const rdev = (st as unknown as { rdev: number }).rdev >>> 0;
				const major = rdev >>> 24;
				const minor = rdev & 0xffffff;
				if (major === 16) return `/dev/ttys${String(minor).padStart(3, "0")}`;
			}
		} catch {
		}
		try {
			const out = execFileSync("tty", [], { stdio: ["inherit", "pipe", "pipe"] })
				.toString()
				.trim();
			if (out.startsWith("/dev/")) return out;
		} catch {
		}
		return undefined;
	};
	let ttyPath: string | undefined = ttyName();

	let tuiRef: { requestRender: (force?: boolean) => void; terminal?: any } | undefined;
	let recovering = false;
	let generation = 0;
	const sizeRefreshers = new Set<() => void>();
	const refreshAllSizes = () => {
		for (const refresh of sizeRefreshers) {
			try {
				refresh();
			} catch {
			}
		}
	};
	let sigwinchArmed = false;
	let staleHandlerDropped = false;

	const note = (detail: Record<string, unknown>) => {
		try {
			pi.appendEntry?.("stdin_reattach", {
				pid: process.pid,
				timestamp: new Date().toISOString(),
				ttyPath,
				...detail,
			});
		} catch {
		}
	};

	const sleepMs = (ms: number) => {
		Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);
	};

	let lastOpenError: string | undefined;
	const openNewSlave = (flags: number): number | undefined => {
		if (!ttyPath) return undefined;
		const deadline = Date.now() + OPEN_RETRY_TOTAL_MS;
		for (;;) {
			try {
				const fd = openSync(ttyPath, flags);
				if (tty.isatty(fd)) return fd;
				closeSync(fd);
				lastOpenError = "opened path is not a tty";
				return undefined;
			} catch (err: any) {
				lastOpenError = String(err?.code ?? err?.message ?? err);
			}
			if (Date.now() >= deadline) return undefined;
			sleepMs(OPEN_RETRY_MS);
		}
	};

	const patchOutputStream = (stream: NodeJS.WriteStream, newFd: number) => {
		const target = new tty.WriteStream(newFd);
		const wrapped = stream as unknown as Record<string, unknown>;
		wrapped.write = (...args: unknown[]) =>
			(target as unknown as { write: (...a: unknown[]) => boolean }).write(...args);
		let columns = target.columns;
		let rows = target.rows;
		let lastSizeError: string | undefined;
		const refreshSize = () => {
			const handle = (target as unknown as { _handle?: { getWindowSize?: (ws: number[]) => number } })
				._handle;
			if (typeof handle?.getWindowSize !== "function") {
				reportSizeFailure("no tty handle");
				return;
			}
			const winSize = [columns, rows];
			const errno = handle.getWindowSize(winSize);
			if (errno !== 0) {
				let name = "winsize ioctl failed";
				if (typeof errno === "number") {
					const code = errno > 0 ? -errno : errno;
					if (code < 0) {
						try {
							name = getSystemErrorName(code);
						} catch {
							name = `errno ${code}`;
						}
					}
				}
				reportSizeFailure(name);
				return;
			}
			lastSizeError = undefined;
			if (winSize[0] === columns && winSize[1] === rows) return;
			columns = winSize[0];
			rows = winSize[1];
			stream.emit("resize");
		};
		function reportSizeFailure(err: string) {
			const message = `winsize read failed fd=${newFd} err=${err}`;
			if (message === lastSizeError) return;
			lastSizeError = message;
			try {
				process.stderr.write(`stdin-reattach: ${message} (keeping last known ${columns}x${rows})\n`);
			} catch {
			}
		}
		for (const dim of ["columns", "rows"] as const) {
			try {
				Object.defineProperty(stream, dim, {
					get: () => {
						refreshSize();
						return dim === "columns" ? columns : rows;
					},
					set: () => {},
					configurable: true,
				});
			} catch {
			}
		}
		sizeRefreshers.add(refreshSize);
		if (!sigwinchArmed) {
			sigwinchArmed = true;
			process.on("SIGWINCH", refreshAllSizes);
		}
		return target;
	};

	const attachReader = (gen: number) => {
		const fd = openNewSlave(fs_O_RDONLY | fs_O_NONBLOCK);
		if (fd === undefined) return undefined;
		const stream = new tty.ReadStream(fd);
		stream.setRawMode(true);
		stream.resume();
		stream.on("data", (data: Buffer) => {
			if (gen !== generation) return;
			const stdinBuffer = tuiRef?.terminal?.stdinBuffer;
			if (stdinBuffer) {
				stdinBuffer.process(data);
			} else {
				trace(`no stdinBuffer; ${data.length}B dropped`);
			}
		});
		stream.once("end", () => {
			if (gen === generation) recover("sever-again");
		});
		stream.once("close", () => {
			if (gen === generation) recover("sever-again");
		});
		return stream;
	};

	const recover = (trigger: string) => {
		if (recovering) return;
		recovering = true;
		const trace = (msg: string) => {
			try {
				process.stderr.write(`stdin-reattach: ${msg}\n`);
			} catch {
			}
		};
		try {
			trace(`trigger=${trigger} ttyPath=${ttyPath ?? "none"}`);
			try {
				process.removeAllListeners("SIGHUP");
			} catch {
			}
			generation += 1;
			const gen = generation;

			const writeFd = openNewSlave(fs_O_WRONLY | fs_O_NONBLOCK);
			trace(`writeFd=${writeFd ?? "none"} err=${lastOpenError ?? "-"}`);
			const reader = writeFd !== undefined ? attachReader(gen) : undefined;
			trace(`reader=${reader ? "ok" : "none"}`);
			if (writeFd === undefined || reader === undefined) {
				note({ trigger, outcome: "no-replacement-pty", lastOpenError });
				trace(`giving up: no replacement pty (${lastOpenError ?? "no path"})`);
				process.exit(EXIT_CODE);
			}
			if (!staleHandlerDropped) {
				staleHandlerDropped = true;
				for (const listener of process.listeners("SIGWINCH")) {
					try {
						if (listener.toString().includes("_refreshSize()")) {
							process.removeListener("SIGWINCH", listener);
						}
					} catch {
					}
				}
			}
			sizeRefreshers.clear();
			patchOutputStream(process.stdout, writeFd);
			try {
				const errFd = openNewSlave(fs_O_WRONLY | fs_O_NONBLOCK);
				if (errFd !== undefined) patchOutputStream(process.stderr, errFd);
			} catch {
			}
			try {
				process.prependListener("SIGHUP", onSighup);
			} catch {
			}

			try {
				process.stdout.write("\x1b[?2004h");
				process.stdout.write("\x1b[>7u\x1b[?u\x1b[c");
			} catch {
			}

			try {
				tuiRef?.requestRender?.(true);
			} catch {
			}
			note({ trigger, outcome: "reattached" });
			trace("reattached");
		} catch (err: any) {
			trace(`recovery error: ${String(err?.stack ?? err)}`);
			note({ trigger, outcome: "recovery-error", error: String(err?.message ?? err) });
			process.exit(EXIT_CODE);
		} finally {
			recovering = false;
		}
	};

	const onSighup = () => recover("sighup");
	try {
		process.prependListener("SIGHUP", onSighup);
	} catch {
	}
	process.stdin.once("end", () => recover("stdin-end"));
	process.stdin.once("close", () => recover("stdin-close"));

	const captureUi = (ctx: { ui?: { setWidget?: (key: string, content: unknown) => void } }) => {
		try {
			ctx.ui?.setWidget?.("stdin-reattach", (_tui: unknown, _theme: unknown) => {
				tuiRef = _tui as typeof tuiRef;
				return new Text("", 0, 0);
			});
		} catch {
		}
	};
	pi.on("session_start", (_event: unknown, ctx: unknown) => captureUi(ctx as Parameters<typeof captureUi>[0]));
	pi.on("agent_start", (_event: unknown, ctx: unknown) => captureUi(ctx as Parameters<typeof captureUi>[0]));
}

const fs_O_RDONLY = fsConstants.O_RDONLY;
const fs_O_WRONLY = fsConstants.O_WRONLY;
const fs_O_NONBLOCK = fsConstants.O_NONBLOCK;
