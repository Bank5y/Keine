import { describe, expect, it } from 'vitest';
import {
  creditLine,
  emptyOwn,
  ownBody,
  ownFetchBody,
  ownForm,
  ownSearchChoices,
  ownSearchLabel,
  pickOwnProvider,
  selectOwnModel,
  switchOwnFormat,
  type OwnModel,
} from '@/lib/own-model';
import type { Format, Preset } from '@/lib/provider';

const formats: Format[] = [
  { id: 'openai', name: 'OpenAI Chat Completions', baseUrl: '' },
  { id: 'openai_responses', name: 'OpenAI Responses API', baseUrl: 'https://api.openai.com/v1' },
  { id: 'anthropic', name: 'Anthropic Messages', baseUrl: 'https://api.anthropic.com' },
];

const presets: Preset[] = [
  {
    id: 'deepseek',
    name: 'DeepSeek',
    format: 'openai',
    baseUrl: 'https://api.deepseek.com',
    displayName: 'DeepSeek',
    defaultSearchRoute: 'deepseek',
    models: [
      {
        model: 'deepseek-chat',
        contextWindow: 128000,
        maxOutput: 8192,
        searchRoute: 'deepseek',
        supportsThinking: true,
        rates: { input: 2, cacheRead: 0.2, cacheWrite: 2, output: 8, search: 0 },
      },
    ],
  },
  {
    id: 'openai',
    name: 'OpenAI',
    format: 'openai_responses',
    allowedFormats: ['openai_responses', 'openai'],
    baseUrl: 'https://api.openai.com/v1',
    displayName: 'OpenAI',
    defaultSearchRoute: 'provider',
    models: [
      {
        model: 'gpt-5.4',
        contextWindow: 1050000,
        maxOutput: 128000,
        searchRoute: 'provider',
        supportsThinking: true,
        rates: { input: 2.5, cacheRead: 0.25, cacheWrite: 0, output: 15, search: 10 },
      },
      {
        model: 'gpt-4.1',
        contextWindow: 1047576,
        maxOutput: 32768,
        searchRoute: 'provider',
        supportsThinking: false,
        rates: { input: 2, cacheRead: 0.5, cacheWrite: 0, output: 8, search: 10 },
      },
    ],
  },
  {
    id: 'anthropic',
    name: 'Anthropic',
    format: 'anthropic',
    baseUrl: 'https://api.anthropic.com',
    displayName: 'Anthropic',
    defaultSearchRoute: 'provider',
    models: [
      {
        model: 'claude-opus-4-6',
        contextWindow: 1000000,
        maxOutput: 128000,
        searchRoute: 'provider',
        supportsThinking: true,
        rates: { input: 5, cacheRead: 0.5, cacheWrite: 6.25, output: 25, search: 10 },
      },
    ],
  },
  {
    id: 'qwen',
    name: 'Qwen',
    format: 'openai',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    displayName: 'Qwen',
    defaultSearchRoute: '',
    models: [
      {
        model: 'qwen3-max',
        contextWindow: 262144,
        maxOutput: 65536,
        searchRoute: '',
        supportsThinking: true,
        rates: { input: 1.2, cacheRead: 0.24, cacheWrite: 0, output: 6, search: 0 },
      },
    ],
  },
];

describe('ownSearchChoices', () => {
  it('offers provider search for anthropic and openai_responses, deepseek search only for deepseek', () => {
    expect(ownSearchChoices('openai', '').map((c) => c.id)).toEqual(['off', 'tavily']);
    expect(ownSearchChoices('openai', 'qwen').map((c) => c.id)).toEqual(['off', 'tavily']);
    expect(ownSearchChoices('openai', 'deepseek').map((c) => c.id)).toEqual(['off', 'deepseek', 'tavily']);
    expect(ownSearchChoices('openai_responses', 'openai').map((c) => c.id)).toEqual(['off', 'provider', 'tavily']);
    expect(ownSearchChoices('anthropic', 'anthropic').map((c) => c.id)).toEqual(['off', 'provider', 'tavily']);
  });
});

describe('pickOwnProvider', () => {
  it('prefills official protocol, address, first model, context window, search route and thinking capability', () => {
    const oa = pickOwnProvider('openai', presets);
    expect(oa).toEqual({
      provider: 'openai',
      providerName: 'OpenAI',
      format: 'openai_responses',
      baseUrl: 'https://api.openai.com/v1',
      key: '',
      model: 'gpt-5.4',
      contextWindow: '1050000',
      search: 'provider',
      supportsThinking: true,
      tavilyKey: '',
    });

    // Chat-completions providers whose site default is RouteAuto ('') start offline on own models
    const qw = pickOwnProvider('qwen', presets);
    expect(qw).toMatchObject({
      provider: 'qwen',
      providerName: 'Qwen',
      format: 'openai',
      baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
      model: 'qwen3-max',
      contextWindow: '262144',
      search: 'off',
      supportsThinking: true,
    });

    const custom = pickOwnProvider('', presets);
    expect(custom).toEqual({ ...emptyOwn, providerName: '自定义' });
  });
});

describe('switchOwnFormat', () => {
  it('switches protocol, updates default address, and drops unsupported search routes', () => {
    const oa = pickOwnProvider('openai', presets);
    // OpenAI allows openai chat completions: keeps OpenAI base URL, drops provider search -> off
    const oaChat = switchOwnFormat(oa, 'openai', formats, presets);
    expect(oaChat.format).toBe('openai');
    expect(oaChat.baseUrl).toBe('https://api.openai.com/v1');
    expect(oaChat.search).toBe('off');

    // Relay station: custom base URL is preserved when switching to anthropic
    const relay = { ...oa, baseUrl: 'https://relay.example/v1', search: 'tavily' as const };
    const relayAnt = switchOwnFormat(relay, 'anthropic', formats, presets);
    expect(relayAnt.baseUrl).toBe('https://relay.example/v1');
    expect(relayAnt.search).toBe('tavily');

    // DeepSeek default URL clears when switching to anthropic -> takes anthropic default URL & drops deepseek search
    const ds = pickOwnProvider('deepseek', presets);
    const dsAnt = switchOwnFormat(ds, 'anthropic', formats, presets);
    expect(dsAnt.baseUrl).toBe('https://api.anthropic.com');
    expect(dsAnt.search).toBe('off');
  });
});

