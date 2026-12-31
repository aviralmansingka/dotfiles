// The plugin on a session's worker: the task kind's tools (`aviral__infinitary__task__create`, `__update`, `__list`),
// and the first mate's and the crew's tools with the Infinitary protocol, installed in every session.

import { defineFacet } from "@earendil-works/pi-roam/v1";
import { defineExtension, section } from "@earendil-works/pi-roam/v1/worker";
import { HarnessPlugins, thingTools } from "@earendil-works/pi-roam/v1/worker/harness";
import { TaskKind } from "./contract.ts";
import { infinitaryPlugin } from "./plugin.ts";
import { CARD_GATE, crewTools, PROMPT_TEXT, taskTools } from "./tools.ts";

export default defineFacet((_host, self) => {
	thingTools(self, TaskKind, {
		description: "Infinitary tasks: units of work with keys such as WEB-12, their status, crewmate and working copy.",
		tools: ({ here }) => taskTools(here),
	});
	self.contribute(HarnessPlugins, [
		defineExtension({
			name: infinitaryPlugin.id("agent"),
			tools: crewTools(),
			hooks: [CARD_GATE],
			sections: [section("infinitary", () => PROMPT_TEXT)],
		}),
	]);
});
