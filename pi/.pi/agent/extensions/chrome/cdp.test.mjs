import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { resolveJiti } from "../test-lib/jiti.mjs";

const cdpPath = join(dirname(fileURLToPath(import.meta.url)), "cdp.ts");

let cdpPromise;
function loadCdp() {
	cdpPromise ??= (async () => {
		let jitiPath;
		try {
			({ jitiPath } = resolveJiti());
		} catch (err) {
			if (!process.features?.typescript) throw err;
			return import(cdpPath);
		}
		const { createJiti } = createRequire(import.meta.url)(jitiPath);
		return createJiti(import.meta.url)(cdpPath);
	})();
	return cdpPromise;
}

const LINUX_HOME = "/home/agent";
const fs = (...present) => {
	const probed = [];
	const set = new Set(present);
	return { probed, exists: (p) => (probed.push(p), set.has(p)) };
};

test("CHROME_PATH wins over the fixed list when it exists", async () => {
	const { resolveBinary, fixedPaths } = await loadCdp();
	const list = fixedPaths("linux", LINUX_HOME);
	const nixChromium = "/nix/store/0000000000000000000000000000000-chromium-156/bin/chromium";
	const f = fs(nixChromium, ...list);
	const got = resolveBinary({ env: { CHROME_PATH: nixChromium }, exists: f.exists, platform: "linux", home: LINUX_HOME });
	assert.equal(got, nixChromium);
	assert.deepEqual(f.probed, [nixChromium], "the fixed list is not consulted once CHROME_PATH exists");
});

test("CHROME_PATH wins on macOS too (the Chrome app binary)", async () => {
	const { resolveBinary, fixedPaths } = await loadCdp();
	const app = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
	const custom = "/opt/chrome-for-testing/chrome";
	const f = fs(custom, ...fixedPaths("darwin", "/Users/agent"));
	assert.equal(resolveBinary({ env: { CHROME_PATH: custom }, exists: f.exists, platform: "darwin", home: "/Users/agent" }), custom);
	const g = fs(app);
	assert.equal(resolveBinary({ env: { CHROME_PATH: app }, exists: g.exists, platform: "darwin", home: "/Users/agent" }), app);
});

test("no CHROME_PATH: the first fixed path that exists", async () => {
	const { resolveBinary, fixedPaths } = await loadCdp();
	const list = fixedPaths("linux", LINUX_HOME);
	const f = fs(list[2], list[list.length - 1]);
	assert.equal(resolveBinary({ env: {}, exists: f.exists, platform: "linux", home: LINUX_HOME }), list[2]);
	assert.deepEqual(f.probed, list.slice(0, 3), "the list is probed in order and stops at the first hit");
	const g = fs(list[0]);
	assert.equal(resolveBinary({ env: { CHROME_PATH: "" }, exists: g.exists, platform: "linux", home: LINUX_HOME }), list[0]);
	assert.deepEqual(g.probed, [list[0]]);
});

test("a CHROME_PATH that names no file falls back to the fixed list", async () => {
	const { resolveBinary, fixedPaths } = await loadCdp();
	const list = fixedPaths("linux", LINUX_HOME);
	const stale = "/nix/store/0000000000000000000000000000000-chromium-gone/bin/chromium";
	const f = fs(list[1]);
	assert.equal(resolveBinary({ env: { CHROME_PATH: stale }, exists: f.exists, platform: "linux", home: LINUX_HOME }), list[1]);
	assert.deepEqual(f.probed, [stale, list[0], list[1]], "CHROME_PATH first, then the list in order");
	const g = fs();
	assert.equal(resolveBinary({ env: { CHROME_PATH: stale }, exists: g.exists, platform: "linux", home: LINUX_HOME }), null);
});

test("CHROME_BIN stays the explicit override, ahead of CHROME_PATH", async () => {
	const { resolveBinary } = await loadCdp();
	const f = fs("/nix/store/x-chromium/bin/chromium");
	const got = resolveBinary({
		env: { CHROME_BIN: "/custom/chrome", CHROME_PATH: "/nix/store/x-chromium/bin/chromium" },
		exists: f.exists,
		platform: "linux",
		home: LINUX_HOME,
	});
	assert.equal(got, "/custom/chrome");
	assert.deepEqual(f.probed, [], "CHROME_BIN is taken as given, unprobed");
});

test("the platform picks the list: macOS app bundles, Linux system paths", async () => {
	const { fixedPaths } = await loadCdp();
	const mac = fixedPaths("darwin", "/Users/agent");
	assert.equal(mac[0], "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome");
	assert.ok(mac.includes("/Users/agent/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"));
	const linux = fixedPaths("linux", LINUX_HOME);
	assert.ok(linux.includes("/usr/bin/chromium") && linux.includes("/usr/bin/google-chrome"));
	assert.ok(!linux.some((p) => p.startsWith("/Applications")));
});

test("binary() reads the real environment and file system", async () => {
	const { binary } = await loadCdp();
	const dir = mkdtempSync(join(tmpdir(), "cdp-test-"));
	const saved = { CHROME_BIN: process.env.CHROME_BIN, CHROME_PATH: process.env.CHROME_PATH };
	try {
		const fake = join(dir, "chromium");
		writeFileSync(fake, "#!/bin/sh\nexit 0\n");
		chmodSync(fake, 0o755);
		delete process.env.CHROME_BIN;
		process.env.CHROME_PATH = fake;
		assert.equal(binary(), fake);
		process.env.CHROME_PATH = join(dir, "missing");
		assert.notEqual(binary(), join(dir, "missing"), "a missing CHROME_PATH is never returned");
	} finally {
		for (const [k, v] of Object.entries(saved)) {
			if (v === undefined) delete process.env[k];
			else process.env[k] = v;
		}
		rmSync(dir, { recursive: true, force: true });
	}
});