describe('selectOwnModel', () => {
  it('fills official defaults when picking a model and preserves manual tavily route for auto-route providers', () => {
    const oa = pickOwnProvider('openai', presets);
    const picked = selectOwnModel(oa, 'gpt-4.1', presets);
    expect(picked.model).toBe('gpt-4.1');
    expect(picked.contextWindow).toBe('1047576');
    expect(picked.supportsThinking).toBe(false);
    expect(picked.search).toBe('provider');

    const qwTavily = { ...pickOwnProvider('qwen', presets), search: 'tavily' as const, tavilyKey: 'tvly-1' };
    const pickedQw = selectOwnModel(qwTavily, 'qwen3-max-2026-01-01', presets);
    expect(pickedQw.search).toBe('tavily');
    expect(pickedQw.contextWindow).toBe('262144');
    expect(pickedQw.supportsThinking).toBe(true);

    // When format overrides preset (relay station), lookup falls back across all presets
    const relay = switchOwnFormat(oa, 'anthropic', formats, presets);
    const pickedClaude = selectOwnModel(relay, 'claude-opus-4-6', presets);
    expect(pickedClaude.contextWindow).toBe('1000000');
    expect(pickedClaude.search).toBe('provider');
    expect(pickedClaude.supportsThinking).toBe(true);
  });
});

describe('ownBody and ownFetchBody', () => {
  it('sends provider/model displayName, supportsThinking, omits rates, and clears incompatible provider on format override', () => {
    const oa = { ...pickOwnProvider('openai', presets), key: ' sk-oa-1 ' };
    const body = ownBody(oa, presets);
    expect(body).toEqual({
      format: 'openai_responses',
      provider: 'openai',
      baseUrl: 'https://api.openai.com/v1',
      key: 'sk-oa-1',
      model: 'gpt-5.4',
      displayName: 'OpenAI/gpt-5.4',
      contextWindow: 1050000,
      search: 'provider',
      supportsThinking: true,
      tavilyKey: '',
    });
    expect('rates' in body).toBe(false);

    // Override format to anthropic on an openai preset -> sends provider '' for relay compatibility
    const relay = { ...oa, format: 'anthropic', baseUrl: 'https://relay.example', providerName: '中转站' };
    expect(ownBody(relay, presets)).toMatchObject({
      format: 'anthropic',
      provider: '',
      displayName: '中转站/gpt-5.4',
      search: 'provider',
    });
    expect(ownFetchBody(relay, presets)).toEqual({
      format: 'anthropic',
      provider: '',
      baseUrl: 'https://relay.example',
      key: 'sk-oa-1',
    });
  });

  it('keeps tavilyKey only when search is tavily, maps empty contextWindow to null, and forwards non-positive contextWindow for server validation', () => {
    const f = { ...pickOwnProvider('qwen', presets), contextWindow: '', tavilyKey: ' tvly-999 ' };
    expect(ownBody(f, presets)).toMatchObject({ contextWindow: null, search: 'off', tavilyKey: '' });
    expect(ownBody({ ...f, contextWindow: '0' }, presets).contextWindow).toBe(0);
    expect(ownBody({ ...f, contextWindow: '-100' }, presets).contextWindow).toBe(-100);
    expect(ownBody({ ...f, search: 'tavily' }, presets)).toMatchObject({ search: 'tavily', tavilyKey: 'tvly-999' });
  });
});

describe('ownForm', () => {
  it('restores a saved own model into the form with keys blank and provider prefix extracted', () => {
    const saved: OwnModel = {
      format: 'openai_responses',
      provider: 'openai',
      baseUrl: 'https://api.openai.com/v1',
      model: 'gpt-5.4',
      displayName: '公司中转/gpt-5.4',
      contextWindow: 1050000,
      search: 'provider',
      supportsThinking: true,
      keyLast4: 'ab12',
      tavilyLast4: '',
      inUse: true,
    };
    expect(ownForm(saved, presets)).toEqual({
      provider: 'openai',
      providerName: '公司中转',
      format: 'openai_responses',
      baseUrl: 'https://api.openai.com/v1',
      key: '',
      model: 'gpt-5.4',
      contextWindow: '1050000',
      search: 'provider',
      supportsThinking: true,
      tavilyKey: '',
    });
  });
});

describe('ownSearchLabel & creditLine', () => {
  it('labels search routes and offline credit lines clearly', () => {
    expect(ownSearchLabel('off')).toBe('不联网');
    expect(ownSearchLabel('provider')).toBe('服务商自带搜索');
    expect(ownSearchLabel('deepseek')).toBe('DeepSeek 搜索');
    expect(ownSearchLabel('tavily')).toBe('Tavily 搜索');

    expect(creditLine('OpenAI/gpt-5.4（自带模型）', { enabled: true, inUse: true, offline: true })).toBe(
      'AI 生成 · OpenAI/gpt-5.4（自带模型） · 未联网',
    );
    expect(creditLine('Flash', { enabled: true, inUse: false, offline: false })).toBe('AI 生成 · Flash');
    expect(creditLine(undefined, undefined)).toBe('AI 生成 · 模型服务');
  });
});
