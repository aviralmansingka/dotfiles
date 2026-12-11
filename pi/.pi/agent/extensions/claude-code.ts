import { existsSync } from "node:fs";
import { join } from "node:path";
import type { Provider } from "@earendil-works/pi-ai";
import { getAgentDir, type ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default async function (pi: ExtensionAPI) {
	const entry = join(getAgentDir(), "git/github.com/earendil-works/pi-claude-code/src/index.ts");
	if (!existsSync(entry)) return;
	const plugin = await import(entry);
	plugin.default({
		...pi,
		registerProvider(provider: Provider) {
			const apiKey = provider.auth.apiKey!;
			const check = apiKey.check!;
			let startup = true;
			let status: ReturnType<typeof check> | undefined;
			apiKey.check = (input) => {
				input.signal.throwIfAborted();
				return status ??= check(input).then((result) => {
					if (!startup) status = undefined;
					return result;
				}, (error) => {
					status = undefined;
					throw error;
				});
			};
			pi.on("resources_discover", () => {
				startup = false;
				status = undefined;
			});
			pi.registerProvider(provider);
		},
	});
}
