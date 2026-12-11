#!/usr/bin/env node
// Paths: pi/.pi/agent/extensions/claude-code.ts pi/.pi/agent/settings.json pi/.pi/agent/models.json pi/.pi/agent/extensions/model-policy.ts pi/.pi/agent/extensions/opengateway.ts
import assert from 'node:assert/strict';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { resolveJiti } from '../pi/.pi/agent/extensions/test-lib/jiti.mjs';

const agent = new URL('../pi/.pi/agent/', import.meta.url);
const settings = JSON.parse(readFileSync(new URL('settings.json', agent), 'utf8'));
const configured = JSON.parse(readFileSync(new URL('models.json', agent), 'utf8'));
const expected = [
  'openai/gpt-6.3-astra', 'claude-code/claude-opus-5-5', 'openai/gpt-6.2-sol',
  'opengateway/deepseek/deepseek-v4.1-flash-ultrafast',
  'opengateway/amazon/ergo-1.0-ultrafast',
];
const plugin = 'git:github.com/earendil-works/pi-claude-code@d5b5e04c314d3452d357174d16d10dda34daa2d2';
assert.deepEqual(settings.enabledModels, expected.map(id => `${id}:high`));
assert.equal(settings.defaultProvider, 'openai');
assert.equal(settings.defaultModel, 'gpt-6.3-astra');
assert.equal(settings.defaultThinkingLevel, 'high');
assert.deepEqual(settings.packages.find(pkg => pkg.source === plugin), { source: plugin, extensions: [] });
assert(!settings.packages.includes(plugin));
assert.deepEqual(Object.keys(configured.providers), ['openai']);
assert(settings.extensions.includes('-builtin:llama.cpp'));
assert(!settings.extensions.some(entry => entry.includes('latest-models')));
for (const name of ['claude-code', 'model-policy', 'opengateway']) assert(settings.extensions.includes(`+extensions/${name}.ts`));
console.log('model scope: five fixed IDs, Astra first at high, official Claude Code plugin pinned');

