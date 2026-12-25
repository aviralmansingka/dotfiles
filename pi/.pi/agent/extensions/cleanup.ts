import { execFileSync } from "node:child_process";
import { realpathSync } from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const GIT_TIMEOUT_MS = 30_000;
const MISSION_TIMEOUT_MS = 30_000;
const REX_TIMEOUT_MS = 30_000;
const DEFAULT_MISSION_BIN = "mission";
const DEFAULT_REX_BIN = "rex";
const ARMY_LABEL = "army";
export const MISSION_CLOSE_NOTE = "worktree retired by /cleanup";
const PROTECTED_BRANCHES = new Set(["main", "master"]);

function git(cwd: string, args: string[]): string {
	return execFileSync("git", args, {
		cwd,
		encoding: "utf8",
		timeout: GIT_TIMEOUT_MS,
		stdio: ["pipe", "pipe", "pipe"],
	}).trim();
}

function localRemotePath(cwd: string, url: string): string | null {
	if (url.startsWith("file://")) return fileURLToPath(url);
	if (/^[^/]+:/.test(url)) return null;
	return resolve(cwd, url);
}

export interface WorktreeEntry {
	path: string;
	branch?: string;
	head?: string;
	bare?: boolean;
	detached?: boolean;
}

export function parseWorktreeList(porcelain: string): WorktreeEntry[] {
	const entries: WorktreeEntry[] = [];
	let current: WorktreeEntry | null = null;
	for (const line of porcelain.split("\n")) {
		if (line.startsWith("worktree ")) {
			current = { path: line.slice("worktree ".length).trim() };
			entries.push(current);
		} else if (current && line.startsWith("HEAD ")) {
			current.head = line.slice("HEAD ".length).trim();
		} else if (current && line.startsWith("branch ")) {
			current.branch = line.slice("branch ".length).trim().replace(/^refs\/heads\//, "");
		} else if (current && line.startsWith("bare")) {
			current.bare = true;
		} else if (current && line.startsWith("detached")) {
			current.detached = true;
		}
	}
	return entries;
}

export type RexRunner = (bin: string, args: string[]) => string;

export interface RexContext {
	session: string | null;
	bin: string;
	run: RexRunner;
	deferClose?: boolean;
}

function runRex(bin: string, args: string[]): string {
	return execFileSync(bin, args, {
		encoding: "utf8",
		timeout: REX_TIMEOUT_MS,
		stdio: ["pipe", "pipe", "pipe"],
		maxBuffer: 8 * 1024 * 1024,
	});
}

export function rexContext(
	env: NodeJS.ProcessEnv = process.env,
	run: RexRunner = runRex,
): RexContext {
	return {
		session: nonEmpty(env.REX_SESSION) ?? null,
		bin: nonEmpty(env.REX_BIN) ?? DEFAULT_REX_BIN,
		run,
	};
}

export function missionSessionLabel(handle: string): string | null {
	const slug = (handle.split("/").pop() ?? "")
		.trim()
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "");
	return slug ? `mission-${slug}` : null;
}

export type RexTarget = { ok: true; label: string } | { ok: false; reason: string };

export function rexTarget(facts: CleanupFacts, mission: MissionBinding | null): RexTarget {
	if (!mission) {
		return {
			ok: false,
			reason: "no mission record is bound to this worktree, so no session label is known",
		};
	}
	const label = missionSessionLabel(mission.handle);
	if (!label) {
		return { ok: false, reason: `mission ${mission.handle} names no session label` };
	}
	if (label === ARMY_LABEL) {
		return { ok: false, reason: "the army session is never destroyed" };
	}
	if (!label.startsWith("mission-")) {
		return { ok: false, reason: `session ${label} is not a mission session label` };
	}
	const dir = basename(resolve(facts.worktreePath));
	if (dir !== label) {
		return { ok: false, reason: `session ${label} does not match worktree ${dir}` };
	}
	return { ok: true, label };
}

