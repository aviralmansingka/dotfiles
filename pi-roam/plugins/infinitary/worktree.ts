// Working copies and landing: the names of a task's branch, the worktree helper (`~/.config/pi/worktree.mjs`) run in the
// repo's primary checkout, and the merge of a finished branch. Every git call takes an argument list, never a shell line.

import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { homedir } from "node:os";
import { isAbsolute, join, resolve } from "node:path";

/** The branch types the worktree helper takes. */
export const BRANCH_TYPES = ["task", "feat", "fix", "chore", "explore"] as const;

/** The longest slug of a title. */
const SLUG_MAX = 40;

/** How long one git or helper call may take. */
const TIMEOUT_MS = 120_000;

/** `title` in short kebab case (ASCII letters and digits), cut at a word; `task` when nothing is left. */
export function slugify(title: string): string {
	const slug = title
		.normalize("NFKD")
		.replace(/\p{M}/gu, "")
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-|-$/g, "");
	if (slug.length <= SLUG_MAX) return slug || "task";
	const cut = slug.slice(0, SLUG_MAX + 1);
	const end = cut.lastIndexOf("-");
	return end > 0 ? cut.slice(0, end) : slug.slice(0, SLUG_MAX);
}

/** The helper's topic for a task, which is its branch: `task/web-12-fix-login`, or `fix/web-12-...` for `fix/...`. */
export function worktreeTopic(key: string, title: string): string {
	const slash = title.indexOf("/");
	const type = BRANCH_TYPES.find((known) => title.startsWith(`${known}/`)) ?? "task";
	const rest = slash > 0 && title.startsWith(`${type}/`) ? title.slice(slash + 1) : title;
	return `${type}/${slugify(key)}-${slugify(rest)}`;
}

/** `folder` as a full path: `~` is the home folder, a relative one is below `cwd`. */
export function fullPath(folder: string, cwd: string | undefined): string {
	if (folder === "~" || folder.startsWith("~/")) return join(homedir(), folder.slice(1));
	if (isAbsolute(folder)) return folder;
	if (cwd === undefined) throw new Error(`${folder} is no full path, and this agent has no folder`);
	return resolve(cwd, folder);
}

/** What a program wrote, and how it exited. */
type Ran = { readonly ok: boolean; readonly stdout: string; readonly text: string };

/** Runs `file`, never rejecting: `text` is all it wrote, or why it did not run. */
function run(file: string, args: readonly string[], cwd: string): Promise<Ran> {
	return new Promise((done) => {
		execFile(file, args, { cwd, encoding: "utf8", timeout: TIMEOUT_MS }, (error, stdout, stderr) => {
			const text = [stdout, stderr].map((part) => part.trim()).filter((part) => part !== "");
			done({ ok: error === null, stdout: stdout.trim(), text: text.join("\n") || (error?.message ?? "") });
		});
	});
}

/** Runs git in `cwd` and answers its output; a failure throws `what` with git's words. */
async function git(cwd: string, args: readonly string[], what: string): Promise<string> {
	const ran = await run("git", args, cwd);
	if (!ran.ok) throw new Error(`${what}: ${ran.text}`);
	return ran.stdout;
}

/** The primary checkout of the repo that `folder` is in: the helper opens worktrees only from there. */
export async function primaryCheckout(folder: string): Promise<string> {
	if (!existsSync(folder)) throw new Error(`${folder} does not exist on this machine`);
	const listed = await git(folder, ["worktree", "list", "--porcelain", "-z"], `${folder} is no git repository`);
	return listed.split("\0")[0]!.slice("worktree ".length);
}

/** Whether `ref` exists in `repo`. */
async function has(repo: string, ref: string): Promise<boolean> {
	return (await run("git", ["show-ref", "--verify", "--quiet", ref], repo)).ok;
}

