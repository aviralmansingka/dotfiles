// Paths: pi/.pi/agent/extensions/stdin-reattach.ts pi/.pi/agent/extensions/stdin-reattach.test.mjs
import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createRequire } from "node:module";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);

const tempRoot = mkdtempSync(join(tmpdir(), "stdin-reattach-test-"));
const stubAgent = join(tempRoot, "pi-coding-agent.cjs");
const stubTui = join(tempRoot, "pi-tui.cjs");
writeFileSync(stubAgent, "exports.defineTool = (t) => t;\n");
writeFileSync(stubTui, "class Text { constructor(t) { this.text = t; } }\nexports.Text = Text;\n");

const jiti = createJiti(import.meta.url, {
	moduleCache: false,
	interopDefault: true,
	alias: {
		"@earendil-works/pi-coding-agent": stubAgent,
		"@earendil-works/pi-tui": stubTui,
	},
});

const EXT =
	process.env.REATTACH_GUARD_PATH || new URL("./stdin-reattach.ts", import.meta.url).pathname;
const ARMED = Symbol.for("pi-extensions/stdin-reattach");

function freshLoad() {
	delete globalThis[ARMED];
	return jiti.import(EXT);
}

async function withStdinTTY(tty, fn) {
	const had = Object.getOwnPropertyDescriptor(process.stdin, "isTTY");
	Object.defineProperty(process.stdin, "isTTY", { value: tty, configurable: true });
	try {
		return await fn();
	} finally {
		if (had) Object.defineProperty(process.stdin, "isTTY", had);
		else delete process.stdin.isTTY;
	}
}

const fsBinding = process.binding("fs");
const ttyModule = require("node:tty");
const FAKE_TTY_PATH = "/dev/ttys999";

function restoreProp(target, key, descriptor) {
	if (descriptor) Object.defineProperty(target, key, descriptor);
	else delete target[key];
}

async function withReattachedGuard(run) {
	const state = { size: [40, 24], errno: 0, openFds: [], lines: [] };
	let nextFd = 41;
	class FakeWriteStream {
		constructor(fd) {
			this.fd = fd;
			this._handle = {
				getWindowSize: (winSize) => {
					if (state.errno !== 0) return state.errno;
					winSize[0] = state.size[0];
					winSize[1] = state.size[1];
					return 0;
				},
			};
		}
		get columns() {
			return state.size[0];
		}
		get rows() {
			return state.size[1];
		}
		write(chunk) {
			state.lines.push({ fd: this.fd, text: Buffer.isBuffer(chunk) ? chunk.toString() : String(chunk) });
			return true;
		}
	}
	class FakeReadStream extends EventEmitter {
		constructor(fd) {
			super();
			this.fd = fd;
		}
		setRawMode() {}
		resume() {}
	}

	const saved = {
		writeStream: ttyModule.WriteStream,
		readStream: ttyModule.ReadStream,
		isatty: ttyModule.isatty,
		bindOpen: fsBinding.open,
		bindReadlink: fsBinding.readlink,
		exit: process.exit,
		stdinEnd: process.stdin.listeners("end"),
		stdinClose: process.stdin.listeners("close"),
		sigwinch: process.listeners("SIGWINCH"),
		sighup: process.listeners("SIGHUP"),
		size: {
			stdout: [Object.getOwnPropertyDescriptor(process.stdout, "columns"), Object.getOwnPropertyDescriptor(process.stdout, "rows")],
			stderr: [Object.getOwnPropertyDescriptor(process.stderr, "columns"), Object.getOwnPropertyDescriptor(process.stderr, "rows")],
		},
		write: {
			stdout: Object.getOwnPropertyDescriptor(process.stdout, "write"),
			stderr: Object.getOwnPropertyDescriptor(process.stderr, "write"),
		},
	};

	ttyModule.WriteStream = FakeWriteStream;
	ttyModule.ReadStream = FakeReadStream;
	ttyModule.isatty = () => true;
	fsBinding.open = (path, flags, mode) => {
		if (String(path) !== FAKE_TTY_PATH) return saved.bindOpen(path, flags, mode);
		const fd = nextFd++;
		state.openFds.push(fd);
		return fd;
	};
	fsBinding.readlink = (path, encoding) =>
		path === "/dev/fd/0" ? FAKE_TTY_PATH : saved.bindReadlink(path, encoding);
	process.exit = (code) => {
		throw new Error(`guard called process.exit(${code})`);
	};
	process.stderr.write = (chunk) => {
		state.lines.push({ fd: "stderr", text: String(chunk) });
		return true;
	};

	const emits = [];
	const onResize = () => emits.push(true);
	let forcedRepaints = 0;
	try {
		return await withStdinTTY(true, async () => {
			process.stdin.removeAllListeners("end");
			process.stdin.removeAllListeners("close");
			const mod = await freshLoad();
			const pi = {
				on: (name, fn) => {
					if (name !== "session_start") return;
					fn({}, {
						ui: {
							setWidget: (_key, factory) => {
								factory(
									{
										requestRender: (force) => {
											if (force) forcedRepaints += 1;
										},
										terminal: { stdinBuffer: { process() {} } },
									},
									{},
								);
							},
						},
					});
				},
			};
			mod.default(pi);
			process.stdout.on("resize", onResize);
			process.stdin.emit("end");
			return await run({ state, emits, repaints: () => forcedRepaints });
		});
	} finally {
		process.stdout.removeListener("resize", onResize);
		ttyModule.WriteStream = saved.writeStream;
		ttyModule.ReadStream = saved.readStream;
		ttyModule.isatty = saved.isatty;
		fsBinding.open = saved.bindOpen;
		fsBinding.readlink = saved.bindReadlink;
		process.exit = saved.exit;
		for (const [stream, key] of [
			[process.stdout, "stdout"],
			[process.stderr, "stderr"],
		]) {
			restoreProp(stream, "columns", saved.size[key][0]);
			restoreProp(stream, "rows", saved.size[key][1]);
			restoreProp(stream, "write", saved.write[key]);
		}
		for (const [signal, listeners] of [
			["SIGWINCH", saved.sigwinch],
			["SIGHUP", saved.sighup],
		]) {
			for (const listener of process.listeners(signal)) process.removeListener(signal, listener);
			for (const listener of listeners) process.on(signal, listener);
		}
		for (const [event, listeners] of [
			["end", saved.stdinEnd],
			["close", saved.stdinClose],
		]) {
			process.stdin.removeAllListeners(event);
			for (const listener of listeners) process.stdin.on(event, listener);
		}
	}
}

