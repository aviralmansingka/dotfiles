import { defineFacet, Translations } from "@earendil-works/pi-roam/v1";
import { plugin, TerminalIcon } from "@earendil-works/pi-roam/v1/web";
import { SessionParts, sidePart, Transcript } from "@earendil-works/pi-roam/v1/web/transcript";
import { rexTheme } from "./plugin.ts";
import styles from "./theme.module.css";

const pane = plugin("rex.theme").sidePart<undefined>("transcript");
const messages = rexTheme.messages({ en: { title: "Gruvbox Material" } });

export default defineFacet((_host, self) => {
	self.contribute(Translations, messages.translations);
	self.contribute(SessionParts, [
		sidePart({
			token: pane,
			title: messages.message("title"),
			icon: TerminalIcon,
			component: ({ session, conversation }) => (
				<div className={styles.transcript}>
					<Transcript session={session} conversation={conversation} revealPlacement="side" />
				</div>
			),
		}),
	]);
});
