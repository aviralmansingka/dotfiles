import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const OSC_OPEN = "\u001b]7501;";
const OSC_CLOSE = "\u001b\\";
const APP = "pi";
const MSG_LIMIT = 2048;

export type RunState = "idle" | "working" | "blocked" | "clear";
export type BlockedKind = "permission" | "question" | "auth";
export type WriteFn = (text: string) => void;

export function singleLine(text: string): string {
	return String(text ?? "")
		.replace(/[\u0000-\u001f\u007f-\u009f]+/g, " ")
		.replace(/\s+/g, " ")
		.trim();
}

export function truncateUtf8(text: string, limit = MSG_LIMIT): string {
	if (Buffer.byteLength(text, "utf8") <= limit) return text;
	let out = "";
	for (const char of text) {
		if (Buffer.byteLength(out + char, "utf8") > limit) break;
		out += char;
	}
	return out;
}

export function encodeText(text: string): string {
	return Buffer.from(truncateUtf8(singleLine(text)), "utf8").toString("base64");
}

export type ReportFields = {
	state: RunState;
	kind?: BlockedKind;
	progress?: number;
	msg?: string;
	title?: string;
};

export function encodeReport(fields: ReportFields): string {
	const pairs = [`state=${fields.state}`, `app=${APP}`];
	if (fields.kind) pairs.push(`kind=${fields.kind}`);
	if (typeof fields.progress === "number") {
		const n = Math.max(0, Math.min(100, Math.round(fields.progress)));
		pairs.push(`progress=${n}`);
	}
	if (fields.title) pairs.push(`title=${encodeText(fields.title)}`);
	if (fields.msg) pairs.push(`msg=${encodeText(fields.msg)}`);
	return OSC_OPEN + pairs.join(":") + OSC_CLOSE;
}

export function shouldReport(
	env: Record<string, string | undefined> = process.env,
	isTTY: boolean = Boolean(process.stdout.isTTY),
): boolean {
	const override = env.PI_PROGRAM_STATUS;
	if (override === "0") return false;
	if (!isTTY) return false;
	if (override === "1") return true;
	return Boolean(env.REX_SESSION || env.REX_BLOCK || env.TERM_PROGRAM === "rex");
}

export type Reporter = {
	working: (msg?: string) => void;
	blocked: (msg: string, kind?: BlockedKind) => void;
	idle: (msg?: string) => void;
	clear: () => void;
	last: () => string | null;
};

export function createReporter(write: WriteFn): Reporter {
	let last: string | null = null;
	const send = (fields: ReportFields) => {
		const text = encodeReport(fields);
		if (text === last) return;
		last = text;
		write(text);
	};
	return {
		working: (msg = "Working") => send({ state: "working", msg }),
		blocked: (msg, kind = "question") => send({ state: "blocked", kind, msg }),
		idle: (msg = "Ready") => send({ state: "idle", msg }),
		clear: () => send({ state: "clear" }),
		last: () => last,
	};
}

export function defineProgramStatus(
	pi: ExtensionAPI,
	options: { write?: WriteFn; env?: Record<string, string | undefined>; isTTY?: boolean } = {},
): Reporter | null {
	if (!shouldReport(options.env ?? process.env, options.isTTY ?? Boolean(process.stdout.isTTY))) return null;
	const write = options.write ?? (text => process.stdout.write(text));
	const reporter = createReporter(write);
	pi.on("agent_start", () => reporter.working());
	pi.on("agent_settled", () => reporter.idle());
	pi.on("ui_prompt_start", event => {
		reporter.blocked(event?.title?.trim() || "Waiting for input");
	});
	pi.on("ui_prompt_end", () => reporter.working());
	pi.on("session_shutdown", () => reporter.clear());
	return reporter;
}

export default function programStatus(pi: ExtensionAPI) {
	defineProgramStatus(pi);
}
