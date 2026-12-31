// The Infinitary card: a task's key, the ask, the evidence and the actions, with one reply that goes with the action
// picked. One component for the request's form (the transcript, the Inbox: `requestForm`) and for the deck, which
// draws the same form. A card with no actions is a note, acknowledged with one button.
//
// The body is HTML an agent wrote. This page is signed in as the captain, so a script or an `onerror` in it could
// answer for them: the body is parsed in an inert document and only known elements with known attributes are drawn.

import { Button, Chip, Heading, Prose, Stack, Text, TextArea } from "@earendil-works/elanor-react";
import { ErrorLine, namedContext, plugin, useMessages, usePageSlot } from "@earendil-works/pi-roam/v1/web";
import { createElement, Fragment, type ReactNode, useContext, useId, useMemo } from "react";
import type { CardAnswer, CardInput } from "./contract.ts";
import styles from "./infinitary.module.css";
import { infinitaryPlugin } from "./plugin.ts";
import { webMessages } from "./web-messages.ts";

const webPlugin = plugin("aviral.infinitary");

/** What the captain typed on a card and did not send yet, per card, for the page's life. */
const ReplyDraft = webPlugin.pageSlot<string>("reply-draft", { initial: "" });

/** Whether the deck draws the card: it needs its title there; the Inbox and the transcript draw their own above it. */
export const InDeck = namedContext<boolean>(infinitaryPlugin.id("in-deck"), false);

/** The most a reply holds (`Card`'s answer, and a decline's reason). */
const REPLY_MAX = 4000;

/** The answer a note's one button gives. */
export const NOTE_ACTION = "ok";

/** What a card draws and does. */
export type CardFormProps = {
	/** The card's request id: what its unsent reply is kept under. */
	readonly card: string;
	readonly input: CardInput;
	readonly canAnswer: boolean;
	readonly pending: boolean;
	/** The last answer was not sent. */
	readonly failed: boolean;
	/** One line that opens the whole card. */
	readonly compact: boolean;
	/** How the card settled, or none while it is open. */
	readonly settled: string | undefined;
	readonly openSheet: () => void;
	readonly onAnswer: (answer: CardAnswer) => void;
	readonly onDecline: (why?: string) => void;
};

/** A task's key, as `WEB-12`. */
export function TaskKey({ task }: { readonly task: string }) {
	return (
		<Chip.Root data-infinitary-key={task} density="compact" variant="outline">
			<Chip.Label className={styles.key}>{task}</Chip.Label>
		</Chip.Root>
	);
}

/** The card (see the file's head). */
export function CardForm(props: CardFormProps) {
	const { input, compact, openSheet, settled } = props;
	const inDeck = useContext(InDeck);
	if (compact)
		return (
			<Stack align="stretch" gap="xSmall">
				<Button className={styles.compact} data-infinitary-card-line="" hierarchy="secondary" onClick={openSheet}>
					{input.task && (
						<>
							<span className={styles.key}>{input.task}</span>
							{" · "}
						</>
					)}
					{input.title}
				</Button>
				{settled !== undefined && <Settled text={settled} />}
			</Stack>
		);
	return (
		<Stack align="stretch" data-infinitary-card="" gap="medium">
			{(input.task || inDeck) && (
				<Stack align="center" direction="row" gap="small" wrap="wrap">
					{input.task && <TaskKey task={input.task} />}
					{inDeck && (
						<Heading className={styles.text} level={2} size={4}>
							{input.title}
						</Heading>
					)}
				</Stack>
			)}
			{input.body && <CardBody html={input.body} />}
			{settled === undefined ? <CardActions {...props} /> : <Settled text={settled} />}
		</Stack>
	);
}

function Settled({ text }: { readonly text: string }) {
	return (
		<Text className={styles.text} data-infinitary-settled="" render={<output />}>
			{text}
		</Text>
	);
}

