import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { resolveJiti } from './test-lib/jiti.mjs';

const { createJiti } = createRequire(import.meta.url)(resolveJiti().jitiPath);
const temp = mkdtempSync(join(tmpdir(), 'pi-claude-code-'));
try {
  const stub = join(temp, 'agent.cjs');
  writeFileSync(stub, `exports.getAgentDir = () => ${JSON.stringify(temp)};`);
  const jiti = createJiti(import.meta.url, { alias: { '@earendil-works/pi-coding-agent': stub } });
  const load = jiti('./claude-code.ts').default;
  await load({ registerProvider: assert.fail });
  const src = join(temp, 'git/github.com/earendil-works/pi-claude-code/src');
  mkdirSync(src, { recursive: true });
  writeFileSync(join(src, 'index.ts'), `export default function (pi) {
    pi.registerProvider({ auth: { apiKey: { check: pi.check } } });
    pi.registerCommand('claude-code-status', {});
  }`);
  let check, discover, command;
  let attempts = 0;
  await load({
    async check() {
      if (++attempts === 1) throw new Error('interrupted');
      return attempts === 2 ? { type: 'oauth' } : undefined;
    },
    registerProvider: provider => { check = provider.auth.apiKey.check; },
    registerCommand: name => { command = name; },
    on: (event, handler) => { if (event === 'resources_discover') discover = handler; },
  });
  assert.equal(command, 'claude-code-status');
  const probe = () => check({ signal: new AbortController().signal });
  await assert.rejects(probe(), /interrupted/);
  await Promise.all(Array.from({ length: 100 }, probe));
  assert.deepEqual(await probe(), { type: 'oauth' });
  assert.equal(attempts, 2);
  discover();
  assert.deepEqual(await Promise.all([probe(), probe()]), [undefined, undefined]);
  assert.equal(attempts, 3);
  await probe();
  assert.equal(attempts, 4);
} finally {
  rmSync(temp, { recursive: true, force: true });
}