/** The repo's default branch: what origin's HEAD names, else `main`, else `master`; it must exist here. */
export async function defaultBranch(repo: string): Promise<string> {
	const head = await run("git", ["symbolic-ref", "--short", "refs/remotes/origin/HEAD"], repo);
	const named = head.ok ? [head.stdout.replace(/^origin\//, "")] : [];
	for (const branch of [...named, "main", "master"]) if (await has(repo, `refs/heads/${branch}`)) return branch;
	throw new Error(`${repo} has no local default branch (origin's HEAD, main or master)`);
}

/** A working copy: its branch and folder, and what the helper did (`create`, `reuse` or `reopen`). */
export type Worktree = { readonly branch: string; readonly path: string; readonly status: string };

/** What the helper printed, checked. */
export function parseWorktree(stdout: string): Worktree {
	let value: unknown;
	try {
		value = JSON.parse(stdout);
	} catch {
		throw new Error(`the worktree helper printed no JSON: ${stdout.slice(0, 400)}`);
	}
	const { branch, path, status } = (value ?? {}) as Partial<Record<keyof Worktree, unknown>>;
	if (
		typeof branch !== "string" ||
		!branch ||
		typeof path !== "string" ||
		!isAbsolute(path) ||
		typeof status !== "string" ||
		!["create", "reuse", "reopen", "linked"].includes(status)
	)
		throw new Error(`the worktree helper printed no branch, path and status: ${stdout.slice(0, 400)}`);
	return { branch, path, status };
}

/** Opens the working copy of `topic` for the primary checkout `repo`, or answers the one it has. */
export async function openWorktree({ repo, topic }: { repo: string; topic: string }): Promise<Worktree> {
	// A mutable task field must never select the helper's --cleanup mode or another kind of operation.
	if (!/^(task|feat|fix|chore|explore)\/[a-z0-9][a-z0-9-]*$/.test(topic))
		throw new Error(`Invalid worktree topic: ${topic}`);
	const script = join(homedir(), ".config", "pi", "worktree.mjs");
	const ran = await run(process.execPath, [script, topic, await defaultBranch(repo)], repo);
	if (!ran.ok) throw new Error(`no working copy for ${topic} in ${repo}: ${ran.text}`);
	const opened = parseWorktree(ran.stdout);
	// `linked` is the checkout the helper ran in, not one of its own: a crewmate must not work there.
	if (opened.status === "linked") throw new Error(`${repo} is itself a worktree: give the primary checkout`);
	if (opened.branch !== topic || opened.path === repo)
		throw new Error(`Unexpected worktree for ${topic}: ${opened.path} (${opened.branch})`);
	return opened;
}

/** Refuses a checkout with changes: `git status` names them. */
async function mustBeClean(folder: string, what: string): Promise<void> {
	const changes = await git(
		folder,
		["status", "--porcelain", "--untracked-files=normal"],
		`can't read the state of ${folder}`,
	);
	if (changes !== "") throw new Error(`${what} (${folder}) has uncommitted changes:\n${changes.slice(0, 1000)}`);
}

/** Pin the source commit before asking for consent. Verify the checkout still belongs to this branch and repo. */
export async function branchTip(repo: string, branch: string, worktree?: string): Promise<string> {
	const ref = `refs/heads/${branch}`;
	if (worktree) {
		const checked = await git(worktree, ["symbolic-ref", "HEAD"], `Can't read branch in ${worktree}`);
		if (checked !== ref || (await primaryCheckout(worktree)) !== repo)
			throw new Error(`${worktree} is not the working copy for ${branch} in ${repo}`);
	}
	return git(repo, ["show-ref", "--verify", "--hash", ref], `${repo} has no task branch ${branch || "(none set)"}`);
}

/**
 * Merges `branch` into the default branch of the primary checkout `repo` (`--no-ff`), and answers the branch merged into
 * and the commit. Refused, with nothing changed: another branch checked out, uncommitted changes there or in
 * `worktree`, no such branch, nothing to merge. A merge that fails is aborted.
 */
export async function gitMerge({
	repo,
	branch,
	message,
	worktree,
	approvedCommit,
}: {
	repo: string;
	branch: string;
	message: string;
	worktree?: string;
	approvedCommit?: string;
}): Promise<{ into: string; commit: string }> {
	const into = await defaultBranch(repo);
	const on = await git(repo, ["branch", "--show-current"], `can't read the branch of ${repo}`);
	if (on !== into) throw new Error(`${repo} is on ${on || "no branch"}, not ${into}: check out ${into} first`);
	if ((await run("git", ["rev-parse", "--verify", "--quiet", "MERGE_HEAD"], repo)).ok)
		throw new Error(`${repo} has an unfinished merge`);
	await mustBeClean(repo, "The repository");
	if (branch === into) throw new Error(`${repo} has no task branch ${branch || "(none set)"}`);
	const ref = await branchTip(repo, branch, worktree);
	if (worktree) await mustBeClean(worktree, "The crewmate's working copy");
	if (approvedCommit !== undefined && ref !== approvedCommit)
		throw new Error(`${branch} changed since review: raise a new Merge card`);
	if ((await run("git", ["merge-base", "--is-ancestor", ref, "HEAD"], repo)).ok)
		throw new Error(`${branch} has nothing to merge: ${into} already contains it`);
	const merged = await run("git", ["merge", "--no-ff", "--commit", "-m", message, ref], repo);
	if (!merged.ok) {
		// Another land may have taken the index since the clean check. Never abort a different merge.
		const head = await run("git", ["rev-parse", "--verify", "MERGE_HEAD"], repo);
		let after = "";
		if (head.ok && head.stdout === ref) {
			const aborted = await run("git", ["merge", "--abort"], repo);
			after = aborted.ok ? "The merge was aborted." : `git merge --abort: ${aborted.text}`;
		}
		throw new Error(`${branch} does not merge into ${into}. ${after}\n${merged.text}`);
	}
	return { into, commit: await git(repo, ["rev-parse", "HEAD"], "can't read the merge commit") };
}
