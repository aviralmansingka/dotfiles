import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { resolveJiti } from './test-lib/jiti.mjs';

const temp = mkdtempSync(join(tmpdir(), 'pi-model-policy-'));
const { createJiti } = createRequire(import.meta.url)(resolveJiti().jitiPath);
try {
  const agentStub = join(temp, 'agent.cjs');
  const providersStub = join(temp, 'providers.cjs');
  writeFileSync(agentStub, `exports.getAgentDir = () => ${JSON.stringify(temp)};`);
  writeFileSync(providersStub, `exports.getBuiltinProviders = () => ['google-ai-ultra'];
    exports.builtinProviders = () => ['anthropic', 'openai', 'openai-codex', 'radius', 'fireworks', 'google']
      .map(id => ({ id, auth: { oauth: { name: id, isSubscription: true }, apiKey: {} },
        getModels: () => [{ id: 'gpt-6.3-astra' }, { id: 'gpt-6.2-sol' }],
        filterAllModels: models => models.filter(model => model.type !== 'classifier') }));`);
  const jiti = createJiti(import.meta.url, { alias: {
    '@earendil-works/pi-coding-agent': agentStub,
    '@earendil-works/pi-ai/providers/all': providersStub,
  } });
  const policy = jiti('./model-policy.ts').default;
  const configured = JSON.parse(readFileSync(new URL('../models.json', import.meta.url), 'utf8')).providers;
  const write = providers => writeFileSync(join(temp, 'models.json'),
    typeof providers === 'string' ? providers : JSON.stringify({ providers }));
  const subscription = { oauth: { name: 'openai', isSubscription: true } };
  let refreshes = 0;
  const gateway = { id: 'opengateway', auth: { apiKey: {} }, getModels: () => [],
    stream() {}, streamSimple() {}, refreshModels: async () => { refreshes++; } };
  const fixture = (config, error) => {
    write(config);
    const registrations = [];
    const handlers = new Map();
    const notifications = [];
    const providers = new Map([['opengateway', gateway]]);
    const refresh = () => providers.get('opengateway').refreshModels({});
    policy({
      registerProvider: (...args) => {
        registrations.push(args);
        if (typeof args[0] === 'object') providers.set(args[0].id, args[0]);
      },
      on: (name, handler) => handlers.set(name, handler),
    });
    const legacy = () => registrations.filter(([id]) => typeof id === 'string');
    const start = () => handlers.get('session_start')({}, {
      modelRegistry: {
        getProvider: id => providers.get(id),
        getError: () => error,
        refresh: async options => { assert.equal(options.allowNetwork, false); await refresh(); },
      },
      ui: { notify: (...args) => notifications.push(args) },
    });
    return { registrations, legacy, notifications, providers, start, refresh };
  };

  const { registrations, legacy, notifications, providers, start, refresh } = fixture(configured);
  const retired = ['google-ai-ultra', 'anthropic', 'openai-codex', 'radius', 'fireworks', 'google'];
  const openai = providers.get('openai');
  assert.deepEqual(openai.auth, subscription);
  assert.deepEqual(openai.getModels().map(model => model.id), ['gpt-6.3-astra', 'gpt-6.2-sol']);
  assert.deepEqual(openai.filterAllModels([{ type: 'classifier' }]), []);
  assert.deepEqual(legacy(), [], 'no model overlays for unconfigured providers');
  assert.equal(registrations.length, retired.length + 1);
  for (const id of retired) {
    const guard = providers.get(id);
    assert.deepEqual(guard.auth, {});
    assert.deepEqual(guard.getModels(), []);
    assert.deepEqual(guard.getAllModels(), []);
    assert.deepEqual(guard.filterModels([{}]), []);
    assert.deepEqual(guard.filterAllModels([{}]), []);
  }
  await start();
  assert.equal(registrations.length, retired.length + 2, 'only the gateway hook needs a new registration');
  assert(!providers.has('claude-code'), 'only the plugin may register Claude Code');
  assert.deepEqual(providers.get('anthropic').getModels(), [], 'no fallback without plugin');
  assert.deepEqual(notifications, []);
  assert.equal(providers.get('openai'), openai);
  assert.deepEqual(providers.get('opengateway'), { ...gateway, refreshModels: providers.get('opengateway').refreshModels });
  assert.equal(refreshes, 1, 'delegate gateway refresh');
  const local = { api: 'openai-completions', baseUrl: 'https://fixture.invalid', apiKey: 'offline', models: [{ id: 'test-model' }] };
  const endpoint = { api: 'openai-responses', baseUrl: 'https://api.openai.com/v1' };
  write({ openai: { ...endpoint, models: [{ ...configured.openai.models[0], ...endpoint }],
    modelOverrides: { 'gpt-6.3-astra': { contextWindow: 272000 } } }, anthropic: local, nace: local, 'custom-local': local });
  await refresh();
  assert.deepEqual(notifications, []);
  assert.deepEqual(legacy().slice(-2), [['nace', { models: [] }], ['custom-local', { models: [] }]]);
  const count = registrations.length;
  await refresh();
  assert.equal(registrations.length, count, 'repeat refresh does not register again');
  write({ openai: { apiKey: 'offline' } });
  await refresh();
  assert.deepEqual(registrations.at(-1), ['openai', { models: [] }]);
  assert.equal(notifications.length, 1);
  write({ ...configured, 'another-local': local });
  await refresh();
  assert.deepEqual(legacy().slice(-2), [['another-local', { models: [] }], ['openai', { models: [] }]]);
  assert.equal(notifications.length, 1, 'invalid OpenAI configuration stays blocked until reload');

  const blocked = async (config, error) => {
    const run = fixture(config, error);
    await run.start();
    assert.deepEqual(run.legacy().at(-1), ['openai', { models: [] }], JSON.stringify(config));
    assert.deepEqual(run.providers.get('openai').getAllModels(), []);
    assert.equal(run.notifications.length, 1);
    assert.equal(run.notifications[0][1], 'error');
    return run;
  };
  for (const field of [{ apiKey: 'offline' }, { oauth: 'radius' }, { authHeader: false }, { headers: {} },
    { baseUrl: 'https://api.openai.com/v1/' }, { api: 'openai-completions' }]) {
    await blocked({ openai: { ...endpoint, ...field } });
    await blocked({ openai: { models: [{ id: 'gpt-6.3-astra', ...field }] } });
    await blocked({ openai: { modelOverrides: { 'gpt-6.3-astra': field } } });
  }
  await blocked('{');
  await blocked({ openai: { models: 'bad' } }, 'schema error');
  const repaired = await blocked(configured, 'runtime error');
  write({ ...configured, 'new-local': local });
  await repaired.refresh();
  assert.deepEqual(repaired.legacy().slice(-2), [['new-local', { models: [] }], ['openai', { models: [] }]]);
  assert.equal(repaired.notifications.length, 1);
  console.log('model-policy.test.mjs: retired catalogs, ChatGPT OAuth only, metadata, unsafe overrides and refresh masks passed');
} finally {
  rmSync(temp, { recursive: true, force: true });
}
