// What the Infinitary plugin declares: a task kind (a unit of work with a key, a crewmate and a working copy) and a
// card request type (how the first mate or a crewmate brings a decision or a result to the captain). Data only: every
// facet imports it.

import {
	arr,
	bool,
	editor,
	first,
	type IdOf,
	invalid,
	method,
	obj,
	opt,
	participant,
	str,
	viewer,
} from "@earendil-works/pi-roam/v1";
import { messages } from "./messages.ts";
import { infinitaryPlugin } from "./plugin.ts";

/** A task's one view (`aviral.infinitary.task`). */
export const TaskView = infinitaryPlugin.view("task");

/** The deck app (`aviral.infinitary.deck`): the stack of cards waiting on the captain. */
export const DeckApp = infinitaryPlugin.app("deck");

/** The statuses a task moves through. */
export const TASK_STATUS = ["backlog", "queued", "working", "waiting", "idle", "done", "dropped"] as const;
/** A task's status. */
export type TaskStatus = (typeof TASK_STATUS)[number];

/** A task's priorities, most urgent first. */
export const TASK_PRIORITIES = ["urgent", "high", "normal", "low"] as const;
/** A task's priority. */
export type TaskPriority = (typeof TASK_PRIORITIES)[number];

/** How carefully a crewmate proves its work. */
export const TASK_RIGORS = ["quick", "standard", "careful"] as const;
/** A task's rigor. */
export type TaskRigor = (typeof TASK_RIGORS)[number];

/** A task: a durable record of one piece of work, its key, its crewmate and its working copy. */
export const TaskKind = infinitaryPlugin.thing("task", {
	version: 1,
	make: { atLeast: editor },
	state: {
		/** The task's key, such as `WEB-12`. */
		key: str(),
		/** The project's short key, such as `WEB`. */
		project: str(),
		/** What done looks like. */
		goal: str(),
		/** One of TASK_STATUS. */
		status: str(),
		/** One of TASK_PRIORITIES. */
		priority: str(),
		/** One of TASK_RIGORS. */
		rigor: str(),
		/** The parent task's key, or "". */
		parent: str(),
		/** The git branch the crewmate works on. */
		branch: str(),
		/** The working copy's folder, or "". */
		worktree: str(),
		/** The crewmate subagent's name, or "". */
		crew: str(),
		/** The model chosen for the crewmate, or "". */
		model: str(),
		/** The project repository's folder. */
		repo: str(),
		/** The open card's request id, or "". */
		card: str(),
	},
	methods: {
		/** Changes only the fields it names. */
		update: method(
			obj({
				goal: opt(str({ max: 4000 })),
				status: opt(str({ max: 16 })),
				priority: opt(str({ max: 16 })),
				rigor: opt(str({ max: 16 })),
				parent: opt(str({ max: 32 })),
				branch: opt(str({ max: 200 })),
				worktree: opt(str({ max: 400 })),
				crew: opt(str({ max: 100 })),
				model: opt(str({ max: 120 })),
				repo: opt(str({ max: 400 })),
				card: opt(str({ max: 80 })),
			}),
		),
	},
	ticks: {
		read: {
			label: messages.message("tickRead"),
			gives: [
				"key",
				"project",
				"goal",
				"status",
				"priority",
				"rigor",
				"parent",
				"branch",
				"worktree",
				"crew",
				"model",
				"repo",
				"card",
			],
			atLeast: viewer,
		},
		write: {
			label: messages.message("tickWrite"),
			gives: ["read", "update"],
			atLeast: participant,
		},
	},
	input: obj({
		project: str({ min: 1, max: 6 }),
		goal: opt(str({ max: 4000 })),
		priority: opt(str({ max: 16 })),
		rigor: opt(str({ max: 16 })),
		parent: opt(str({ max: 32 })),
		repo: opt(str({ max: 400 })),
	}),
});

/** A task's id. */
export type TaskId = IdOf<typeof TaskKind>;
export const TaskId = str<TaskId>();

/** One choice on a card: what the captain picks. */
export const CardAction = obj({
	id: str({ min: 1, max: 64 }),
	label: str({ min: 1, max: 120 }),
	detail: opt(str({ max: 600 })),
	danger: opt(bool()),
	declines: opt(bool()),
	default: opt(bool()),
});

/** A card's input, as the emit tool hands it over. */
export type CardInput = {
	/** The card's one-line ask. */
	title: string;
	/** The card's body: semantic HTML, with the evidence in it. */
	body?: string;
	/** The task's key, when the card is about a task. */
	task?: string;
	/** urgent, high, normal or low: orders the stack. */
	priority?: string;
	/** Two or three choices; a card without actions is a note. */
	actions?: { id: string; label: string; detail?: string; danger?: boolean; declines?: boolean; default?: boolean }[];
};

/** What is wrong with a card's actions, in words the model can act on; `undefined`: nothing. */
export function cardActionsProblem(actions: CardInput["actions"]): string | undefined {
	if (actions === undefined || actions.length === 0) return undefined;
	if (actions.length !== 2 && actions.length !== 3) return "a decision has 2 or 3 actions; a note has none";
	if (new Set(actions.map(({ id }) => id)).size !== actions.length) return "each action needs an id of its own";
	if (actions.some(({ id }) => id.trim() === "" || id.trim() !== id))
		return "each action needs a nonblank id without surrounding spaces";
	if (actions.some(({ label }) => label.trim() === "")) return "each action needs a label that says what follows";
	if (actions.some(({ label }) => label.length > 120)) return "a label has at most 120 characters: use `detail`";
	if (actions.filter((action) => action.default === true).length !== 1) return "mark exactly one default action";
	return undefined;
}

/** The only answer to a note. */
export const NOTE_ACTION = "ok";

/** A card's answer: the action picked, and what the captain typed. */
export type CardAnswer = { action?: string; reply?: string };

/**
 * A card: a decision (actions) or a note (no actions), raised by the first mate or a crewmate. The first answer or
 * decline settles it, and the settlement returns to the conversation that asked.
 */
export const Card = infinitaryPlugin.request("card", {
	version: 1,
	input: obj({
		title: str({ min: 1, max: 200 }),
		body: opt(str({ max: 100_000 })),
		task: opt(str({ max: 32 })),
		priority: opt(str({ max: 16 })),
		actions: opt(arr(CardAction, { max: 6 })),
	}),
	answer: obj({ action: opt(str({ max: 64 })), reply: opt(str({ max: 4000 })) }),
	// The server also checks raises from other trusted worker tools, not only our gate.
	resolve: ({ actions }) => {
		const problem = cardActionsProblem(actions);
		if (problem) throw invalid("args", `actions: ${problem}`, { message: messages.message("invalidDecision") });
		return first();
	},
	validateAnswer: ({ actions }, { action }) => {
		if (actions?.length ? !actions.some((choice) => choice.id === action) : action !== NOTE_ACTION)
			throw invalid("args", "Choose one of the actions on the card.", {
				message: messages.message("invalidAction"),
			});
	},
	answeredBy: { atLeast: participant },
	raisedBy: "agents",
	workerRaise: true,
	// The asking tool call parks on the card (RequestSettled) and reads the answer from it: no status entry starts a
	// turn of its own.
	notice: false,
	title: messages.message("cardRequestTitle"),
	describe: (input) => input.title,
	waiting: "Waiting on the captain",
});
