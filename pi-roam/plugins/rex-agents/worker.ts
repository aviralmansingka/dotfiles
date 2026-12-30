import { defineFacet } from "@earendil-works/pi-roam/v1";
import { defineExtension, section } from "@earendil-works/pi-roam/v1/worker";
import { HarnessPlugins } from "@earendil-works/pi-roam/v1/worker/harness";
import { rexAgents } from "./plugin.ts";
import { agentTools, PROMPT_TEXT } from "./tools.ts";

export default defineFacet((_host, self) => {
  self.contribute(HarnessPlugins, [
    defineExtension({
      name: rexAgents.id("agent"),
      tools: agentTools(),
      sections: [section("rex-agents", () => PROMPT_TEXT)],
    }),
  ]);
});