export function canonicalPath(path: string): string {
	const tail: string[] = [];
	let head = resolve(path);
	for (;;) {
		try {
			const base = realpathSync(head);
			return tail.length === 0 ? base : join(base, ...tail.reverse());
		} catch {
			const parent = dirname(head);
			if (parent === head) return resolve(path);
			tail.push(basename(head));
			head = parent;
		}
	}
}

export function insideDir(path: string, dir: string): boolean {
	const target = canonicalPath(dir);
	const candidate = canonicalPath(path);
	return candidate === target || candidate.startsWith(`${target.replace(/\/+$/, "")}/`);
}

interface RexInspect {
	session_id?: unknown;
	label?: unknown;
	windows?: Array<{ layers?: Array<{ blocks?: Array<{ block_id?: unknown }> }> }>;
}

function sessionBlocks(inspected: RexInspect): string[] {
	const ids: string[] = [];
	for (const window of inspected?.windows ?? []) {
		for (const layer of window?.layers ?? []) {
			for (const block of layer?.blocks ?? []) {
				const id = nonEmpty(block?.block_id);
				if (id) ids.push(id);
			}
		}
	}
	return ids;
}

function blockDirs(rex: RexContext, blockId: string): string[] {
	let out: string;
	try {
		out = rex.run(rex.bin, ["block", "call", "-b", blockId, "process"]);
	} catch (error) {
		throw new Error(
			`block ${blockId} is unreadable: ${cliFailure(error, rex.bin, REX_GONE).message}`,
		);
	}
	let parsed: { foreground?: { cwd?: unknown }; ancestors?: unknown };
	try {
		parsed = JSON.parse(out) as typeof parsed;
	} catch {
		throw new Error(`block ${blockId} answered no JSON`);
	}
	const dirs: string[] = [];
	const add = (entry: unknown) => {
		if (!entry || typeof entry !== "object") return;
		const cwd = nonEmpty((entry as { cwd?: unknown }).cwd);
		if (cwd) dirs.push(cwd);
	};
	add(parsed?.foreground);
	for (const ancestor of Array.isArray(parsed?.ancestors) ? parsed.ancestors : []) add(ancestor);
	return dirs;
}

export interface MissionBinding {
	handle: string;
	unfinished: string[];
	owners?: MissionOwner[];
}

export interface MissionOwner {
	sessionId?: string;
	sessionFile?: string;
	pane?: string;
}

export type MissionRunner = (args: string[]) => string;

export function missionBin(env: NodeJS.ProcessEnv = process.env): string {
	const bin = env.MISSION_BIN?.trim();
	return bin ? bin : DEFAULT_MISSION_BIN;
}

function runMission(args: string[]): string {
	return execFileSync(missionBin(), args, {
		encoding: "utf8",
		timeout: MISSION_TIMEOUT_MS,
		stdio: ["pipe", "pipe", "pipe"],
	});
}

interface ListedRecord {
	handle?: unknown;
	mission?: { steps?: unknown };
	state?: {
		status?: unknown;
		steps?: unknown;
		runtime?: unknown;
		attempts?: unknown;
	};
}

function nonEmpty(value: unknown): string | undefined {
	return typeof value === "string" && value.trim() !== "" ? value.trim() : undefined;
}

function namedOwner(
	sessionId: unknown,
	sessionFile: unknown,
	pane: unknown,
): MissionOwner | null {
	const owner: MissionOwner = {
		sessionId: nonEmpty(sessionId),
		sessionFile: nonEmpty(sessionFile),
		pane: nonEmpty(pane),
	};
	return owner.sessionId || owner.sessionFile || owner.pane ? owner : null;
}

function ownerIdentities(record: ListedRecord): MissionOwner[] {
	const owners: MissionOwner[] = [];
	const add = (owner: MissionOwner | null) => {
		if (owner) owners.push(owner);
	};
	const runtime = record?.state?.runtime;
	if (runtime && typeof runtime === "object") {
		const r = runtime as Record<string, unknown>;
		add(namedOwner(r.session_id, r.session_file, r.pane_id));
	}
	const attempts = record?.state?.attempts;
	if (Array.isArray(attempts)) {
		for (const attempt of attempts) {
			if (!attempt || typeof attempt !== "object") continue;
			const a = attempt as Record<string, unknown>;
			add(namedOwner(a.session_id, a.session_file, null));
		}
	}
	return owners;
}