const packageDir = process.env.PI_MODEL_TEST_PACKAGE_DIR;
if (packageDir) {
  const pluginDir = process.env.PI_CLAUDE_CODE_TEST_PACKAGE_DIR;
  assert(pluginDir, 'PI_CLAUDE_CODE_TEST_PACKAGE_DIR must name the reviewed official plugin checkout');
  const { createJiti } = createRequire(import.meta.url)(resolveJiti().jitiPath);
  const temp = mkdtempSync(join(tmpdir(), 'pi-model-scope-'));
  const savedEnv = { ...process.env };
  const savedFetch = globalThis.fetch;
  try {
    const git = join(temp, 'git/github.com/earendil-works');
    mkdirSync(git, { recursive: true });
    symlinkSync(resolve(pluginDir), join(git, 'pi-claude-code'));
    const cli = join(temp, 'claude');
    const checks = () => readFileSync(join(temp, 'checks'), 'utf8').length;
    writeFileSync(cli, `#!${process.execPath}
if (process.env.ANTHROPIC_API_KEY) throw new Error('API key leaked into Claude child');
if (process.argv.slice(2).join(' ') !== 'auth status') throw new Error('Only fake login status is permitted');
require('node:fs').appendFileSync(process.env.HOME + '/checks', '1');
console.log(JSON.stringify({loggedIn:true, authMethod:'claude.ai', subscriptionType:'max'}));
`);
    chmodSync(cli, 0o755);
    for (const key of Object.keys(process.env)) delete process.env[key];
    Object.assign(process.env, { HOME: temp, PATH: temp, PI_OFFLINE: '1', PI_CODING_AGENT_DIR: temp,
      PI_CLAUDE_CODE_COMMAND: cli, ANTHROPIC_API_KEY: 'forbidden-anthropic-key', OPENAI_API_KEY: 'forbidden-openai-key' });
    globalThis.fetch = () => { throw new Error('Network is forbidden in model scope tests'); };
    const root = resolve(packageDir);
    const jiti = createJiti(import.meta.url, { alias: {
      '@earendil-works/pi-coding-agent': join(root, 'dist/config.js'),
      '@earendil-works/pi-ai/providers/all': join(root, '../pi-ai/dist/providers/all.js'),
      '@earendil-works/pi-ai': join(root, '../pi-ai/dist/index.js'),
    } });
    const load = file => import(pathToFileURL(join(root, 'dist/core', file)));
    const { ModelRuntime } = await load('model-runtime.js');
    const { ModelRegistry } = await load('model-registry.js');
    const { AuthStorage } = await load('auth-storage.js');
    const { InMemoryCodingAgentModelsStore } = await load('models-store.js');
    const { resolveModelScopeWithDiagnostics, findInitialModel } = await load('model-resolver.js');
    const modelsPath = join(temp, 'models.json');
    const custom = { api: 'openai-completions', baseUrl: 'https://fixture.invalid', apiKey: 'offline', models: [{ id: 'local-model' }] };
    const json = { providers: { ...configured.providers, 'custom-local': custom } };
    writeFileSync(modelsPath, JSON.stringify(json));
    const oauth = { type: 'oauth', access: 'offline-subscription', refresh: 'offline', expires: Date.now() + 86_400_000 };
    const credentials = AuthStorage.inMemory({ openai: oauth, anthropic: oauth,
      fireworks: { type: 'api_key', key: 'retained-fireworks' }, opengateway: { type: 'api_key', key: 'offline-gateway' } });
    const runtime = await ModelRuntime.create({ credentials, modelsPath, modelsStore: new InMemoryCodingAgentModelsStore(), allowModelNetwork: false });
    const registry = new ModelRegistry(runtime);
    const callbacks = new Map();
    const legacy = [];
    const native = [];
    const notices = [];
    let bound = false;
    const api = {
      registerProvider(...args) {
        if (bound) registry.registerProvider(...args);
        else (typeof args[0] === 'string' ? legacy : native).push(args);
      },
      registerCommand() {},
      on: (event, callback) => callbacks.set(event, callback),
    };
    for (const name of ['claude-code', 'model-policy', 'opengateway']) await jiti(new URL(`extensions/${name}.ts`, agent).pathname).default(api);
    for (const args of [...legacy, ...native]) registry.registerProvider(...args);
    await runtime.refresh({ allowNetwork: false });
    const allowed = new Set(['claude-code', 'openai', 'opengateway']);
    assert((await runtime.getAllAvailable()).every(model => allowed.has(model.provider)));
    const { scopedModels, diagnostics } = await resolveModelScopeWithDiagnostics(settings.enabledModels, runtime);
    assert.deepEqual(diagnostics, []);
    assert.deepEqual(scopedModels.map(({ model }) => `${model.provider}/${model.id}`), expected);
    assert(scopedModels.every(({ model, thinkingLevel }) => model.api !== 'pi-virtual' && thinkingLevel === 'high'));
    const startup = await findInitialModel({ scopedModels, isContinuing: false,
      defaultProvider: settings.defaultProvider, defaultModelId: settings.defaultModel,
      defaultThinkingLevel: settings.defaultThinkingLevel, modelRuntime: runtime });
    assert.equal(`${startup.model.provider}/${startup.model.id}`, expected[0]);
    assert.equal(startup.thinkingLevel, 'high');
    bound = true;
    await callbacks.get('session_start')({}, { modelRegistry: registry, ui: { notify: (...args) => notices.push(args) } });
    assert.equal(checks(), 1, 'startup shares one Claude status check across all model refreshes');
    await callbacks.get('resources_discover')({ reason: 'startup' });
    await runtime.refresh({ allowNetwork: false });
    assert.equal(checks(), 2, 'a later refresh checks Claude login again');
    assert.equal(runtime.getError(), undefined);
    assert.deepEqual(notices, []);
    assert(runtime.getAllModels().every(model => allowed.has(model.provider)));
    const opus = registry.find('claude-code', 'claude-opus-5-5');
    assert.equal(opus.api, 'claude-code-stream-json');
    assert.equal(registry.isUsingOAuth(opus), true, 'real plugin reports fake Claude Code subscription');
    assert.equal((await registry.getApiKeyAndHeaders(opus)).apiKey, 'external-process');
    const astra = registry.find('openai', 'gpt-6.3-astra');
    assert.equal(astra.api, 'openai-responses');
    assert.equal(astra.baseUrl, 'https://api.openai.com/v1');
    assert.equal(registry.isUsingOAuth(astra), true);
    assert.equal(runtime.getProvider('openai').auth.apiKey, undefined);
    assert.equal((await credentials.read('fireworks')).key, 'retained-fireworks');
    assert.equal((await credentials.read('anthropic')).type, 'oauth');
    const ergo = registry.find('opengateway', 'amazon/ergo-1.0-ultrafast');
    assert.equal(ergo.contextWindow, 1_000_000);
    assert.equal(ergo.maxTokens, 65_536);
    assert.deepEqual(ergo.input, ['text']);
    assert.equal(ergo.compat.supportsReasoningEffort, false);
    assert.equal((await registry.getApiKeyAndHeaders(ergo)).headers.Authorization, 'Bearer offline-gateway');
    await credentials.modify('openai', async () => ({ type: 'api_key', key: 'forbidden-stored-key' }));
    await runtime.refresh({ allowNetwork: false });
    assert.deepEqual(await runtime.getAvailable('openai'), []);
    assert.equal(await runtime.getAuth('openai'), undefined, 'stored and environment API keys cannot replace OAuth');
    writeFileSync(modelsPath, JSON.stringify({ providers: { ...json.providers,
      openai: { ...configured.providers.openai, headers: { Authorization: 'forbidden-header' } }, 'added-later': custom } }));
    await runtime.refresh({ allowNetwork: false });
    assert.deepEqual(runtime.getAllModels('openai'), []);
    assert.deepEqual(runtime.getAllModels('added-later'), []);
    writeFileSync(modelsPath, JSON.stringify(json));
    await runtime.refresh({ allowNetwork: false });
    assert.deepEqual(runtime.getAllModels('openai'), [], 'unsafe OpenAI overrides stay blocked until reload');
    console.log('model scope: real Pi and official plugin, fake Claude status, subscription-only OpenAI, no inference');
  } finally {
    globalThis.fetch = savedFetch;
    for (const key of Object.keys(process.env)) delete process.env[key];
    Object.assign(process.env, savedEnv);
    rmSync(temp, { recursive: true, force: true });
  }
} else {
  console.log('model scope: set PI_MODEL_TEST_PACKAGE_DIR and PI_CLAUDE_CODE_TEST_PACKAGE_DIR for offline runtime checks');
}
