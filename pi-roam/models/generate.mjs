import { readFileSync } from 'node:fs';
import { MODELS, OPENGATEWAY_BASE_URL } from '../../pi/.pi/agent/extensions/opengateway.ts';

const astra = 'gpt-6.3-astra';
const sol = 'gpt-6.2-sol';
const cycle = [
  ['openai', astra],
  ['claude-code', 'claude-opus-5-5'],
  ['openai', sol],
  ...MODELS.map(({ id }) => ['opengateway', id]),
].map(([provider, model]) => ({ provider, model, thinking: 'high' }));

function config(fast) {
  const openai = {
    models: [{
      id: astra, name: 'GPT-6.3 Astra', api: 'openai-responses', reasoning: true,
      input: ['text', 'image'], contextWindow: 272000, maxTokens: 128000,
      thinkingLevelMap: { off: null, minimal: null, low: 'low', medium: 'medium', high: 'high', xhigh: 'xhigh', max: 'max' },
      cost: { input: 8, output: 40, cacheRead: 0.4, cacheWrite: 10 },
      compat: { supportsStrictMode: true },
    }],
  };
  if (fast) {
    const priority = { samplingParams: { service_tier: 'priority' } };
    openai.modelOverrides = { [astra]: priority, [sol]: priority };
  }
  return { providers: {
    openai,
    opengateway: {
      baseUrl: OPENGATEWAY_BASE_URL, api: 'openai-completions', authHeader: true,
      apiKey: '$OPENGATEWAY_API_KEY', models: MODELS,
    },
  } };
}

function next({ pins, rows, current }) {
  const choices = cycle.map(choice => ({ ...choice, provider: pins[choice.provider] }));
  const start = choices.findIndex(({ provider, model }) => provider && provider === current?.provider && model === current.model);
  for (let i = 1; i <= choices.length; i++) {
    const choice = choices[(start + i) % choices.length];
    if (!choice.provider) continue;
    const row = rows.find(row => row.provider === choice.provider);
    if (row?.models.some(m => m.model === choice.model && m.thinkingLevels.includes('high'))) return choice;
  }
  throw Error('No pinned provider offers a cycle model at high');
}

const [mode, ...extra] = process.argv.slice(2);
if (extra.length || ![undefined, '--fast', '--cycle', '--next'].includes(mode)) {
  throw Error('Usage: node pi-roam/models/generate.mjs [--fast | --cycle | --next < {pins,rows,current}]');
}
const result = mode === '--cycle' ? cycle : mode === '--next' ? next(JSON.parse(readFileSync(0, 'utf8'))) : config(mode === '--fast');
console.log(JSON.stringify(result, null, 2));