function unfinishedSteps(record: ListedRecord): string[] {
	const steps = Array.isArray(record.mission?.steps) ? record.mission.steps : [];
	const states = record.state?.steps;
	const byId = states && typeof states === "object" ? (states as Record<string, unknown>) : {};
	return steps
		.map((step) => (step && typeof step === "object" ? (step as { id?: unknown }).id : undefined))
		.filter((id): id is string => typeof id === "string" && id !== "")
		.filter((id) => {
			const state = byId[id];
			const status =
				state && typeof state === "object" ? (state as { status?: unknown }).status : undefined;
			return status !== "passed";
		});
}

export function detectMissionBinding(
	worktreePath: string,
	run: MissionRunner = runMission,
): MissionBinding | null {
	let listed: string;
	try {
		listed = run(["--json", "steps", "--record"]);
	} catch {
		return null;
	}
	let payload: { data?: unknown };
	try {
		payload = JSON.parse(listed) as { data?: unknown };
	} catch {
		return null;
	}
	const records = Array.isArray(payload?.data) ? (payload.data as ListedRecord[]) : [];
	let path: string;
	try {
		path = realpathSync(worktreePath);
	} catch {
		return null;
	}
	for (const record of records) {
		const handle = typeof record?.handle === "string" ? record.handle : "";
		const runtime = record?.state?.runtime;
		const bound =
			runtime && typeof runtime === "object"
				? (runtime as { cwd?: unknown }).cwd
				: undefined;
		if (!handle || typeof bound !== "string" || bound === "") continue;
		let boundPath: string;
		try {
			boundPath = realpathSync(bound);
		} catch {
			continue;
		}
		if (boundPath === path) {
			const binding: MissionBinding = { handle, unfinished: unfinishedSteps(record) };
			const owners = ownerIdentities(record);
			if (owners.length > 0) binding.owners = owners;
			return binding;
		}
	}
	return null;
}

export function closeMission(
	binding: MissionBinding,
	run: MissionRunner = runMission,
): StepResult {
	let out: string;
	try {
		out = run(["--json", "cancel", binding.handle, "--note", MISSION_CLOSE_NOTE]);
	} catch (error) {
		const message = errorMessage(error);
		return { ok: false, already: false, error: message };
	}
	let already = false;
	try {
		const payload = JSON.parse(out) as { data?: { already?: unknown }; ok?: unknown };
		if (payload?.ok === false) {
			return { ok: false, already: false, error: out.trim() || "mission cancel reported an error" };
		}
		already = payload?.data?.already === true;
	} catch {
	}
	return { ok: true, already };
}

export interface SessionIdentity {
	sessionId?: string;
	sessionFile?: string;
	pane?: string;
	subagentName?: string;
	claimRun?: string;
	claimHandle?: string;
}

export interface SessionContextLike {
	sessionManager?: {
		getSessionId?: () => string;
		getSessionFile?: () => string | undefined;
	};
}

export function sessionIdentity(
	ctx: SessionContextLike,
	env: NodeJS.ProcessEnv = process.env,
): SessionIdentity {
	const read = (get: (() => string | undefined) | undefined): string | undefined => {
		try {
			return nonEmpty(get?.());
		} catch {
			return undefined;
		}
	};
	return {
		sessionId: read(ctx?.sessionManager?.getSessionId),
		sessionFile: read(ctx?.sessionManager?.getSessionFile),
		pane: nonEmpty(env.REX_BLOCK),
		subagentName: nonEmpty(env.PI_SUBAGENT_NAME),
		claimRun: nonEmpty(env.MISSION_RUN),
		claimHandle: nonEmpty(env.MISSION_HANDLE),
	};
}

