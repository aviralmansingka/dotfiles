import { toolSwitches } from "@earendil-works/pi-roam/v1/harness";
import { rex } from "./plugin.ts";

export const names = ["web_search", "web_fetch", "python", "chrome_launch", "chrome_eval", "chrome_screenshot"] as const;
export const seed = "Rex tools";
export const RexTools = rex.thing("tools", toolSwitches(names, seed));