/** The reply and the actions: the default one stands out, a dangerous one is red, one that declines is quiet. */
function CardActions({ card, input, canAnswer, pending, failed, onAnswer, onDecline }: CardFormProps) {
	const { t } = useMessages(webMessages);
	const [text, setText] = usePageSlot(ReplyDraft, card);
	const details = useId();
	const reply = text.trim();
	const disabled = !canAnswer || pending;
	const answer = (action: string) => onAnswer(reply === "" ? { action } : { action, reply });
	const actions = input.actions ?? [];
	return (
		<Stack align="stretch" gap="medium">
			<TextArea
				aria-label={t("reply")}
				disabled={!canAnswer && !pending}
				maxLength={REPLY_MAX}
				onValueChange={(value) => setText(value)}
				placeholder={t("replyHint")}
				rows={2}
				value={text}
			/>
			{failed && <ErrorLine text={t("sendFailed")} />}
			<Stack align="center" direction="row" gap="small" wrap="wrap">
				{actions.length === 0 && (
					<Button disabled={disabled} hierarchy="primary" onClick={() => answer(NOTE_ACTION)}>
						{t("gotIt")}
					</Button>
				)}
				{actions.map((action) => (
					<Button
						aria-describedby={action.detail ? `${details}-${action.id}` : undefined}
						data-infinitary-action={action.id}
						disabled={disabled}
						hierarchy={action.default ? "primary" : action.declines ? "tertiary" : "secondary"}
						key={action.id}
						onClick={() => answer(action.id)}
						semantic={action.danger ? "negative" : "neutral"}
					>
						{action.label}
					</Button>
				))}
				<Button
					disabled={disabled}
					hierarchy="tertiary"
					onClick={() => (reply === "" ? onDecline() : onDecline(reply))}
				>
					{t("decline")}
				</Button>
			</Stack>
			{actions.some((action) => action.detail) && (
				<Stack align="stretch" gap="xxSmall">
					{actions.map(
						(action) =>
							action.detail && (
								<Text className={styles.secondary} id={`${details}-${action.id}`} key={action.id}>
									{`${action.label}: ${action.detail}`}
								</Text>
							),
					)}
				</Stack>
			)}
		</Stack>
	);
}

/** The body, only its known elements (see the file's head); a body with no markup keeps its line breaks. */
export function CardBody({ html }: { readonly html: string }) {
	const { nodes, plain } = useMemo(() => {
		const { body } = new DOMParser().parseFromString(html, "text/html");
		return { nodes: drawn(body), plain: body.childElementCount === 0 };
	}, [html]);
	return (
		<Prose className={plain ? `${styles.body} ${styles.plain}` : styles.body} data-infinitary-body="">
			{nodes}
		</Prose>
	);
}

/** The elements a body may have. Any other is left out and its content kept, but for `DROPPED`. */
const ELEMENTS = new Set(
	(
		"p br hr h1 h2 h3 h4 h5 h6 ul ol li dl dt dd strong em b i u s del ins mark small sub sup code pre kbd samp var " +
		"blockquote q cite abbr time table caption thead tbody tfoot tr th td a img figure figcaption details summary " +
		"div span section article header footer aside"
	).split(" "),
);

/** The elements left out with all they hold: code, frames, forms and foreign markup. */
const DROPPED = new Set(
	(
		"script style iframe frame frameset object embed template noscript svg math form input button select textarea " +
		"link meta base title audio video canvas dialog"
	).split(" "),
);

/** The elements that hold no text of their own: React refuses the white space between their children. */
const NO_TEXT = new Set("table thead tbody tfoot tr".split(" "));

/** The elements that hold nothing. */
const VOID = new Set("br hr img".split(" "));

/** The numbers and words an element keeps, by the attribute's name: React's name for it. */
const NUMBERS = { colspan: "colSpan", rowspan: "rowSpan", start: "start" } as const;
const WORDS = { title: "title", alt: "alt", datetime: "dateTime", scope: "scope" } as const;

function drawn(parent: Element): ReactNode[] {
	const noText = NO_TEXT.has(parent.localName);
	return Array.from(parent.childNodes, (node, key) => {
		if (node instanceof Text_) return noText && node.data.trim() === "" ? null : node.data;
		if (!(node instanceof Element) || DROPPED.has(node.localName)) return null;
		// biome-ignore lint/suspicious/noArrayIndexKey: a parsed body never changes, so a place in it is its identity.
		if (!ELEMENTS.has(node.localName)) return <Fragment key={key}>{drawn(node)}</Fragment>;
		if (VOID.has(node.localName)) return createElement(node.localName, { key, ...propsOf(node) });
		return createElement(node.localName, { key, ...propsOf(node) }, ...drawn(node));
	});
}

/** The DOM's `Text`: this file's `Text` is Elanor's. */
const Text_ = globalThis.Text;

/** The attributes `element` keeps: links to the web or mail, pictures it carries itself, and a few plain ones. */
function propsOf(element: Element): Record<string, unknown> {
	const props: Record<string, unknown> = {};
	for (const [name, prop] of Object.entries(WORDS)) {
		const value = element.getAttribute(name);
		if (value !== null) props[prop] = value;
	}
	for (const [name, prop] of Object.entries(NUMBERS)) {
		const value = Number.parseInt(element.getAttribute(name) ?? "", 10);
		if (value > 0 && value <= 1000) props[prop] = value;
	}
	if (element.localName === "details" && element.hasAttribute("open")) props.open = true;
	const href = element.localName === "a" ? element.getAttribute("href")?.trim() : undefined;
	if (href && /^(https?:\/\/|mailto:)/i.test(href)) {
		props.href = href;
		props.target = "_blank";
		props.rel = "noopener noreferrer";
	}
	// Only a picture in the body itself: one on the web would tell its host that the captain read the card.
	const src = element.localName === "img" ? element.getAttribute("src")?.trim() : undefined;
	if (src && /^data:image\/(png|jpeg|gif|webp);base64,/i.test(src)) props.src = src;
	return props;
}