function ownsBinding(binding: MissionBinding, identity: SessionIdentity): boolean {
	return (binding.owners ?? []).some(
		(owner) =>
			(owner.sessionId !== undefined && owner.sessionId === identity.sessionId) ||
			(owner.sessionFile !== undefined && owner.sessionFile === identity.sessionFile) ||
			(owner.pane !== undefined && owner.pane === identity.pane),
	);
}

function holdsClaim(binding: MissionBinding, identity: SessionIdentity): boolean {
	if (!identity.claimRun) return false;
	return identity.claimHandle === undefined || identity.claimHandle === binding.handle;
}

export function subagentRefusal(identity: SessionIdentity): string | null {
	if (!identity.subagentName) return null;
	return `Cleanup runs in the session that owns this worktree; this session is the subagent "${identity.subagentName}".`;
}

export function ownerRefusal(
	mission: MissionBinding | null,
	identity: SessionIdentity,
): string | null {
	if (!mission) return null;
	if ((mission.owners ?? []).length === 0) return null;
	if (ownsBinding(mission, identity) || holdsClaim(mission, identity)) return null;
	return `Cleanup runs in the session that owns this worktree; mission ${mission.handle} names another session and this one holds no claim.`;
}

export interface CleanupFacts {
	worktreePath: string;
	mainPath: string;
	branch: string;
	remote: string | null;
	remoteBranch: string | null;
	dirtyCount: number;
	aheadCount: number | null;
	upstreamGone: boolean;
	stepPaths?: string[];
}

export type CleanupFactsResult =
	| { ok: true; facts: CleanupFacts }
	| { ok: false; reason: string };

const STEP_SUFFIX = /^(-sortie-\d+)?-S\d+(-S\d+-revive)?$/;

export function mergedStepPaths(entries: WorktreeEntry[], worktreePath: string): string[] {
	return entries
		.filter(({ path, detached }) =>
			detached && path.startsWith(worktreePath) && STEP_SUFFIX.test(path.slice(worktreePath.length)))
		.map(({ path }) => path);
}

