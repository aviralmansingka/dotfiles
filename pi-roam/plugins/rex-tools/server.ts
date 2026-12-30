import { defineFacet } from "@earendil-works/pi-roam/v1";
import { switchesValue } from "@earendil-works/pi-roam/v1/harness";
import { serveToolSwitches } from "@earendil-works/pi-roam/v1/server/harness";
import { names, RexTools } from "./contract.ts";
import { rex } from "./plugin.ts";

const switches = rex.thingValue(RexTools, "switches", switchesValue(names));

export default defineFacet((host) => {
	serveToolSwitches(host, RexTools, names, switches);
});
