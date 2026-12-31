import {
	eq,
	type FacetHost,
	int,
	invalid,
	method,
	obj,
	opt,
	type PiRoamPrincipal,
	queries,
	query,
	str,
} from "@earendil-works/pi-roam/v1";
import { TASK_PRIORITIES, TASK_RIGORS, TASK_STATUS, TaskId } from "./contract.ts";
import { messages } from "./messages.ts";
import { infinitaryPlugin } from "./plugin.ts";

const fields = {
	key: str(),
	project: str(),
	goal: str(),
	status: str(),
	priority: str(),
	rigor: str(),
	parent: str(),
	branch: str(),
	worktree: str(),
	crew: str(),
	model: str(),
	repo: str(),
	card: str(),
};
export type TaskField = keyof typeof fields;

const Tasks = infinitaryPlugin.table("tasks", {
	version: 1,
	columns: { task: TaskId, ...fields },
	key: ["task"],
});

const Counters = infinitaryPlugin.table("counters", {
	version: 1,
	columns: { project: str(), next: int() },
	key: ["project"],
});

const initial = {
	goal: opt(str()),
	priority: opt(str()),
	rigor: opt(str()),
	parent: opt(str()),
	repo: opt(str()),
};

export const TaskStore = infinitaryPlugin.local("store", {
	version: 1,
	params: {},
	members: {
		rows: queries(obj(fields), { one: obj({ task: TaskId }) }),
		create: method(obj({ task: TaskId, project: str(), ...initial })),
		update: method(
			obj({
				task: TaskId,
				...initial,
				status: opt(str()),
				branch: opt(str()),
				worktree: opt(str()),
				crew: opt(str()),
				model: opt(str()),
				card: opt(str()),
			}),
		),
		clear: method(obj({ task: TaskId })),
	},
});

function validate({ status, priority, rigor }: { status?: string; priority?: string; rigor?: string }): void {
	if (status !== undefined && !TASK_STATUS.some((value) => value === status)) {
		throw invalid("args", "infinitary: invalid task status", { message: messages.message("invalidStatus") });
	}
	if (priority !== undefined && !TASK_PRIORITIES.some((value) => value === priority)) {
		throw invalid("args", "infinitary: invalid task priority", { message: messages.message("invalidPriority") });
	}
	if (rigor !== undefined && !TASK_RIGORS.some((value) => value === rigor)) {
		throw invalid("args", "infinitary: invalid task rigor", { message: messages.message("invalidRigor") });
	}
}

export function serveStore(host: FacetHost<PiRoamPrincipal>): void {
	host.serve(TaskStore, (_params, self) => {
		const tasks = self.table(Tasks);
		const counters = self.table(Counters);
		return {
			rows: self.queries(
				tasks,
				{ map: ({ task: _task, ...row }) => row },
				{
					one: ({ task }: { task: TaskId }) => query(Tasks).where((row) => eq(row.task, task)),
				},
			),
			create: (
				{ task, project: rawProject, goal = "", priority = "normal", rigor = "standard", parent = "", repo = "" },
				ctx,
			) =>
				self.tx(async (tx) => {
					const project = rawProject.replace(/[a-z]/g, (letter) => letter.toUpperCase());
					if (!/^[A-Z0-9]{2,6}$/.test(project)) {
						throw invalid("args", "infinitary: use 2–6 uppercase letters or digits for the project", {
							message: messages.message("invalidProject"),
						});
					}
					validate({ priority, rigor });
					const next = (await tx.get(counters, { project }))?.next ?? 1;
					tx.put(counters, { project, next: next + 1 });
					tx.put(tasks, {
						task,
						key: `${project}-${next}`,
						project,
						goal,
						status: "backlog",
						priority,
						rigor,
						parent,
						repo,
						branch: "",
						worktree: "",
						crew: "",
						model: "",
						card: "",
					});
					return null;
				}, ctx),
			update: ({ task, ...changes }, ctx) =>
				self.tx(async (tx) => {
					validate(changes);
					// One link per task: a second decision must not steal it, even in a parallel tool call.
					if (changes.card && changes.status === "waiting") {
						const current = await tx.get(tasks, { task });
						if (current?.card && current.card !== changes.card)
							throw invalid("args", `${current.key} already has an open decision`, {
								message: messages.message("openDecision"),
							});
					}
					// Reserve the task in this transaction, before spawn: even two sessions cannot both claim it.
					if (changes.status === "working" && changes.crew && changes.worktree) {
						const current = await tx.get(tasks, { task });
						if (!current || (current.status !== "backlog" && current.status !== "queued"))
							throw invalid(
								"args",
								`Task is ${current?.status ?? "gone"}; dispatch only backlog or queued tasks`,
								{ message: messages.message("notQueued") },
							);
					}
					if (Object.keys(changes).length) tx.update(tasks, { task }, changes);
					return null;
				}, ctx),
			clear: ({ task }, ctx) =>
				self.tx(async (tx) => {
					tx.delete(tasks, { task });
					return null;
				}, ctx),
		};
	});
}