export function collectCleanupFacts(
	cwd: string,
	runGit: (cwd: string, args: string[]) => string = git,
): CleanupFactsResult {
	let worktreePath: string;
	let porcelain: string;
	try {
		worktreePath = realpathSync(runGit(cwd, ["rev-parse", "--show-toplevel"]));
		porcelain = runGit(worktreePath, ["worktree", "list", "--porcelain"]);
	} catch {
		return { ok: false, reason: "Not inside a valid Git worktree." };
	}

	const entries = parseWorktreeList(porcelain);
	const currentEntry = entries.find((entry) => {
		try {
			return realpathSync(entry.path) === worktreePath;
		} catch {
			return false;
		}
	});
	if (!currentEntry) {
		return { ok: false, reason: "The current directory is not a listed Git worktree." };
	}

	const mainEntry = entries[0];
	if (!mainEntry || mainEntry.bare) {
		return { ok: false, reason: "No main checkout found for this repository." };
	}

	let mainPath: string;
	try {
		mainPath = realpathSync(mainEntry.path);
	} catch {
		return { ok: false, reason: "The main checkout path is not available." };
	}
	if (mainPath === worktreePath) {
		return {
			ok: false,
			reason: "This is the main checkout, not a worktree. Nothing to clean up.",
		};
	}

	let branch: string;
	try {
		branch = runGit(worktreePath, ["branch", "--show-current"]);
	} catch {
		return { ok: false, reason: "Could not read the current branch; refusing to clean up." };
	}
	if (!branch) {
		return { ok: false, reason: "Detached HEAD or empty branch name; refusing to clean up." };
	}
	if (PROTECTED_BRANCHES.has(branch)) {
		return { ok: false, reason: `Refusing to delete protected branch "${branch}".` };
	}

	let upstreamRaw: string;
	try {
		upstreamRaw = runGit(worktreePath, [
			"for-each-ref",
			"--format=%(upstream)%00%(upstream:remotename)%00%(upstream:remoteref)",
			`refs/heads/${branch}`,
		]);
	} catch {
		return { ok: false, reason: "Could not read the upstream branch; refusing to clean up." };
	}
	const [upstreamRef = "", remoteValue = "", remoteRef = "", ...extra] = upstreamRaw.split("\0");
	if (extra.length > 0 || (!upstreamRef && (remoteValue || remoteRef))) {
		return { ok: false, reason: "The upstream branch data is invalid; refusing to clean up." };
	}
	if (upstreamRef && (!remoteValue || !remoteRef.startsWith("refs/heads/"))) {
		return { ok: false, reason: "The upstream branch data is invalid; refusing to clean up." };
	}
	const remote = upstreamRef ? remoteValue : null;
	const remoteBranch = upstreamRef ? remoteRef.slice("refs/heads/".length) : null;
	if (remoteBranch && PROTECTED_BRANCHES.has(remoteBranch)) {
		return { ok: false, reason: `Refusing to delete protected remote branch "${remoteBranch}".` };
	}
	if (remote) {
		try {
			const remoteUrls = runGit(worktreePath, ["remote", "get-url", "--push", "--all", remote])
				.split("\n")
				.filter(Boolean);
			if (remoteUrls.length === 0) throw new Error("missing push URL");
			const localCommonDir = realpathSync(
				runGit(worktreePath, ["rev-parse", "--path-format=absolute", "--git-common-dir"]),
			);
			for (const remoteUrl of remoteUrls) {
				const remotePath = localRemotePath(worktreePath, remoteUrl);
				if (!remotePath) continue;
				const remoteCommonDir = realpathSync(
					runGit(remotePath, ["rev-parse", "--path-format=absolute", "--git-common-dir"]),
				);
				if (localCommonDir === remoteCommonDir) {
					return { ok: false, reason: "The upstream remote points to this repository; refusing to clean up." };
				}
			}
		} catch {
			return { ok: false, reason: "Could not validate the upstream remote; refusing to clean up." };
		}
	}

	let status: string;
	try {
		status = runGit(worktreePath, ["status", "--porcelain", "--ignored"]);
	} catch {
		return { ok: false, reason: "Could not read worktree status; refusing to clean up." };
	}
	const dirtyCount = status.split("\n").filter((line) => line.trim() !== "").length;

	let aheadCount: number | null = null;
	let upstreamGone = false;
	if (upstreamRef) {
		let aheadRaw: string | null = null;
		try {
			aheadRaw = runGit(worktreePath, ["rev-list", "--count", `${upstreamRef}..HEAD`]);
		} catch {
			upstreamGone = true;
		}
		if (aheadRaw !== null) {
			if (!/^\d+$/.test(aheadRaw)) {
				return { ok: false, reason: "The upstream comparison is invalid; refusing to clean up." };
			}
			aheadCount = Number(aheadRaw);
		}
	}

	return {
		ok: true,
		facts: {
			worktreePath,
			mainPath,
			branch,
			remote,
			remoteBranch,
			dirtyCount,
			aheadCount,
			upstreamGone,
			stepPaths: mergedStepPaths(entries, currentEntry.path),
		},
	};
}

export function buildConfirmMessage(
	facts: CleanupFacts,
	mission: MissionBinding | null = null,
	rex: RexContext | null = null,
): string {
	const lines = [
		`Worktree:  ${facts.worktreePath}`,
		`Branch:    ${facts.branch}`,
		facts.remote && facts.remoteBranch
			? `Remote:    ${facts.remote} branch ${facts.remoteBranch}`
			: "Remote:    none (local only, never pushed)",
	];
	if (facts.stepPaths?.length) {
		lines.push(`Steps:     ${facts.stepPaths.length} merged step worktree(s) close too`);
	}
	if (rex) {
		const target = rex.session
			? rexTarget(facts, mission)
			: { ok: false as const, reason: "REX_SESSION is not set" };
		lines.push(
			target.ok
				? `Rex:       session ${target.label} closes too`
				: `Rex:       the session stays (${target.reason})`,
		);
	}
	if (mission) {
		lines.push(`Mission:   ${mission.handle} closes too`);
	}
	if (facts.upstreamGone) {
		lines.push("Note:      Remote branch is already gone; local teardown only.");
	}
	if (facts.dirtyCount > 0) {
		lines.push(`Warning:   ${facts.dirtyCount} uncommitted file(s) — discarded with the worktree.`);
	}
	if (facts.aheadCount !== null && facts.aheadCount > 0) {
		lines.push(`Warning:   ${facts.aheadCount} commit(s) not on ${facts.remote}/${facts.remoteBranch}.`);
	}
	if (mission && mission.unfinished.length > 0) {
		lines.push(
			`Warning:   mission steps not passed: ${mission.unfinished.join(", ")} — the record closes anyway.`,
		);
	}
	lines.push("", "The pi session closes after cleanup.");
	return lines.join("\n");
}

