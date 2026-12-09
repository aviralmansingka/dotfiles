import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export const OPENGATEWAY_BASE_URL = "https://apis.opengateway.ai/v1";
export const OPENGATEWAY_API_KEY_SPEC = "$OPENGATEWAY_API_KEY";

export const MODELS = [
	{
		id: "deepseek/deepseek-v4.1-flash-ultrafast",
		name: "DeepSeek V4.1 Flash UltraFast",
		reasoning: true,
		thinkingLevelMap: { minimal: null, xhigh: null, max: null },
		input: ["text", "image"] as ("text" | "image")[],
		contextWindow: 1_000_000,
		maxTokens: 65_536,
		cost: { input: 0.3, output: 1.2, cacheRead: 0.006, cacheWrite: 0 },
	},
];

export default function opengatewayProvider(pi: ExtensionAPI): void {
	pi.registerProvider("opengateway", {
		name: "OpenGateway",
		baseUrl: OPENGATEWAY_BASE_URL,
		api: "openai-completions",
		apiKey: OPENGATEWAY_API_KEY_SPEC,
		authHeader: true,
		models: MODELS,
	});
}
