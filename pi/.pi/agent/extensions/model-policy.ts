import { readFileSync } from "node:fs";
import { join } from "node:path";
import { getAgentDir, type ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { builtinProviders, getBuiltinProviders } from "@earendil-works/pi-ai/providers/all";

const allowed = new Set(["claude-code", "openai", "opengateway"]);
const disabled = () => { throw new Error("Provider disabled by model policy"); };

function safeOpenAI(entry: unknown) {
	return typeof entry === "object" && entry !== null && !Array.isArray(entry)
		&& !["apiKey", "oauth", "authHeader", "headers"].some((key) => Object.hasOwn(entry, key))
		&& (!("baseUrl" in entry) || entry.baseUrl === "https://api.openai.com/v1")
		&& (!("api" in entry) || entry.api === "openai-responses");
}

export default function (pi: ExtensionAPI) {
	const builtins = builtinProviders();
	const openai = builtins.find((provider) => provider.id === "openai")!;
	const mask = (id: string, overlay = true) => {
		pi.registerProvider({
			id, name: id, auth: {},
			getModels: () => [], getAllModels: () => [],
			filterModels: () => [], filterAllModels: () => [],
			stream: disabled, streamSimple: disabled,
		});
		if (!overlay) return;
		try {
			pi.registerProvider(id, { models: [] });
		} catch {}
	};
	const known = new Set([...getBuiltinProviders(), ...builtins.map((provider) => provider.id)]);
	for (const id of known) if (!allowed.has(id)) mask(id, false);
	let previousConfig: string | undefined;
	const checkConfig = () => {
		let text = "";
		let config: { providers?: Record<string, { models?: unknown[]; modelOverrides?: Record<string, unknown> }> } | undefined;
		let invalid = false;
		try {
			text = readFileSync(join(getAgentDir(), "models.json"), "utf8");
			config = JSON.parse(text);
		} catch (error) {
			invalid = (error as NodeJS.ErrnoException).code !== "ENOENT";
		}
		if (text !== previousConfig) {
			previousConfig = text;
			for (const id of Object.keys(config?.providers ?? {})) if (!allowed.has(id)) mask(id);
		}
		const openai = config?.providers?.openai;
		return invalid || (openai !== undefined && (!safeOpenAI(openai)
			|| !Object.values(openai.models ?? {}).every(safeOpenAI)
			|| !Object.values(openai.modelOverrides ?? {}).every(safeOpenAI)));
	};
	if (checkConfig()) mask("openai");
	else pi.registerProvider({ ...openai, auth: { oauth: openai.auth.oauth } });

	let blocked = false;
	pi.on("session_start", async (_event, ctx) => {
		for (const id of known) {
			if (!allowed.has(id) && ctx.modelRegistry.getProvider(id)?.streamSimple !== disabled) mask(id, false);
		}
		previousConfig = undefined;
		const check = () => {
			const before = previousConfig;
			const invalid = checkConfig() || Boolean(ctx.modelRegistry.getError());
			if (!blocked && !invalid) return;
			if (!blocked || before !== previousConfig) mask("openai");
			if (!blocked) ctx.ui.notify("OpenAI models are disabled. Fix models.json, remove OpenAI auth or endpoint overrides, then reload Pi.", "error");
			blocked = true;
		};
		check();
		const gateway = ctx.modelRegistry.getProvider("opengateway");
		if (gateway) pi.registerProvider({
			...gateway,
			async refreshModels(context) {
				check();
				await gateway.refreshModels?.(context);
			},
		});
		await ctx.modelRegistry.refresh({ allowNetwork: false });
	});
}