export interface StepResult {
	ok: boolean;
	already: boolean;
	pending?: boolean;
	skipped?: boolean;
	reason?: string;
	error?: string;
}

export interface CleanupStepReport {
	remoteDeleted: boolean;
	worktreeRemoved: boolean;
	localBranchDeleted: boolean;
	missionClosed: boolean;
	missionHandle: string | null;
	rexSessionDestroyed: boolean;
	rex: StepResult;
	steps: {
		mission: StepResult;
		remote: StepResult;
		worktree: StepResult;
		branch: StepResult;
	};
}

type GitStep = "remote" | "worktree" | "branch";

const ALREADY_GONE: Record<GitStep, RegExp[]> = {
	remote: [/remote ref does not exist/i, /unable to delete/i, /does not match any/i],
	worktree: [/is not a working tree/i, /not registered/i],
	branch: [/branch .* not found/i, /no branch named/i, /branch .* does not exist/i],
};

function errorMessage(error: unknown): string {
	if (error instanceof Error) return error.message;
	return String(error);
}

function attemptStep(
	run: (cwd: string, args: string[]) => void,
	cwd: string,
	args: string[],
	gonePatterns: RegExp[],
): StepResult {
	try {
		run(cwd, args);
		return { ok: true, already: false };
	} catch (error) {
		const message = errorMessage(error);
		if (gonePatterns.some((pattern) => pattern.test(message))) {
			return { ok: true, already: true };
		}
		return { ok: false, already: false, error: message };
	}
}

const REX_GONE = /not found|does not exist|no such session/i;

interface CliFailure {
	message: string;
	already: boolean;
}

function cliFailure(error: unknown, bin: string, gone: RegExp): CliFailure {
	const record = error as { code?: string; stderr?: unknown; message?: string } | null;
	if (record?.code === "ENOENT") return { message: `${bin} not found`, already: false };
	const stderr = typeof record?.stderr === "string" ? record.stderr.trim() : "";
	let detail = stderr || record?.message || String(error);
	try {
		const parsed = JSON.parse(stderr);
		if (parsed?.error?.message) detail = String(parsed.error.message);
	} catch {
	}
	return { message: detail, already: gone.test(detail) };
}

export interface MissionContext {
	binding: MissionBinding | null;
	run: MissionRunner;
}

