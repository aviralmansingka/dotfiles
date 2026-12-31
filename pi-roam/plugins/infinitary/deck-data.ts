// The cards waiting for the signed-in person, read from their Inbox (`RequestInbox`): its revision says when to read
// again, its actionable pages give the requests they can still answer. The deck, the rail's row and nothing else read
// it. Also the deck's order, and which card shows when the cards change.

import { type Context, checkValue, type EpochMs, type RequestId, RequestInbox } from "@earendil-works/pi-roam/v1";
import { PageConnection, plugin, useAction, useHeld, usePageSlot, useRegistry } from "@earendil-works/pi-roam/v1/web";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Card, type CardInput, TASK_PRIORITIES } from "./contract.ts";

/** A card that waits on the captain. */
export type WaitingCard = {
	readonly request: RequestId;
	readonly input: CardInput;
	readonly raisedAt: EpochMs;
};

/** The captain's cards: on their way, not given, not loaded, or there (`connected: false`: maybe out of date). */
export type WaitingCards =
	| { readonly kind: "loading" }
	| { readonly kind: "unavailable" }
	| { readonly kind: "failed"; readonly error: string; readonly retry: () => void }
	| { readonly kind: "ready"; readonly cards: readonly WaitingCard[]; readonly connected: boolean };

/** One Inbox page (its most), and how many of them are read at most: 1000 open requests. */
const PAGE = 100;
const PAGES = 10;

/** What the Inbox gives a page of. */
type InboxRow = {
	readonly request: RequestId;
	readonly type: string;
	readonly input: unknown;
	readonly raisedAt: EpochMs;
};

/** The rows that are cards, in the deck's order: the most urgent first, then the oldest, then by id. */
export function cardsOf(rows: readonly InboxRow[]): readonly WaitingCard[] {
	return rows
		.filter((row) => row.type === Card.name && checkValue(Card.input, row.input) === undefined)
		.map(({ request, input, raisedAt }) => ({ request, input: input as CardInput, raisedAt })) // checked just above
		.sort(
			(a, b) =>
				rank(a.input.priority) - rank(b.input.priority) ||
				a.raisedAt - b.raisedAt ||
				(a.request < b.request ? -1 : 1),
		);
}

/** A priority's place, most urgent first; none, or one the deck does not know, is normal. */
function rank(priority: string | undefined): number {
	const at = (TASK_PRIORITIES as readonly string[]).indexOf(priority ?? "normal");
	return at < 0 ? TASK_PRIORITIES.indexOf("normal") : at;
}

/** The cards waiting for the signed-in person, live. */
export function useWaitingCards(): WaitingCards {
	const [retaking, setRetaking] = useState(false);
	const hold = useHeld(RequestInbox, retaking ? undefined : {}, ["revision"]);
	useEffect(() => {
		if (retaking) setRetaking(false);
	}, [retaking]);
	const held = hold.kind === "ready" ? hold.held : undefined;
	const revision = held?.data.revision;
	const connection = useRegistry(PageConnection);
	const connected = connection === undefined || connection === "connected";
	const { overlap } = useAction(held);
	const [attempt, setAttempt] = useState(0);
	const [cards, setCards] = useState<readonly WaitingCard[]>();
	const [failure, setFailure] = useState<{ readonly attempt: number; readonly error: string }>();
	useEffect(() => {
		if (held === undefined || revision === undefined || !connected) return;
		let current = true;
		const read = async (ctx: Context) => {
			const rows: InboxRow[] = [];
			let after: RequestId | undefined;
			for (let page = 0; page < PAGES; page++) {
				const answer = await held.plain.actionablePage(
					after === undefined ? { limit: PAGE } : { after, limit: PAGE },
					ctx,
				);
				rows.push(...answer.rows);
				after = answer.next;
				if (after === undefined || !current) break;
			}
			return cardsOf(rows);
		};
		// In a microtask: a render that is replaced at once sends nothing.
		queueMicrotask(() => {
			if (!current) return;
			void overlap(read).then((reply) => {
				if (!current) return;
				if (reply.kind === "done") setCards(reply.value);
				setFailure(reply.kind === "done" ? undefined : { attempt, error: reply.error });
			});
		});
		return () => {
			current = false;
		};
	}, [held, revision, connected, overlap, attempt]);
	const holdFailed = hold.kind === "failed";
	const retry = useCallback(() => (holdFailed ? setRetaking(true) : setAttempt((before) => before + 1)), [holdFailed]);
	const error = hold.kind === "failed" ? hold.error : failure?.attempt === attempt ? failure.error : undefined;
	const gone = hold.kind === "unavailable";
	return useMemo(() => {
		if (gone) return { kind: "unavailable" };
		if (error !== undefined) return { kind: "failed", error, retry };
		return cards === undefined ? { kind: "loading" } : { kind: "ready", cards, connected };
	}, [gone, error, retry, cards, connected]);
}

const PutAside = plugin("aviral.infinitary").pageSlot<readonly RequestId[]>("put-aside", { initial: [] });

/** The cards the captain put aside, until they bring them back or reload the page. */
export function usePutAside() {
	return usePageSlot(PutAside);
}

/** Which card shows, and the order it was picked in. */
export type Seat = { readonly current: RequestId | undefined; readonly order: readonly RequestId[] };

/**
 * `seat` over the cards as they are now, `order`: the card that shows stays while it is there, wherever a new one
 * lands. Once it is gone (answered, put aside, withdrawn) the next one of the old order shows, else the first. The
 * same object if nothing changed.
 */
export function reseat(seat: Seat, order: readonly RequestId[]): Seat {
	const { current } = seat;
	if (current !== undefined && order.includes(current))
		return order.length === seat.order.length && order.every((id, at) => id === seat.order[at])
			? seat
			: { current, order };
	if (current === undefined && order.length === 0) return seat;
	const was = current === undefined ? -1 : seat.order.indexOf(current);
	const next = was < 0 ? undefined : seat.order.slice(was + 1).find((id) => order.includes(id));
	return { current: next ?? order[0], order };
}
