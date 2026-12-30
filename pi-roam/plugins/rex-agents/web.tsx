import { defineFacet } from "@earendil-works/pi-roam/v1";
import { Components, componentOf } from "@earendil-works/pi-roam/v1/web";
import { SubagentsBar } from "@earendil-works/pi-roam/v1/web/subagents";
import { LiveSubagentsBar } from "./live.tsx";

export default defineFacet((_host, self) => {
  self.contribute(Components, [componentOf(SubagentsBar, LiveSubagentsBar, { replaces: true })]);
});