export function closeRexSession(
	facts: CleanupFacts,
	mission: MissionBinding | null,
	rex: RexContext,
): StepResult {
	if (facts.worktreePath === facts.mainPath) {
		return { ok: true, already: false, reason: "the session hosts the main checkout" };
	}
	const session = rex.session;
	if (!session) return { ok: true, already: false, skipped: true };
	const target = rexTarget(facts, mission);
	if (!target.ok) return { ok: true, already: false, reason: target.reason };
	if (rex.deferClose) return { ok: true, already: false, pending: true };

	let out: string;
	try {
		out = rex.run(rex.bin, ["session", "inspect", session, "--json"]);
	} catch (error) {
		const failure = cliFailure(error, rex.bin, REX_GONE);
		if (failure.already) return { ok: true, already: true };
		return { ok: false, already: false, error: failure.message };
	}
	let inspected: RexInspect;
	try {
		inspected = JSON.parse(out) as RexInspect;
	} catch {
		return { ok: false, already: false, error: "rex session inspect printed no JSON" };
	}
	const label = nonEmpty(inspected?.label) ?? "";
	if (label !== target.label) {
		return {
			ok: false,
			already: false,
			error: `session ${session} is labelled "${label}", not "${target.label}"`,
		};
	}
	const id = nonEmpty(inspected?.session_id);
	if (!id) {
		return { ok: false, already: false, error: `session ${session} has no id` };
	}
	for (const blockId of sessionBlocks(inspected)) {
		let dirs: string[];
		try {
			dirs = blockDirs(rex, blockId);
		} catch (error) {
			return {
				ok: false,
				already: false,
				error: `the session holds block ${blockId}, which cannot be checked: ${errorMessage(error)}`,
			};
		}
		if (dirs.length === 0) {
			return {
				ok: false,
				already: false,
				error: `the session holds block ${blockId}, whose directory cannot be read`,
			};
		}
		const outside = dirs.find((dir) => !insideDir(dir, facts.worktreePath));
		if (outside !== undefined) {
			return {
				ok: false,
				already: false,
				error: `the session holds a block running in ${outside}, outside ${facts.worktreePath}`,
			};
		}
	}
	try {
		rex.run(rex.bin, ["session", "kill", id]);
		return { ok: true, already: false };
	} catch (error) {
		const failure = cliFailure(error, rex.bin, REX_GONE);
		if (failure.already) return { ok: true, already: true };
		return { ok: false, already: false, error: failure.message };
	}
}

export function executeCleanup(
	facts: CleanupFacts,
	run: (cwd: string, args: string[]) => void,
	mission: MissionContext | null = null,
	rex: RexContext | null = null,
): CleanupStepReport {
	const hasRemote = Boolean(facts.remote && facts.remoteBranch);
	const report: CleanupStepReport = {
		remoteDeleted: false,
		worktreeRemoved: false,
		localBranchDeleted: false,
		missionClosed: false,
		missionHandle: mission?.binding?.handle ?? null,
		rexSessionDestroyed: false,
		rex: { ok: true, already: false, skipped: true },
		steps: {
			mission: { ok: true, already: false, skipped: true },
			remote: { ok: true, already: false },
			worktree: { ok: true, already: false },
			branch: { ok: true, already: false },
		},
	};

	if (mission && mission.binding) {
		report.steps.mission = closeMission(mission.binding, mission.run);
		report.missionClosed = report.steps.mission.ok && !report.steps.mission.already;
	}

	if (hasRemote) {
		report.steps.remote = attemptStep(
			run,
			facts.worktreePath,
			["push", facts.remote as string, "--delete", facts.remoteBranch as string],
			ALREADY_GONE.remote,
		);
		report.remoteDeleted = report.steps.remote.ok;
	}

	for (const path of facts.stepPaths ?? []) {
		attemptStep(run, facts.mainPath, ["worktree", "remove", path], ALREADY_GONE.worktree);
	}

	report.steps.worktree = attemptStep(
		run,
		facts.mainPath,
		["worktree", "remove", ...(facts.dirtyCount > 0 ? ["--force"] : []), facts.worktreePath],
		ALREADY_GONE.worktree,
	);
	report.worktreeRemoved = report.steps.worktree.ok;

	report.steps.branch = attemptStep(
		run,
		facts.mainPath,
		["branch", "-D", facts.branch],
		ALREADY_GONE.branch,
	);
	report.localBranchDeleted = report.steps.branch.ok;

	report.rex = rex
		? closeRexSession(facts, mission?.binding ?? null, rex)
		: { ok: true, already: false, skipped: true };
	const rexStep = report.rex;
	report.rexSessionDestroyed =
		rexStep.ok &&
		!rexStep.already &&
		!rexStep.pending &&
		!rexStep.skipped &&
		rexStep.reason === undefined;

	return report;
}

