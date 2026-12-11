import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const OFF_VALUES = new Set(["0", "off", "false", "no"]);

type Env = Record<string, string | undefined>;
type ModelRef = { provider?: string; id?: string; api?: string };

export function fastModeEnabled(env: Env = process.env): boolean {
	return !OFF_VALUES.has((env.PI_FAST_MODE ?? "").trim().toLowerCase());
}

export function applyFastMode(
	payload: unknown,
	model: ModelRef | undefined,
	enabled: boolean = true,
): object | undefined {
	if (!enabled || !model) return undefined;
	if (model.provider !== "openai") return undefined;
	if (payload === null || typeof payload !== "object" || Array.isArray(payload)) return undefined;
	const id = "model" in payload ? payload.model : model.id;
	if (typeof id !== "string" || !id.startsWith("gpt-")) return undefined;
	if ("service_tier" in payload) return undefined;
	return { ...payload, service_tier: "priority" };
}

function describe(model: ModelRef | undefined): string {
	if (!model?.id) return "no active model";
	if (model.provider === "openai" && model.api === "pi-virtual") {
		return `${model.id}: OpenAI priority tier for gpt-* requests`;
	}
	return model.provider === "openai" && model.id.startsWith("gpt-")
		? `${model.id}: OpenAI priority tier`
		: `${model.id}: no fast variant`;
}

export default function fastMode(pi: ExtensionAPI): void {
	let enabled = fastModeEnabled();

	pi.on("before_provider_request", (event, ctx) => applyFastMode(event.payload, ctx?.model, enabled));

	pi.registerCommand("fast", {
		description: "Toggle fast mode: OpenAI priority tier",
		handler: async (args, ctx) => {
			const notify = (message: string, type: "info" | "warning" = "info") => ctx.ui.notify(message, type);
			const arg = (args ?? "").trim().toLowerCase();
			if (arg && arg !== "on" && arg !== "off" && arg !== "toggle") {
				notify(`Usage: /fast [on|off|toggle] (got "${arg}")`, "warning");
				return;
			}
			const model = ctx.model;
			if (arg) enabled = arg === "on" || (arg === "toggle" && !enabled);
			notify(`Fast mode ${enabled ? "ON" : "OFF"} — ${describe(model)}`);
		},
	});
}