const realReadlink = (await import("node:fs")).readlinkSync;

async function main() {
	const endBase = process.stdin.listenerCount("end");
	const closeBase = process.stdin.listenerCount("close");

	const widgets1 = [];
	await withStdinTTY(false, async () => {
		const mod = await freshLoad();
		const pi = {
			on: (name, fn) => {
				if (name === "session_start") fn({}, { ui: { setWidget: (k, f) => widgets1.push(k) } });
			},
		};
		mod.default(pi);
	});
	assert.equal(widgets1.length, 0, "piped stdin must not register the widget");
	assert.equal(process.stdin.listenerCount("end"), endBase, "piped stdin must not arm end");
	assert.equal(process.stdin.listenerCount("SIGHUP") > 0, false, "piped stdin must not arm SIGHUP");

	const widgets2 = [];
	await withStdinTTY(true, async () => {
		const mod = await freshLoad();
		let factory;
		const pi = {
			on: (name, fn) => {
				if (name === "session_start") fn({}, { ui: { setWidget: (k, f) => { widgets2.push(k); factory = f; } } });
			},
		};
		mod.default(pi);
		assert.ok(factory, "widget factory registered");
		const component = factory({ requestRender() {} }, {});
		assert.equal(component.text, "", "capture widget renders zero rows");
	});
	assert.equal(widgets2[0], "stdin-reattach");
	assert.equal(process.stdin.listenerCount("end"), endBase + 1, "tty arms one end listener");
	assert.equal(process.stdin.listenerCount("close"), closeBase + 1, "tty arms one close listener");
	assert.ok(process.listenerCount("SIGHUP") >= 1, "tty arms SIGHUP handling");

	await withStdinTTY(true, async () => {
		const mod = await jiti.import(EXT);
		mod.default({ on: () => {} });
	});
	assert.equal(process.stdin.listenerCount("end"), endBase + 1, "reload must not double-arm");
	assert.equal(process.stdin.listenerCount("close"), closeBase + 1, "reload must not double-arm close");

	await withReattachedGuard(async ({ state, emits, repaints }) => {
		assert.equal(process.stdout.columns, 40, "reattach keeps the launch columns (40)");
		assert.equal(process.stdout.rows, 24, "reattach keeps the launch rows (24)");
		assert.equal(repaints(), 1, "reattach forces exactly one full repaint");
		assert.equal(state.openFds.length, 3, "reattach reopens a write fd, a reader fd and a stderr fd");
		assert.equal(emits.length, 0, "reattach emits no resize of its own");

		state.size = [120, 30];
		assert.equal(process.stdout.columns, 120, "next columns read is the widened 120");
		assert.equal(process.stdout.rows, 30, "next rows read is the widened 30");
		assert.equal(emits.length, 1, "one size change -> exactly one resize emit");
		assert.equal(repaints(), 1, "the widen repaints through resize, not requestRender");

		for (let i = 0; i < 5; i++) {
			process.stdout.columns;
			process.stdout.rows;
		}
		assert.equal(emits.length, 1, "no-op reads at the same size emit nothing");

		state.size = [100, 20];
		assert.equal(process.stdout.columns, 100);
		assert.equal(process.stdout.rows, 20);
		assert.equal(emits.length, 2, "second change -> second emit");

		state.size = [140, 40];
		process.emit("SIGWINCH");
		assert.equal(process.stdout.columns, 140, "SIGWINCH refreshes the size");
		assert.equal(emits.length, 3, "SIGWINCH emits once for the change");
	});

	await withReattachedGuard(async ({ state }) => {
		state.size = [120, 30];
		assert.equal(process.stdout.columns, 120);
		process.env.COLUMNS = "999";
		try {
			state.errno = -9;
			for (let i = 0; i < 3; i++) {
				process.stdout.columns;
				process.stdout.rows;
			}
			assert.equal(process.stdout.columns, 120, "failed read keeps the last known columns");
			assert.equal(process.stdout.rows, 30, "failed read keeps the last known rows");
			const failures = state.lines.filter((line) => line.text.includes("winsize read failed"));
			assert.equal(failures.length, 1, "repeated failed reads log exactly one line");
			assert.match(failures[0].text, /err=EBADF/, "the line names EBADF");
			assert.match(failures[0].text, /keeping last known 120x30/, "the line names the kept size");
		} finally {
			delete process.env.COLUMNS;
		}
	});

	process.stdin.removeAllListeners("end");
	process.stdin.removeAllListeners("close");
	delete globalThis[ARMED];
	console.log(
		"stdin-reattach: ok (piped no-arm, tty arm + widget capture, arm-once, " +
			"live-fd sizes + one resize per change, dead-fd keeps last size)",
	);
}

await main();