export function describeMissionStep(
	step: StepResult,
	handle: string | null = null,
): string {
	if (step.skipped) return "";
	const name = handle ? `Mission record ${handle}` : "Mission record";
	if (step.reason !== undefined) return `${name} not closed: ${step.reason}`;
	if (!step.ok) return `${name} not closed: ${step.error}`;
	if (step.already) return `${name} was already closed`;
	return `${name} closed`;
}

export function describeRexStep(step: StepResult): string {
	if (step.skipped) return "";
	if (step.reason !== undefined) return `Rex session not destroyed: ${step.reason}`;
	if (!step.ok) return `Rex session not destroyed: ${step.error}`;
	if (step.already) return "Rex session was already gone";
	if (step.pending) return "Rex session closes next";
	return "Rex session destroyed";
}

export function describeCleanupReport(report: CleanupStepReport): string {
	const done = [
		report.remoteDeleted ? "remote branch" : null,
		report.worktreeRemoved ? "worktree" : null,
		report.localBranchDeleted ? "local branch" : null,
	]
		.filter(Boolean)
		.join(", ");
	const notes: string[] = [];
	const missionNote = describeMissionStep(report.steps.mission, report.missionHandle);
	if (missionNote) notes.push(missionNote);
	for (const [label, step] of [
		["remote branch", report.steps.remote],
		["worktree", report.steps.worktree],
		["local branch", report.steps.branch],
	] as const) {
		if (step.already) notes.push(`${label} was already gone`);
		else if (!step.ok) notes.push(`${label} failed: ${step.error}`);
	}
	const base = done ? `Cleanup done: ${done}.` : "Cleanup: nothing left to delete.";
	const all = [...notes];
	const rexNote = describeRexStep(report.rex);
	if (rexNote) all.push(rexNote);
	return all.length > 0 ? `${base} ${all.join("; ")}.` : base;
}

const SHUTDOWN_DELAY_MS = 750;

export default function (pi: ExtensionAPI) {
	pi.registerCommand("cleanup", {
		description: "Delete this worktree, its local and remote branch, and its Rex session",
		handler: async (_args, ctx) => {
			const identity = sessionIdentity(ctx);
			const spawned = subagentRefusal(identity);
			if (spawned) {
				ctx.ui.notify(spawned, "error");
				return;
			}

			const result = collectCleanupFacts(ctx.cwd);
			if (!result.ok) {
				ctx.ui.notify(result.reason, "error");
				return;
			}
			const facts = result.facts;
			const rex = rexContext();
			const mission = detectMissionBinding(facts.worktreePath);
			const unowned = ownerRefusal(mission, identity);
			if (unowned) {
				ctx.ui.notify(unowned, "error");
				return;
			}

			const confirmed = await ctx.ui.confirm(
				"Delete worktree and branches?",
				buildConfirmMessage(facts, mission, rex),
			);
			if (!confirmed) {
				ctx.ui.notify("Cleanup cancelled.", "info");
				return;
			}

			try {
				const report = executeCleanup(
					facts,
					(cwd, args) => {
						git(cwd, args);
					},
					{ binding: mission, run: runMission },
					{ ...rex, deferClose: true },
				);
				const failed =
					!report.steps.mission.ok ||
					!report.steps.remote.ok ||
					!report.steps.worktree.ok ||
					!report.steps.branch.ok ||
					!report.rex.ok;
				ctx.ui.notify(describeCleanupReport(report), failed ? "warning" : "info");
			} catch (error) {
				ctx.ui.notify(`Cleanup failed: ${errorMessage(error)}`, "error");
			}

			ctx.ui.notify("Closing session.", "info");

			setTimeout(() => {
				try {
					const killed = closeRexSession(facts, mission, rex);
					if (killed.reason !== undefined || !killed.ok) {
						ctx.ui.notify(describeRexStep(killed), "warning");
					}
				} catch (error) {
					ctx.ui.notify(`Rex session not destroyed: ${errorMessage(error)}`, "warning");
				}
				ctx.shutdown();
			}, SHUTDOWN_DELAY_MS);
		},
	});
}
