// The deck: the cards waiting on the captain, one at a time (the stack) or all as rows (the list). It reads only the
// signed-in person's own Inbox, so it needs no place and shows the same wherever it is opened. The card itself is the
// request's registered form (`CardForm`), so an answer goes the one way every request's does; the card that is gone
// from the Inbox makes room for the next (`reseat`).

import {
	Button,
	Chip,
	Container,
	EmptyState,
	Heading,
	Link,
	SegmentedControl,
	Stack,
	Text,
} from "@earendil-works/elanor-react";
import type { RequestId } from "@earendil-works/pi-roam/v1";
import {
	type AppProps,
	ChevronLeftIcon,
	ChevronRightIcon,
	ErrorLine,
	LayersIcon,
	NotAvailable,
	type RouteShape,
	TaskAltIcon,
	useLinks,
	useMessages,
	useRequest,
} from "@earendil-works/pi-roam/v1/web";
import { TimeAgo } from "@earendil-works/pi-roam/v1/web/sessions";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { InDeck, TaskKey } from "./card-form.tsx";
import { reseat, type Seat, usePutAside, useWaitingCards, type WaitingCard } from "./deck-data.ts";
import styles from "./infinitary.module.css";
import { webMessages } from "./web-messages.ts";

/** How the cards show: one at a time, or all as rows. */
export type DeckMode = "stack" | "list";

/** The deck's piece of the address: none is the stack, `~list` the list. */
export const deckRoute: RouteShape<DeckMode> = {
	parse: (segments) =>
		segments.length === 0
			? { value: "stack", inner: [] }
			: segments.length === 1 && segments[0] === "~list"
				? { value: "list", inner: [] }
				: undefined,
	format: (value) => (value === "list" ? ["~list"] : []),
};

/** The deck app. */
export function DeckAppView({ route }: AppProps<DeckMode>) {
	const { t } = useMessages(webMessages);
	const waiting = useWaitingCards();
	return (
		<Container>
			<Stack align="stretch" className={styles.deck} data-infinitary-deck={route.value} gap="large">
				<Stack align="center" direction="row" gap="auto" wrap="wrap">
					<Heading level={1} size={3}>
						{t("deck")}
					</Heading>
					<SegmentedControl.Root<DeckMode>
						aria-label={t("modes")}
						onValueChange={([mode]) => mode !== undefined && mode !== route.value && route.go(mode)}
						value={[route.value]}
					>
						<SegmentedControl.Item value="stack">{t("stack")}</SegmentedControl.Item>
						<SegmentedControl.Item value="list">{t("list")}</SegmentedControl.Item>
					</SegmentedControl.Root>
				</Stack>
				{waiting.kind === "loading" && <Text render={<output />}>{t("loading")}</Text>}
				{waiting.kind === "unavailable" && <NotAvailable />}
				{waiting.kind === "failed" && (
					<Stack gap="small">
						<Text>{t("failed")}</Text>
						<ErrorLine text={waiting.error} />
						<Button onClick={waiting.retry}>{t("retry")}</Button>
					</Stack>
				)}
				{waiting.kind === "ready" && (
					<>
						{!waiting.connected && (
							<Text className={styles.secondary} render={<output />}>
								{t("offline")}
							</Text>
						)}
						<Deck cards={waiting.cards} mode={route.value} onOpen={() => route.go("stack")} />
					</>
				)}
			</Stack>
		</Container>
	);
}

/** The loaded deck: which card shows is its own, so it stays from the stack to the list and back. */
function Deck({
	cards,
	mode,
	onOpen,
}: {
	readonly cards: readonly WaitingCard[];
	readonly mode: DeckMode;
	readonly onOpen: () => void;
}) {
	const { t } = useMessages(webMessages);
	const [aside, setAside] = usePutAside();
	const stack = cards.filter((card) => !aside.includes(card.request));
	const hidden = cards.length - stack.length;
	const [kept, setSeat] = useState<Seat>({ current: undefined, order: [] });
	const seat = reseat(
		kept,
		stack.map((card) => card.request),
	);
	if (seat !== kept) setSeat(seat);
	const show = (current: RequestId) => setSeat({ ...seat, current });
	if (cards.length === 0)
		return (
			<Nothing icon={<TaskAltIcon aria-hidden />} title={t("allClear")}>
				{t("allClearDetail")}
			</Nothing>
		);
	const at = stack.findIndex((card) => card.request === seat.current);
	const card = stack[at];
	return (
		<>
			{hidden > 0 && (
				<Stack align="center" direction="row" gap="small">
					<Text className={styles.secondary}>{t("asideCount", hidden)}</Text>
					<Button density="compact" hierarchy="tertiary" onClick={() => setAside([])}>
						{t("bringBack")}
					</Button>
				</Stack>
			)}
			{mode === "list" ? (
				<ul className={styles.rows}>
					{cards.map((row) => (
						<CardRow
							aside={aside.includes(row.request)}
							card={row}
							key={row.request}
							onOpen={() => {
								setAside((before) => before.filter((id) => id !== row.request));
								// Its place in the order is `reseat`'s, on the next render.
								setSeat({ ...seat, current: row.request });
								onOpen();
							}}
						/>
					))}
				</ul>
			) : card === undefined ? (
				<Nothing icon={<LayersIcon aria-hidden />} title={t("allAside")} />
			) : (
				<TopCard
					at={at}
					card={card}
					key={card.request}
					next={stack[at + 1]?.request}
					of={stack.length}
					onAside={() => setAside((before) => [...before, card.request])}
					onShow={show}
					previous={stack[at - 1]?.request}
				/>
			)}
		</>
	);
}

