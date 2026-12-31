// The deck in the coding app's rail: "Cards · N" while cards wait on the captain, a link to them; nothing otherwise, so
// it gives no title (the rail would draw it over nothing).
import { SideNavigation } from "@earendil-works/elanor-react";
import { homePath, LayersIcon, useLinkHref, useMessages } from "@earendil-works/pi-roam/v1/web";
import type { CodingRailSection } from "@earendil-works/pi-roam/v1/web/coding";
import { DeckApp } from "./contract.ts";
import { useWaitingCards } from "./deck-data.ts";
import styles from "./infinitary.module.css";
import { infinitaryPlugin } from "./plugin.ts";
import { webMessages } from "./web-messages.ts";

function CardsSection() {
	const { t } = useMessages(webMessages);
	const href = useLinkHref();
	const waiting = useWaitingCards();
	if (waiting.kind !== "ready" || waiting.cards.length === 0) return null;
	return (
		<SideNavigation.Root aria-label={t("deck")}>
			<SideNavigation.List>
				<SideNavigation.Item>
					<SideNavigation.Link
						className={styles.rail}
						data-infinitary-rail={waiting.cards.length}
						href={href(homePath([], DeckApp))}
						iconStart={<LayersIcon />}
					>
						{t("railCards", waiting.cards.length)}
					</SideNavigation.Link>
				</SideNavigation.Item>
			</SideNavigation.List>
		</SideNavigation.Root>
	);
}

/** The deck's row, between Pinned and Places. */
export const CARDS_SECTION: CodingRailSection = {
	slot: "body",
	part: infinitaryPlugin.id("deck"),
	order: 15,
	component: CardsSection,
};
