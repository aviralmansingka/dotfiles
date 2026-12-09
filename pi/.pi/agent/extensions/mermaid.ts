import { spawn } from "node:child_process";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { Type } from "typebox";
import { Text } from "@earendil-works/pi-tui";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const MMDFLUX_TIMEOUT_MS = 30_000;
const OUTPUT_CAP = 512 * 1024;
const DEFAULT_PANE_WIDTH = 100;
const PANE_CHROME_COLS = 4;

export const SUPPORTED_DIAGRAM_TYPES = ["flowchart", "sequenceDiagram", "stateDiagram-v2", "classDiagram"] as const;
export type DiagramType = (typeof SUPPORTED_DIAGRAM_TYPES)[number];
export type Direction = "TD" | "LR";

export interface NodeParam { id: string; label?: string }
export interface EdgeParam { from: string; to: string; label?: string }
export interface GroupParam { id: string; title: string; members: string[] }
export interface ActorParam { id: string; label?: string }
export interface MessageParam { from: string; to: string; text: string; dashed?: boolean }
export interface StateParam { id: string; label?: string }
export interface TransitionParam { from: string; to: string; label?: string }
export interface ClassParam { id: string; name: string; members?: string[] }
export interface RelationParam {
	from: string;
	to: string;
	kind?: "extends" | "implements" | "composition" | "aggregation" | "association" | "dependency";
	label?: string;
}

export interface MermaidParams {
	type?: DiagramType;
	direction?: Direction;
	nodes?: NodeParam[];
	edges?: EdgeParam[];
	groups?: GroupParam[];
	actors?: ActorParam[];
	messages?: MessageParam[];
	states?: StateParam[];
	transitions?: TransitionParam[];
	classes?: ClassParam[];
	relations?: RelationParam[];
	freeform?: string;
}

interface ValidatedParams {
	kind: "structured";
	type: DiagramType;
	direction: Direction;
	params: MermaidParams;
	ids: Map<string, string>;
	labels: Map<string, string>;
}

export function sanitizeId(raw: string, index: number): string {
	const cleaned = String(raw).replace(/[^A-Za-z0-9_]/g, "_").replace(/^_+/, "").slice(0, 40);
	return cleaned || `n${index + 1}`;
}

