import { toolSwitches } from '@earendil-works/pi-roam/v1/harness';
import { files } from './plugin.ts';
export const names = ['ls', 'grep', 'find'] as const;
export const seed = 'File discovery';
export const Discovery = files.thing('tools', toolSwitches(names, seed));