function Nothing({
	icon,
	title,
	children,
}: {
	readonly icon: ReactNode;
	readonly title: string;
	readonly children?: ReactNode;
}) {
	return (
		<EmptyState.Root data-infinitary-empty="">
			<EmptyState.Illustration>{icon}</EmptyState.Illustration>
			<EmptyState.Body>
				<EmptyState.Copy>
					<EmptyState.Title level={2}>{title}</EmptyState.Title>
					{children !== undefined && <EmptyState.Description>{children}</EmptyState.Description>}
				</EmptyState.Copy>
			</EmptyState.Body>
		</EmptyState.Root>
	);
}

/** A card's priority, where it is not the usual one. */
function Priority({ priority = "normal" }: { readonly priority: string | undefined }) {
	const { t } = useMessages(webMessages);
	return (
		<Chip.Root
			data-infinitary-priority={priority}
			density="compact"
			semantic={priority === "urgent" ? "negative" : priority === "high" ? "warning" : "neutral"}
			variant="soft"
		>
			<Chip.Label>{t("priority", priority)}</Chip.Label>
		</Chip.Root>
	);
}

function CardRow({
	card,
	aside,
	onOpen,
}: {
	readonly card: WaitingCard;
	readonly aside: boolean;
	readonly onOpen: () => void;
}) {
	const { t } = useMessages(webMessages);
	const { task, title, priority } = card.input;
	return (
		<li>
			<button className={styles.row} data-infinitary-row={card.request} onClick={onOpen} type="button">
				{task && <TaskKey task={task} />}
				<span className={styles.rowTitle}>{title}</span>
				{aside && <span className={styles.secondary}>{t("asideMark")}</span>}
				<Priority priority={priority} />
				<TimeAgo at={card.raisedAt} className={styles.secondary} />
			</button>
		</li>
	);
}

/** Whether a key pressed on `target` is the deck's: not one of a field, a control moved by arrows, or a sheet. */
function isDeckKey(event: KeyboardEvent): boolean {
	if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return false;
	const target = event.target instanceof Element ? event.target : null;
	if (target === null || target === document.body) return document.querySelector('[role="dialog"]') === null;
	return (
		target.closest("[data-infinitary-deck]") !== null &&
		target.closest('input, textarea, select, [contenteditable], [role="group"], [role="dialog"], pre, table') === null
	);
}

/** The card that shows, with the ways to the ones beside it (also ← and →). */
function TopCard({
	card,
	at,
	of,
	previous,
	next,
	onShow,
	onAside,
}: {
	readonly card: WaitingCard;
	readonly at: number;
	readonly of: number;
	readonly previous: RequestId | undefined;
	readonly next: RequestId | undefined;
	readonly onShow: (card: RequestId) => void;
	readonly onAside: () => void;
}) {
	const { t } = useMessages(webMessages);
	const links = useLinks();
	const state = useRequest(card.request);
	const frame = useRef<HTMLElement>(null);
	// An answer takes the pressed button away with its card. Keep the keyboard in the deck.
	useEffect(() => {
		if (document.activeElement === document.body) frame.current?.focus({ preventScroll: true });
	}, []);
	useEffect(() => {
		const onKey = (event: KeyboardEvent) => {
			const to = event.key === "ArrowLeft" ? previous : event.key === "ArrowRight" ? next : undefined;
			if (to === undefined || !isDeckKey(event)) return;
			event.preventDefault();
			onShow(to);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [previous, next, onShow]);
	const { shown: view } = state;
	const session = view?.conversation?.session;
	const form = state.renderForm();
	return (
		<Stack align="stretch" gap="medium">
			<section
				aria-label={card.input.title}
				className={at + 1 < of ? `${styles.card} ${styles.more}` : styles.card}
				data-infinitary-top={card.request}
				ref={frame}
				tabIndex={-1}
			>
				<Stack align="stretch" gap="medium">
					<Stack align="center" direction="row" gap="small" wrap="wrap">
						<Priority priority={card.input.priority} />
						<Text className={styles.secondary}>
							{view && `${view.asker} · `}
							<TimeAgo at={card.raisedAt} />
						</Text>
						{session !== undefined && (
							<Link href={links.href({ kind: "workspace", workspace: session })}>{t("openSession")}</Link>
						)}
					</Stack>
					{state.unavailable ? (
						<Text>{t("cardGone")}</Text>
					) : state.failed ? (
						<Stack gap="small">
							<ErrorLine text={t("cardFailed")} />
							<Button onClick={state.retry}>{t("retry")}</Button>
						</Stack>
					) : form !== null ? (
						<InDeck value={true}>{form}</InDeck>
					) : (
						<Text render={<output />}>
							{t(view === undefined ? "loadingCard" : state.supported ? "sending" : "cardUnsupported")}
						</Text>
					)}
				</Stack>
			</section>
			<Stack align="center" direction="row" gap="auto" wrap="wrap">
				<Stack align="center" direction="row" gap="small">
					<Button
						disabled={previous === undefined}
						hierarchy="tertiary"
						iconStart={<ChevronLeftIcon />}
						onClick={() => previous !== undefined && onShow(previous)}
					>
						{t("previous")}
					</Button>
					<Text className={styles.secondary} data-infinitary-position="" render={<output />}>
						{t("position", at + 1, of)}
					</Text>
					<Button
						disabled={next === undefined}
						hierarchy="tertiary"
						iconEnd={<ChevronRightIcon />}
						onClick={() => next !== undefined && onShow(next)}
					>
						{t("next")}
					</Button>
				</Stack>
				<Button hierarchy="tertiary" onClick={onAside}>
					{t("putAside")}
				</Button>
			</Stack>
		</Stack>
	);
}
