// Infinitary on the page: a task's page, the card (the request's form, in transcripts and the Inbox), the deck app with
// its tile on Home and its row in the coding app's rail, and the texts.
import { defineFacet, Translations } from "@earendil-works/pi-roam/v1";
import {
	appView,
	LayersIcon,
	type RequestFormProps,
	requestForm,
	TaskAltIcon,
	thingPage,
	useMessages,
} from "@earendil-works/pi-roam/v1/web";
import { CodingRailSections } from "@earendil-works/pi-roam/v1/web/coding";
import { homePart } from "@earendil-works/pi-roam/v1/web/home";
import { CardForm, NOTE_ACTION } from "./card-form.tsx";
import { Card, type CardAnswer, type CardInput, DeckApp, TaskKind, TaskView } from "./contract.ts";
import { DeckAppView, deckRoute } from "./deck-app.tsx";
import { DeckTile } from "./home-tile.tsx";
import { messages } from "./messages.ts";
import { infinitaryPlugin } from "./plugin.ts";
import { CARDS_SECTION } from "./rail.tsx";
import { TASK_READ, TaskScreen } from "./task-view.tsx";
import { webMessages } from "./web-messages.ts";

export default defineFacet((_host, self) => {
	thingPage(self, TaskKind, {
		title: messages.message("kindTitle"),
		icon: TaskAltIcon,
		views: [{ id: TaskView, title: messages.message("view"), area: "main", component: TaskScreen, read: TASK_READ }],
	});
	// `keepDraft`: the card stays mounted while the request is read again, so the reply's field keeps the focus.
	requestForm(self, Card, CardRequest, {
		icon: LayersIcon,
		title: messages.message("cardRequestTitle"),
		keepDraft: true,
	});
	appView(self, {
		id: DeckApp,
		title: webMessages.message("deck"),
		icon: LayersIcon,
		component: DeckAppView,
		route: deckRoute,
	});
	homePart(self, { slot: "tile", part: infinitaryPlugin.id("tile"), component: DeckTile });
	self.contribute(CodingRailSections, [CARDS_SECTION]);
	// Both catalogs at once: a facet contributes to a registry once.
	self.contribute(Translations, [...messages.translations, ...webMessages.translations]);
});

/** A card request as its form is asked for: the card, over the request's own answer and decline. */
function CardRequest(props: RequestFormProps<CardInput, CardAnswer>) {
	const { request, input, canAnswer, pending, failed, compact, openSheet, answer, decline } = props;
	return (
		<CardForm
			canAnswer={canAnswer}
			card={request}
			compact={compact}
			failed={failed}
			input={input}
			onAnswer={(value) => void answer(value)}
			onDecline={(why) => void decline(why)}
			openSheet={openSheet}
			pending={pending}
			settled={useSettled(props)}
		/>
	);
}

/** How a card settled, in words: the person's own pick and reply where they gave them. */
function useSettled({ status, mine, input }: RequestFormProps<CardInput, CardAnswer>): string | undefined {
	const { t } = useMessages(webMessages);
	switch (status) {
		case "open":
			return undefined;
		case "declined":
			return t("settledDeclined");
		case "expired":
			return t("settledExpired");
		case "closed":
			return t("settledClosed");
		case "resolved": {
			if (!mine?.action) return t("settledAnswered");
			const picked =
				input.actions?.find((action) => action.id === mine.action)?.label ??
				(mine.action === NOTE_ACTION ? t("gotIt") : mine.action);
			return mine.reply ? t("settledReplied", picked, mine.reply) : t("settledPicked", picked);
		}
	}
}