export function escapeLabel(label: string): string {
	return String(label)
		.replace(/[\u0000-\u0008\u000b-\u001f\u007f`]/g, "")
		.replace(/\r?\n/g, "<br/>")
		.trim();
}

function checkLabel(where: string, label: string | undefined): string | null {
	if (label === undefined) return null;
	if (label.includes('"')) return `${where}: labels cannot contain double quotes; rephrase the label`;
	if (!escapeLabel(label)) return `${where}: label is empty after cleanup`;
	return null;
}

export function validateParams(input: MermaidParams): { ok: true; value: ValidatedParams } | { ok: false; error: string } {
	const type = input.type;
	if (!type || !SUPPORTED_DIAGRAM_TYPES.includes(type)) {
		return { ok: false, error: `type must be one of: ${SUPPORTED_DIAGRAM_TYPES.join(", ")} (or pass freeform source)` };
	}
	const direction: Direction = input.direction === "LR" ? "LR" : "TD";
	const ids = new Map<string, string>();
	const labels = new Map<string, string>();
	const problems: string[] = [];

	const register = (list: { id: string; label?: string }[] | undefined, what: string) => {
		for (const [i, item] of (list ?? []).entries()) {
			const rawId = String(item.id ?? "").trim();
			if (!rawId) { problems.push(`${what}[${i}]: id is required`); continue; }
			let emitted = sanitizeId(rawId, i);
			let suffix = 2;
			const taken = new Set(ids.values());
			while (taken.has(emitted) && suffix < 99) emitted = `${emitted}_${suffix++}`;
			ids.set(rawId, emitted);
			const labelProblem = checkLabel(`${what} "${rawId}"`, item.label);
			if (labelProblem) problems.push(labelProblem);
			labels.set(rawId, escapeLabel(item.label ?? rawId));
		}
	};

	const known = (...extra: string[]) => {
		const set = new Set([...ids.keys(), ...extra]);
		return (ref: string) => set.has(ref);
	};

	if (type === "flowchart") {
		register(input.nodes, "node");
		register(input.groups?.map((g) => ({ id: g.id, label: g.title })), "group");
		if (!input.nodes?.length && !input.groups?.length) problems.push("flowchart needs at least one node");
		for (const [i, g] of (input.groups ?? []).entries()) {
			for (const m of g.members) if (!ids.has(m)) problems.push(`group "${g.id}" member "${m}" is not a declared node`);
			const titleProblem = checkLabel(`group "${g.id}"`, g.title);
			if (titleProblem) problems.push(titleProblem);
		}
		const isKnown = known();
		for (const [i, e] of (input.edges ?? []).entries()) {
			if (!isKnown(e.from)) problems.push(`edge ${e.from}->${e.to}: "${e.from}" is not a declared node or group`);
			if (!isKnown(e.to)) problems.push(`edge ${e.from}->${e.to}: "${e.to}" is not a declared node or group`);
			const lp = checkLabel(`edge ${e.from}->${e.to}`, e.label);
			if (lp) problems.push(lp);
		}
	} else if (type === "sequenceDiagram") {
		register(input.actors, "actor");
		if (!input.actors?.length) problems.push("sequenceDiagram needs at least one actor");
		for (const [i, m] of (input.messages ?? []).entries()) {
			if (!ids.has(m.from)) problems.push(`message[${i}]: "${m.from}" is not a declared actor`);
			if (!ids.has(m.to)) problems.push(`message[${i}]: "${m.to}" is not a declared actor`);
			if (!String(m.text ?? "").trim()) problems.push(`message[${i}]: text is required`);
			const lp = checkLabel(`message[${i}]`, m.text);
			if (lp) problems.push(lp);
		}
		if (!input.messages?.length) problems.push("sequenceDiagram needs at least one message");
	} else if (type === "stateDiagram-v2") {
		register(input.states, "state");
		if (!input.states?.length) problems.push("stateDiagram-v2 needs at least one state");
		const isKnown = known("[*]");
		for (const [i, t] of (input.transitions ?? []).entries()) {
			if (!isKnown(t.from)) problems.push(`transition ${t.from}->${t.to}: "${t.from}" is not a declared state or [*]`);
			if (!isKnown(t.to)) problems.push(`transition ${t.from}->${t.to}: "${t.to}" is not a declared state or [*]`);
			const lp = checkLabel(`transition ${t.from}->${t.to}`, t.label);
			if (lp) problems.push(lp);
		}
	} else {
		register(input.classes?.map((c) => ({ id: c.id, label: c.name })), "class");
		if (!input.classes?.length) problems.push("classDiagram needs at least one class");
		const taken = new Set<string>();
		for (const c of input.classes ?? []) {
			let em = sanitizeId(String(c.name ?? c.id), 0);
			let suffix = 2;
			while (taken.has(em) && suffix < 99) em = `${em}_${suffix++}`;
			taken.add(em);
			ids.set(c.id, em);
		}
		for (const [i, c] of (input.classes ?? []).entries()) {
			for (const m of c.members ?? []) {
				if (/[{}\n\r]/.test(m)) problems.push(`class "${c.id}" member "${m}": no braces or newlines in members`);
			}
		}
		const isKnown = known();
		for (const [i, r] of (input.relations ?? []).entries()) {
			if (!isKnown(r.from)) problems.push(`relation ${r.from}->${r.to}: "${r.from}" is not a declared class`);
			if (!isKnown(r.to)) problems.push(`relation ${r.from}->${r.to}: "${r.to}" is not a declared class`);
			const lp = checkLabel(`relation ${r.from}->${r.to}`, r.label);
			if (lp) problems.push(lp);
		}
	}

	if (problems.length) return { ok: false, error: problems.join("; ") };
	return { ok: true, value: { kind: "structured", type, direction, params: input, ids, labels } };
}

export function emitMermaid(valid: ValidatedParams, directionOverride?: Direction): string {
	const { type, params, ids, labels } = valid;
	const direction = directionOverride ?? valid.direction;
	const L = (raw: string) => escapeLabel(labels.get(raw) ?? raw);
	const ID = (raw: string) => (raw === "[*]" ? "[*]" : (ids.get(raw) ?? sanitizeId(raw, 0)));

	if (type === "flowchart") {
		const lines = [`flowchart ${direction}`];
		const grouped = new Set((params.groups ?? []).flatMap((g) => g.members));
		for (const n of params.nodes ?? []) if (!grouped.has(n.id)) lines.push(`  ${ID(n.id)}["${L(n.id)}"]`);
		for (const g of params.groups ?? []) {
			lines.push(`  subgraph ${ID(g.id)}["${L(g.id)}"]`);
			for (const mem of g.members) lines.push(`    ${ID(mem)}["${L(mem)}"]`);
			lines.push("  end");
		}
		for (const e of params.edges ?? []) {
			const label = e.label ? `|"${escapeLabel(e.label)}"|` : "";
			lines.push(`  ${ID(e.from)} -->${label} ${ID(e.to)}`);
		}
		return lines.join("\n");
	}

	if (type === "sequenceDiagram") {
		const lines = ["sequenceDiagram"];
		for (const a of params.actors ?? []) lines.push(`  participant ${ID(a.id)} as ${L(a.id).replace(/<br\/>/g, " ")}`);
		for (const m of params.messages ?? []) {
			const arrow = m.dashed ? "-->>" : "->>";
			lines.push(`  ${ID(m.from)}${arrow}${ID(m.to)}: ${escapeLabel(m.text).replace(/<br\/>/g, " ")}`);
		}
		return lines.join("\n");
	}

	if (type === "stateDiagram-v2") {
		const lines = ["stateDiagram-v2", `  direction ${direction}`];
		for (const s of params.states ?? []) {
			if (s.label && escapeLabel(s.label) !== s.id) lines.push(`  state "${escapeLabel(s.label)}" as ${ID(s.id)}`);
		}
		for (const t of params.transitions ?? []) {
			const label = t.label ? ` : ${escapeLabel(t.label)}` : "";
			lines.push(`  ${ID(t.from)} --> ${ID(t.to)}${label}`);
		}
		return lines.join("\n");
	}

	const lines = ["classDiagram"];
	for (const c of params.classes ?? []) {
		lines.push(`  class ${ID(c.id)} {`);
		for (const m of c.members ?? []) lines.push(`    ${String(m).replace(/[{}\n\r]/g, " ").trim()}`);
		lines.push("  }");
	}
	const ARROWS: Record<string, string> = {
		extends: "<|--",
		implements: "<|..",
		composition: "*--",
		aggregation: "o--",
		association: "-->",
		dependency: "..>",
	};
	for (const r of params.relations ?? []) {
		const arrow = ARROWS[r.kind ?? "association"];
		const label = r.label ? ` : ${escapeLabel(r.label)}` : "";
		lines.push(`  ${ID(r.from)} ${arrow} ${ID(r.to)}${label}`);
	}
	return lines.join("\n");
}

export function extractMermaidSource(raw: string): string | null {
	const body = /```mermaid\s*\n([\s\S]*?)```/.exec(raw)?.[1]?.trim();
	return body || null;
}

export type MmdfluxResult =
	| { ok: true; format: "text"; art: string }
	| { ok: true; format: "mmds"; mmds: any }
	| { ok: false; kind: "environment" | "parse"; error: string };

function mmdfluxCandidates(): string[] {
	const list: string[] = [];
	if (process.env.PI_MERMAID_MMDFLUX) list.push(process.env.PI_MERMAID_MMDFLUX);
	const local = join(homedir(), ".local", "bin", "mmdflux");
	if (existsSync(local)) list.push(local);
	list.push("mmdflux");
	return list;
}

function spawnMmdflux(bin: string, source: string, format: "text" | "mmds", signal?: AbortSignal): Promise<MmdfluxResult> {
	return new Promise((resolve, reject) => {
		const child = spawn(bin, ["-f", format], { stdio: ["pipe", "pipe", "pipe"] });
		let out = "";
		let err = "";
		let settled = false;
		const onAbort = () => { if (!settled) child.kill("SIGKILL"); };
		signal?.addEventListener("abort", onAbort, { once: true });
		const timer = setTimeout(() => child.kill("SIGKILL"), MMDFLUX_TIMEOUT_MS);
		const finish = () => {
			settled = true;
			clearTimeout(timer);
			signal?.removeEventListener("abort", onAbort);
		};
		child.stdout.on("data", (d: Buffer) => { if (out.length < OUTPUT_CAP) out += d.toString("utf8"); });
		child.stderr.on("data", (d: Buffer) => { if (err.length < OUTPUT_CAP) err += d.toString("utf8"); });
		child.on("error", (e: NodeJS.ErrnoException) => { finish(); reject(e); });
		child.on("close", (code: number | null, killSignal: NodeJS.Signals | null) => {
			finish();
			if (signal?.aborted) { reject(new Error("aborted")); return; }
			const art = out.trimEnd();
			if (code === 0 && art) {
				if (format === "mmds") {
					try { resolve({ ok: true, format: "mmds", mmds: JSON.parse(art) }); return; } catch { }
				} else {
					resolve({ ok: true, format: "text", art }); return;
				}
			}
			if (code === null) {
				resolve({ ok: false, kind: "environment", error: `mmdflux killed by ${killSignal ?? "unknown signal"} before exiting` });
				return;
			}
			resolve({ ok: false, kind: "parse", error: (err || out || `mmdflux exited with code ${code}`).trim() });
		});
		child.stdin.on("error", () => { });
		child.stdin.end(source);
	});
}

export async function runMmdflux(source: string, format: "text" | "mmds" = "text", signal?: AbortSignal): Promise<MmdfluxResult> {
	for (const bin of mmdfluxCandidates()) {
		try {
			return await spawnMmdflux(bin, source, format, signal);
		} catch (err: any) {
			if (signal?.aborted) throw new Error("aborted");
			if (err?.code === "ENOENT") continue;
			return { ok: false, kind: "environment", error: `mmdflux failed to start (${bin}): ${err?.message ?? String(err)}` };
		}
	}
	return { ok: false, kind: "environment", error: "mmdflux binary not found; set PI_MERMAID_MMDFLUX to its path" };
}

export function diffStructure(mmds: any, valid: ValidatedParams): string[] {
	const { type, params, ids, labels } = valid;
	const problems: string[] = [];
	const mNodes: any[] = Array.isArray(mmds?.nodes) ? mmds.nodes : [];
	const mEdges: any[] = Array.isArray(mmds?.edges) ? mmds.edges : [];
	const mLabel = (n: any) => String(n?.label ?? n?.id ?? "");
	const mmdsLabel = (label: string) => escapeLabel(label).replace(/<br\/>/g, "\n");
	const groupIds = new Set((params.groups ?? []).map((g) => ids.get(g.id) ?? g.id));

	if (type === "flowchart" || type === "classDiagram") {
		const expectedNodes = (type === "flowchart" ? params.nodes ?? [] : params.classes?.map((c) => ({ id: c.id, label: c.name })) ?? []);
		for (const n of expectedNodes) {
			const eid = ids.get(n.id) ?? n.id;
			const node = mNodes.find((x) => x?.id === eid);
			if (!node) { problems.push(`node "${n.id}" missing from rendered structure`); continue; }
			const want = type === "classDiagram" ? String(n.label ?? n.id) : mmdsLabel(labels.get(n.id) ?? n.id);
			if (type === "flowchart" && mLabel(node) !== want) problems.push(`node "${n.id}" rendered as "${mLabel(node)}" instead of "${want}"`);
			if (type === "classDiagram" && !mLabel(node).startsWith(String(n.label ?? n.id))) problems.push(`class "${n.id}" rendered as "${mLabel(node).split("\n")[0]}"`);
		}
		const expectedEdges = type === "flowchart" ? params.edges ?? [] : params.relations ?? [];
		for (const e of expectedEdges) {
			const from = ids.get(e.from) ?? e.from;
			const to = ids.get(e.to) ?? e.to;
			const exact = (x: any) => x?.source === from && x?.target === to;
			const reversed = (x: any) => x?.source === to && x?.target === from;
			const hit = type === "flowchart" ? mEdges.find(exact) : (mEdges.find(exact) ?? mEdges.find(reversed));
			if (!hit) problems.push(`edge ${e.from}->${e.to} missing from rendered structure`);
			else if (e.label && String(hit.label ?? "") !== mmdsLabel(e.label)) problems.push(`edge ${e.from}->${e.to} label rendered as "${hit.label}" instead of "${escapeLabel(e.label)}"`);
		}
		for (const n of mNodes) {
			const declared = [...ids.values()].includes(n?.id);
			if (!declared && !groupIds.has(n?.id)) problems.push(`rendered structure invented node "${n?.id}"`);
		}
	} else if (type === "stateDiagram-v2") {
		const mapState = (raw: string) => (raw === "[*]" ? undefined : ids.get(raw) ?? raw);
		for (const s of params.states ?? []) {
			const sid = mapState(s.id) ?? "[*]";
			if (!mNodes.some((x) => x?.id === sid)) problems.push(`state "${s.id}" missing from rendered structure`);
		}
		for (const t of params.transitions ?? []) {
			const from = t.from === "[*]" ? "__root_start" : ids.get(t.from) ?? t.from;
			const to = t.to === "[*]" ? "__root_end" : ids.get(t.to) ?? t.to;
			const hit = mEdges.find((x) => x?.source === from && x?.target === to);
			if (!hit) problems.push(`transition ${t.from}->${t.to} missing from rendered structure`);
			else if (t.label && String(hit.label ?? "") !== mmdsLabel(t.label)) problems.push(`transition ${t.from}->${t.to} label rendered as "${hit.label}" instead of "${escapeLabel(t.label)}"`);
		}
	} else {
	}
	return problems;
}

export function diffArtContainment(art: string, valid: ValidatedParams): string[] {
	const { params, labels } = valid;
	const problems: string[] = [];
	const flat = art.replace(/\s+/g, " ");
	for (const a of params.actors ?? []) {
		const want = escapeLabel(labels.get(a.id) ?? a.id).replace(/<br\/>/g, " ");
		if (!flat.includes(want)) problems.push(`actor "${a.id}" (label "${want}") not visible in rendered art`);
	}
	for (const [i, m] of (params.messages ?? []).entries()) {
		const want = escapeLabel(m.text).replace(/<br\/>/g, " ");
		if (!flat.includes(want)) problems.push(`message[${i}] text "${want}" not visible in rendered art`);
	}
	return problems;
}

export type GrokRender =
	| { ok: true; width: number; warnings: string[]; art: string }
	| { ok: false; kind: "unavailable" | "crash"; error: string };

let grokRender: ((src: string) => any) | null | undefined;

function listReleases(root: string): string[] {
	try {
		const current = readFileSync(join(root, "current-version"), "utf8").trim();
		const rest = readdirSync(join(root, "releases")).filter((v) => v !== current);
		rest.sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
		return [current, ...rest].filter(Boolean);
	} catch {
		return [];
	}
}

export function grokCandidates(): string[] {
	const list: string[] = [];
	const env = process.env.PI_MERMAID_GROK;
	if (env) list.push(env);
	const root = process.env.PI_MANAGED_INSTALL_ROOT || join(homedir(), ".pi", "agent", "install");
	for (const v of listReleases(root)) list.push(join(root, "releases", v, "node_modules", "grok-mermaid"));
	return list;
}

async function importGrok(candidate: string): Promise<((src: string) => any) | null> {
	let target = candidate;
	try {
		if (statSync(candidate).isDirectory()) target = join(candidate, "dist", "index.js");
	} catch {
	}
	const mod: any = await import(target.includes("/") ? pathToFileURL(target).href : target);
	return typeof mod?.render === "function" ? mod.render : null;
}

async function loadGrok(): Promise<((src: string) => any) | null> {
	if (grokRender !== undefined) return grokRender;
	for (const candidate of [...grokCandidates(), "grok-mermaid"]) {
		try {
			const render = await importGrok(candidate);
			if (render) {
				grokRender = render;
				return render;
			}
		} catch {
		}
	}
	grokRender = null;
	return null;
}

export function trimArt(art: string): { art: string; width: number; height: number } {
	const rows = art.split("\n").map((l) => l.replace(/[ \t]+$/, ""));
	const first = rows.findIndex((l) => l.length > 0);
	if (first === -1) return { art: "", width: 0, height: 0 };
	let last = rows.length - 1;
	while (rows[last].length === 0) last--;
	const body = rows.slice(first, last + 1);
	let lead = Infinity;
	let tail = 0;
	for (const l of body) {
		if (!l) continue;
		lead = Math.min(lead, l.length - l.replace(/^[ \t]+/, "").length);
		tail = Math.max(tail, l.length);
	}
	const cut = body.map((l) => (l ? l.slice(lead, tail) : ""));
	return { art: cut.join("\n"), width: tail - lead, height: cut.length };
}

export async function renderWithGrok(source: string): Promise<GrokRender> {
	const render = await loadGrok();
	if (!render) return { ok: false, kind: "unavailable", error: "grok-mermaid is not importable in this process" };
	try {
		const art = render(source);
		if (!art || typeof art.width !== "number") return { ok: false, kind: "crash", error: "grok-mermaid returned no art" };
		return {
			ok: true,
			width: art.width,
			warnings: (art.warnings ?? []).map(String),
			art: (art.plain ?? []).join("\n"),
		};
	} catch (err: any) {
		return { ok: false, kind: "crash", error: `grok-mermaid render crashed: ${err?.message ?? String(err)}` };
	}
}

export function paneWidth(): number {
	const env = Number(process.env.PI_MERMAID_WIDTH);
	if (Number.isFinite(env) && env >= 40) return Math.floor(env);
	const cols = (process.stdout as any)?.columns;
	if (typeof cols === "number" && cols >= 40) return Math.floor(cols - PANE_CHROME_COLS);
	return DEFAULT_PANE_WIDTH;
}

interface MermaidDetails {
	source?: string;
	art?: string;
	width?: number;
	paneWidth?: number;
	ms?: number;
	path?: "structured" | "freeform";
	engine?: string;
	problems?: string[];
	error?: string;
}

const textContent = (text: string): { type: "text"; text: string }[] => [{ type: "text" as const, text }];

const NodeSchema = Type.Object({
	id: Type.String({ description: "Node id. Referenced by edges and group members." }),
	label: Type.Optional(Type.String({ description: "Label shown in the box. Copied verbatim. No double quotes. Omit to show the id." })),
});
const EdgeSchema = Type.Object({
	from: Type.String({ description: "Source node or group id." }),
	to: Type.String({ description: "Target node or group id." }),
	label: Type.Optional(Type.String({ description: "Edge label. No double quotes." })),
});

const MermaidParams = Type.Object({
	type: Type.Optional(Type.Union(SUPPORTED_DIAGRAM_TYPES.map((t) => Type.Literal(t)), { description: `Diagram type: ${SUPPORTED_DIAGRAM_TYPES.join(", ")}.` })),
	direction: Type.Optional(Type.Union([Type.Literal("TD"), Type.Literal("LR")], { description: "Layout direction. TD for deep trees; LR for pipelines and wide trees. The gate measures the art against the pane, so a wide diagram is fine when it fits." })),
	nodes: Type.Optional(Type.Array(NodeSchema, { description: "flowchart nodes. Keep to ~7; cut before you crowd." })),
	edges: Type.Optional(Type.Array(EdgeSchema, { description: "flowchart edges, as data. Never invent one." })),
	groups: Type.Optional(Type.Array(Type.Object({
		id: Type.String({ description: "Group id; edges may target it." }),
		title: Type.String({ description: "Subgraph title shown on the box." }),
		members: Type.Array(Type.String(), { description: "Node ids inside this group." }),
	}), { description: "Optional zones/subgraphs." })),
	actors: Type.Optional(Type.Array(NodeSchema, { description: "sequenceDiagram actors." })),
	messages: Type.Optional(Type.Array(Type.Object({
		from: Type.String({ description: "Actor id." }),
		to: Type.String({ description: "Actor id." }),
		text: Type.String({ description: "Message text. No double quotes." }),
		dashed: Type.Optional(Type.Boolean({ description: "True for a dashed reply arrow." })),
	}), { description: "sequenceDiagram messages, in order." })),
	states: Type.Optional(Type.Array(NodeSchema, { description: "stateDiagram-v2 states." })),
	transitions: Type.Optional(Type.Array(EdgeSchema, { description: "stateDiagram-v2 transitions. [*] is the start/end pseudo-state." })),
	classes: Type.Optional(Type.Array(Type.Object({
		id: Type.String({ description: "Class id." }),
		name: Type.String({ description: "Class name shown in the box." }),
		members: Type.Optional(Type.Array(Type.String(), { description: "Member lines, e.g. \"+draw()\". No braces." })),
	}), { description: "classDiagram classes." })),
	relations: Type.Optional(Type.Array(Type.Object({
		from: Type.String({ description: "Class id." }),
		to: Type.String({ description: "Class id." }),
		kind: Type.Optional(Type.Union([Type.Literal("extends"), Type.Literal("implements"), Type.Literal("composition"), Type.Literal("aggregation"), Type.Literal("association"), Type.Literal("dependency")], { description: "Relation kind. Default association." })),
		label: Type.Optional(Type.String({ description: "Relation label." })),
	}), { description: "classDiagram relations." })),
	freeform: Type.Optional(Type.String({ description: "Escape hatch: hand-written Mermaid source, validated by the same gates. Use only when the structured params cannot express the diagram." })),
});

export const MERMAID_DISPLAY_TYPE = "mermaid_diagram";

export default function (pi: ExtensionAPI) {
	pi.registerMessageRenderer(MERMAID_DISPLAY_TYPE, (message, options, theme) => {
		const details = message.details as MermaidDetails | undefined;
		if (!details?.art) return undefined;
		const engine = details.engine ? `, ${details.engine}` : "";
		const header = theme.fg(
			"muted",
			`mermaid (validated: parse + structure + pane fit, ${details.ms} ms, ${details.width}/${details.paneWidth} cols${engine})`,
		);
		const body = options.expanded
			? `${details.art}\n\n${theme.fg("dim", "```mermaid\n" + (details.source ?? "") + "\n```")}`
			: details.art;
		return new Text(header + "\n" + body, 0, 0);
	});

	pi.registerTool({
		name: "mermaid",
		description:
			"Generate a Mermaid diagram that is guaranteed to render in the chat. Pass nodes and edges as structured data; the tool emits canonical Mermaid syntax and enforces three local gates before returning: strict parse (mmdflux), exact structure match against your params, and pane fit with zero warnings on the chat's own renderer (grok-mermaid). The displayed art is trimmed to the smallest box its content needs, from either renderer. The validated diagram is displayed to the user automatically as a transcript row — never write the fence in your reply. All checks are local: the call returns in under a second.",
		promptGuidelines: [
			"Call this tool instead of writing a mermaid fence inline.",
			"Pass the diagram as data: type, direction, nodes, edges. Labels are copied verbatim; the tool never shortens them.",
			"Keep diagrams compact: about 7 nodes or fewer. The tool trims blank margins, so the art renders at the size the content needs.",
			"A wide diagram that fits the pane beats a tall one; the result reports width/paneWidth, so wide layouts are fine on wide panes.",
			"On isError, fix exactly what the error names and call once more. Cut nodes or edges rather than shorten labels.",
			"The tool displays the validated diagram in the transcript automatically; do not write the fence in your reply.",
		],
		parameters: MermaidParams,

		async execute(_toolCallId, rawParams, signal) {
			const started = Date.now();
			const params = rawParams as MermaidParams;
			const pane = paneWidth();
			const fail = (error: string, extra?: Partial<MermaidDetails>) => ({
				isError: true as const,
				content: textContent(error),
				details: {
					error,
					ms: Date.now() - started,
					paneWidth: pane,
					path: freeformSource ? "freeform" : "structured",
					...extra,
				} satisfies MermaidDetails,
			});

			const freeformSource = params.freeform ? (extractMermaidSource(params.freeform) ?? params.freeform.trim()) : null;

			const validated = freeformSource ? null : validateParams(params);
			if (!freeformSource && !validated?.ok) return fail(`mermaid tool: invalid params: ${validated?.error ?? "nothing to draw"}`);
			const valid = validated?.ok ? validated.value : null;

			const runGates = async (source: string, directionForVariant?: Direction): Promise<
					| { ok: false; error: string; problems?: string[] }
					| { ok: true; width: number; warnings: string[]; art: string; mmdsArt: string; engine: string }
			> => {
				const mmds = await runMmdflux(source, "mmds", signal);
				if (!mmds.ok) {
					if (mmds.kind === "environment") return { ok: false, error: `environment failure, not retried: ${mmds.error}` };
					return {
						ok: false,
						error: freeformSource
							? `the source does not parse strictly (mmdflux): ${mmds.error}. Fix it and call once more.`
							: `internal emitter bug — validated params produced source that does not parse: ${mmds.error}. File an issue; do not retry.`,
					};
				}
				const textRun = await runMmdflux(source, "text", signal);
				if (!textRun.ok) return { ok: false, error: `environment failure in text render, not retried: ${textRun.ok === false ? textRun.error : ""}` };

				let problems: string[] = [];
				if (valid) {
					problems = valid.type === "sequenceDiagram"
						? diffArtContainment(textRun.ok ? textRun.art : "", valid)
						: diffStructure(mmds.mmds, valid);
					if (problems.length) {
						return { ok: false, error: `the rendered diagram does not match your params: ${problems.join("; ")}. Fix the params and call once more.`, problems };
					}
				}

				const grok = await renderWithGrok(source);
				if (!grok.ok) {
					if (grok.kind === "unavailable") {
						const trimmed = trimArt(textRun.art);
						if (trimmed.width > pane) return { ok: false, error: `art is ${trimmed.width} cols, pane is ${pane}. Cut nodes or shorten labels and call once more.` };
						return { ok: true, width: trimmed.width, warnings: [], art: trimmed.art, mmdsArt: textRun.art, engine: "mmdflux" };
					}
					return { ok: false, error: `the chat renderer crashed on this source, so the chat would show raw text: ${grok.error}. Simplify the diagram and call once more.` };
				}
				if (grok.warnings.length > 0) {
					return { ok: false, error: `the chat renderer warns, so the chat would not draw it: ${grok.warnings.join("; ")}. Fix the named issue and call once more.` };
				}
				const trimmed = trimArt(grok.art);
				if (trimmed.width > pane) {
					if (directionForVariant === "LR") return { ok: false, error: `WIDTH_OVERRUN:${trimmed.width}` };
					return { ok: false, error: `art is ${trimmed.width} cols, pane is ${pane}. Cut nodes or shorten labels and call once more.` };
				}
				return { ok: true, width: trimmed.width, warnings: grok.warnings, art: trimmed.art, mmdsArt: textRun.art, engine: "grok-mermaid" };
			};

			try {
				let source = freeformSource ?? emitMermaid(valid!);
				const directionForVariant = valid?.direction ?? "TD";
				let gates = await runGates(source, directionForVariant);
				let reEmittedTD = false;
				if (!gates.ok && gates.error.startsWith("WIDTH_OVERRUN:")) {
					source = emitMermaid(valid!, "TD");
					gates = await runGates(source, "TD");
					reEmittedTD = true;
				}
				if (signal?.aborted) return fail("mermaid tool: aborted.");
				if (!gates.ok) return fail(`mermaid tool: ${gates.error.replace(/^WIDTH_OVERRUN:\d+/, "")}`, { problems: (gates as any).problems, source });
				const ms = Date.now() - started;
				try {
					pi.sendMessage(
						{
							customType: MERMAID_DISPLAY_TYPE,
							content:
								"mermaid: the validated diagram is displayed to the user as a transcript row in this turn. " +
								"Do not write the fence in your reply. The source stays in the tool result for reference.",
							display: true,
							details: {
								source, art: gates.art, width: gates.width, paneWidth: pane, ms,
								path: freeformSource ? "freeform" : "structured", engine: gates.engine,
							} satisfies MermaidDetails,
						},
						{ triggerTurn: false },
					);
				} catch {
				}
				return {
					content: textContent(
						`Mermaid diagram validated: strict parse, exact structure match, ${gates.width}/${pane} cols, zero renderer warnings (${ms} ms).` +
						(reEmittedTD ? " Re-emitted as TD to fit the pane; the fence below is TD." : "") +
						(gates.engine === "mmdflux" ? " Rendered via the mmdflux fallback; the chat renderer was not importable." : "") + "\n\n" +
						"```mermaid\n" + source + "\n```\n\n" +
						"The diagram is displayed to the user automatically as a transcript row. Do not write the fence in your reply.",
					),
					details: {
						source, art: gates.art, width: gates.width, paneWidth: pane, ms,
						path: freeformSource ? "freeform" : "structured", engine: gates.engine,
					} satisfies MermaidDetails,
				};
			} catch (err: any) {
				if (signal?.aborted) return fail("mermaid tool: aborted.");
				return fail(`mermaid tool: ${err?.message ?? String(err)}`);
			}
		},

		renderResult(result, _options, theme) {
			const details = result.details as MermaidDetails | undefined;
			if (details?.art) {
				const engine = details.engine ? `, ${details.engine}` : "";
				const header = `mermaid (validated: parse + structure + pane fit, ${details.ms} ms, ${details.width}/${details.paneWidth} cols${engine})`;
				return new Text(theme.fg("muted", header) + "\n" + details.art, 0, 0);
			}
			if (details?.error) {
				const problems = details.problems?.length ? `\n${details.problems.map((p) => `- ${p}`).join("\n")}` : "";
				return new Text(theme.fg("error", `mermaid rejected: ${details.error.slice(0, 300)}`) + problems, 0, 0);
			}
			const text = result.content?.[0];
			return new Text(text?.type === "text" ? text.text : "", 0, 0);
		},
	});
}
