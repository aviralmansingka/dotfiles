import { registerHooks } from "node:module";

const extensions = new URL("../../../pi/.pi/agent/extensions/", import.meta.url);
const shim = new URL("./registration.mjs", import.meta.url).href;
const aliases = new Set(["typebox", "@earendil-works/pi-ai", "@earendil-works/pi-tui", "@earendil-works/pi-coding-agent"]);

export async function run(name, args) {
	const folder = name === "web_search" ? "web-search" : name === "web_fetch" ? "web-fetch" : "chrome";
	if (args.url !== undefined) {
		const url = new URL(args.url);
		if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) {
			throw new Error("Use HTTP or HTTPS without embedded credentials.");
		}
	}
	const hooks = registerHooks({
		resolve(id, context, next) {
			return aliases.has(id) ? { url: shim, shortCircuit: true } : next(id, context);
		},
	});
	const tools = new Map();
	try {
		const extension = await import(new URL(`${folder}/index.ts`, extensions));
		extension.default({ registerTool: tool => tools.set(tool.name, tool) });
	} finally {
		hooks.deregister();
	}
	const fetch = globalThis.fetch;
	globalThis.fetch = async (url, options) => {
		if (folder === "web-fetch" && String(url).startsWith("https://r.jina.ai/") && url !== args.url) {
			throw new Error("External reader disabled.");
		}
		const response = await fetch(url, options);
		if (folder === "web-search" && !response.ok) throw new Error(`Tavily API ${response.status}`);
		return response;
	};
	try {
		const result = await tools.get(name).execute("rex", args, AbortSignal.timeout(85000));
		return result.content.filter(item => item.type === "text").map(item => item.text).join("\n");
	} finally {
		globalThis.fetch = fetch;
	}
}

if (import.meta.main) {
	try {
		process.stdout.write(await run(process.argv[2], JSON.parse(process.argv[3])));
	} catch (error) {
		console.error(error.message);
		process.exitCode = 1;
	}
}
