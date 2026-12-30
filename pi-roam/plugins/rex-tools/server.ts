import { defineFacet } from "@earendil-works/pi-roam/v1";
import { switchesValue } from "@earendil-works/pi-roam/v1/harness";
import { serveToolSwitches } from "@earendil-works/pi-roam/v1/server/harness";
import { names, RexTools } from "./contract.ts";
import { rex } from "./plugin.ts";

const switches = rex.thingValue(RexTools, "switches", {
	...switchesValue(names),
	version: 2,
	migrate(old) {
		if (!Array.isArray(old)) throw Error("Invalid Rex tool switches");
		return old.filter((key): key is string => typeof key === "string" && key !== "python");
	},
});

export default defineFacet((host) => {
	serveToolSwitches(host, RexTools, names, switches);
});
