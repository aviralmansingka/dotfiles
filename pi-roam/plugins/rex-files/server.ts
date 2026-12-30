import { defineFacet } from '@earendil-works/pi-roam/v1';
import { switchesValue } from '@earendil-works/pi-roam/v1/harness';
import { serveToolSwitches } from '@earendil-works/pi-roam/v1/server/harness';
import { names, Discovery } from './contract.ts';
import { files } from './plugin.ts';
const switches = files.thingValue(Discovery, 'switches', switchesValue(names));
export default defineFacet(host => { serveToolSwitches(host, Discovery, names, switches); });
