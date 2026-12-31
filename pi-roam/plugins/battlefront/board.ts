// The missions board as the page draws it: one card per mission in four kanban lanes, built from the mission CLI's
// `mission list --json` records. The lane rule is the one the Go missionboard uses (`internal/app/missionboard`).

export type Lane = "call" | "running" | "ready" | "done";

export type BoardStep = {
	readonly id: string;
	readonly title: string;
	readonly status: string;
};

export type BoardTicket = {
	readonly tracker: string;
	readonly id: string;
	readonly url: string;
};

export type BoardCard = {
	readonly handle: string;
	readonly repo: string;
	readonly title: string;
	readonly goal: string;
	readonly status: string;
	readonly lane: Lane;
	readonly ticket?: BoardTicket;
	readonly pendingReview?: { readonly id: string; readonly question: string };
	readonly parked?: string;
	readonly currentStep?: string;
	readonly steps: readonly BoardStep[];
	readonly passed: number;
	readonly total: number;
	readonly nextCommand?: string;
};

export type Board = {
	readonly cards: readonly BoardCard[];
};

/** The record shape `mission list --json` prints: only the fields the board reads. */
export type RecordView = {
	readonly handle?: string;
	readonly mission?: {
		readonly repo?: string;
		readonly title?: string;
		readonly goal?: string;
		readonly steps?: readonly { readonly id?: string; readonly title?: string }[];
	};
	readonly state?: {
		readonly status?: string;
		readonly current_step?: string;
		readonly pending_checkpoint?: string;
		readonly parked?: { readonly target?: string };
		readonly ticket?: { readonly tracker?: string; readonly id?: string; readonly url?: string };
		readonly steps?: Readonly<Record<string, { readonly status?: string }>>;
	};
	readonly pending_review?: { readonly id?: string; readonly question?: string } | null;
	readonly next_command?: string | null;
};

const COMPLETED = new Set(["succeeded", "canceled"]);

/** The lane of a mission, by the rule of the Go missionboard's `laneOf`. */
export function laneOf(state: NonNullable<RecordView["state"]>, pendingReview?: RecordView["pending_review"]): Lane {
	const status = state.status ?? "";
	if (COMPLETED.has(status)) return "done";
	if (status === "failed") return "call";
	if (pendingReview) return "call";
	if (state.pending_checkpoint) return "call";
	for (const step of Object.values(state.steps ?? {})) {
		if (step.status === "pending_checkpoint") return "call";
	}
	if (status === "waiting") return "call";
	if (status === "stopped") return "ready";
	if (status === "running" || status === "retrying" || status === "parked" || status === "merging") return "running";
	return "ready";
}

function numberOf(value: unknown): value is string {
	return typeof value === "string" && value !== "";
}

/** One card from one record, or `undefined` for a record without a handle. */
export function cardOf(record: RecordView): BoardCard | undefined {
	const handle = record.handle;
	if (!numberOf(handle)) return undefined;
	const state = record.state ?? {};
	const mission = record.mission ?? {};
	const steps: BoardStep[] = (mission.steps ?? []).map((step, index) => {
		const id = numberOf(step.id) ? step.id : `S${String(index + 1).padStart(2, "0")}`;
		return {
			id,
			title: numberOf(step.title) ? step.title : id,
			status: state.steps?.[id]?.status ?? "pending",
		};
	});
	const ticket = state.ticket;
	const review = record.pending_review;
	const parked = state.parked?.target;
	return {
		handle,
		repo: numberOf(mission.repo) ? mission.repo : (handle.split("/")[0] ?? ""),
		title: numberOf(mission.title) ? mission.title : handle,
		goal: numberOf(mission.goal) ? mission.goal : "",
		status: state.status ?? "ready",
		lane: laneOf(state, review),
		...(ticket?.url ? { ticket: { tracker: ticket.tracker ?? "", id: ticket.id ?? "", url: ticket.url } } : {}),
		...(review?.id || review?.question
			? { pendingReview: { id: review.id ?? "", question: review.question ?? "" } }
			: {}),
		...(numberOf(parked) ? { parked } : {}),
		...(numberOf(state.current_step) ? { currentStep: state.current_step } : {}),
		steps,
		passed: steps.filter((step) => step.status === "passed").length,
		total: steps.length,
		...(numberOf(record.next_command) ? { nextCommand: record.next_command } : {}),
	};
}

/** The board from a `mission list --json` answer: records in, cards in the same order. */
export function boardOf(input: unknown): Board {
	const records = Array.isArray(input)
		? input
		: input !== null && typeof input === "object" && Array.isArray((input as { data?: unknown }).data)
			? (input as { data: unknown[] }).data
			: [];
	const cards: BoardCard[] = [];
	for (const record of records) {
		if (record === null || typeof record !== "object") continue;
		const card = cardOf(record as RecordView);
		if (card !== undefined) cards.push(card);
	}
	return { cards };
}
