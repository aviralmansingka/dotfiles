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
	{
		id: "amazon/ergo-1.0-ultrafast",
		name: "Amazon Ergo 1.0 UltraFast",
		reasoning: true,
		thinkingLevelMap: { off: null, minimal: null, low: null, medium: null, high: "high", xhigh: null, max: null },
		input: ["text"] as ("text" | "image")[],
		contextWindow: 1_000_000,
		maxTokens: 65_536,
		cost: { input: 1, output: 3, cacheRead: 0.03, cacheWrite: 0 },
		compat: { supportsReasoningEffort: false },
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
