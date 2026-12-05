import { describe, expect, it } from 'vitest';
import {
  chooseFormat,
  chooseProvider,
  createModelDraftRow,
  draftRowToPayload,
  extractProviderPrefix,
  keepRoute,
  lookupModelDefault,
  mapBatchFailures,
  searchLabel,
  searchRoutes,
  selectDraftRowModel,
  type Format,
  type Preset,
} from '@/lib/provider';

const deepseek: Preset = { id: 'deepseek', name: 'DeepSeek', format: 'openai', baseUrl: 'https://api.deepseek.com', displayName: 'DeepSeek' };
const presets = [deepseek];
const empty = { provider: '', baseUrl: '', displayName: '' };
const formats: Format[] = [{ id: 'openai', name: 'OpenAI 兼容', baseUrl: '' }, { id: 'anthropic', name: 'Anthropic Messages', baseUrl: 'https://api.anthropic.com' }];

describe('chooseProvider', () => {
  it('fills in the address and display name of the chosen provider', () => {
    expect(chooseProvider(empty, 'deepseek', presets)).toEqual({ provider: 'deepseek', baseUrl: 'https://api.deepseek.com', displayName: 'DeepSeek' });
  });

  it('keeps what the admin typed', () => {
    const typed = { provider: '', baseUrl: 'https://gateway.example/v1', displayName: '我的 DeepSeek' };
    expect(chooseProvider(typed, 'deepseek', presets)).toEqual({ ...typed, provider: 'deepseek' });
  });

  it('takes the preset back out when the provider is unset', () => {
    const chosen = chooseProvider(empty, 'deepseek', presets);
    expect(chooseProvider(chosen, '', presets)).toEqual(empty);
    const edited = { ...chosen, displayName: 'DeepSeek Flash' };
    expect(chooseProvider(edited, '', presets)).toEqual({ provider: '', baseUrl: '', displayName: 'DeepSeek Flash' });
  });
});

describe('chooseFormat', () => {
  const openai = { ...empty, format: 'openai' };

  it('switches the format, fills in its address and drops a provider of another', () => {
    const ds = { ...chooseProvider(openai, 'deepseek', presets), searchRoute: 'deepseek' as const };
    expect(chooseFormat(ds, 'anthropic', formats, presets)).toEqual({ format: 'anthropic', provider: '', baseUrl: 'https://api.anthropic.com', displayName: 'DeepSeek', searchRoute: '' });
  });

  it('keeps an address the admin typed, and takes the default back out', () => {
    const typed = { ...openai, baseUrl: 'https://gateway.example', searchRoute: 'off' as const };
    expect(chooseFormat(typed, 'anthropic', formats, presets)).toEqual({ ...typed, format: 'anthropic' });
    const chosen = { ...chooseFormat({ ...openai, searchRoute: '' as const }, 'anthropic', formats, presets), searchRoute: 'provider' as const };
    expect(chooseFormat(chosen, 'openai', formats, presets)).toEqual({ ...openai, searchRoute: '' });
  });
});

describe('searchRoutes', () => {
  it('offers DeepSeek search only to a DeepSeek model', () => {
    expect(searchRoutes('openai', 'deepseek').map((r) => r.id)).toEqual(['', 'deepseek', 'tavily', 'off']);
    expect(searchRoutes('openai', '').map((r) => r.id)).toEqual(['', 'tavily', 'off']);
  });

  it('offers the provider route only to an Anthropic model', () => {
    expect(searchRoutes('anthropic', '').map((r) => r.id)).toEqual(['', 'provider', 'tavily', 'off']);
  });

  it('says what leaving the route to resolve gives', () => {
    expect(searchRoutes('openai', 'deepseek')[0].label).toBe('自动（DeepSeek 搜索和抓取）');
    expect(searchRoutes('openai', '')[0].label).toBe('自动（Tavily, 需要站点的 Tavily key）');
    expect(searchRoutes('anthropic', '')[0].label).toBe('自动（服务商自带搜索和抓取）');
  });
});

describe('keepRoute', () => {
  it('drops a route the new format or provider does not offer', () => {
    expect(keepRoute('deepseek', 'openai', '')).toBe('');
    expect(keepRoute('deepseek', 'openai', 'deepseek')).toBe('deepseek');
    expect(keepRoute('off', 'openai', '')).toBe('off');
    expect(keepRoute('provider', 'openai', '')).toBe('');
    expect(keepRoute('provider', 'anthropic', '')).toBe('provider');
  });
});

describe('searchLabel', () => {
  it('names what a model searches with now, or that it has no route', () => {
    expect(searchLabel({ search: 'deepseek', searchReady: true })).toBe('DeepSeek 搜索和抓取');
    expect(searchLabel({ search: 'tavily', searchReady: true })).toBe('Tavily 搜索');
    expect(searchLabel({ search: 'off', searchReady: true })).toBe('不联网');
    expect(searchLabel({ search: 'provider', searchReady: true })).toBe('服务商自带搜索和抓取');
    expect(searchLabel({ search: 'tavily', searchReady: false })).toBe('没有搜索路线');
  });
});

describe('openai_responses and batch model draft helpers (#306)', () => {
  const openaiPreset: Preset = {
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
  };

  it('offers provider search route for openai_responses', () => {
    expect(searchRoutes('openai_responses', 'openai').map((r) => r.id)).toEqual(['', 'provider', 'tavily', 'off']);
    expect(searchRoutes('openai_responses', '')[0].label).toBe('自动（服务商自带搜索和抓取）');
  });

  it('matches catalog defaults by exact ID or dated prefix', () => {
    expect(lookupModelDefault([openaiPreset], 'openai', 'gpt-5.4')?.contextWindow).toBe(1050000);
    expect(lookupModelDefault([openaiPreset], 'openai', 'gpt-5.4-2026-03-01')?.supportsThinking).toBe(true);
    expect(lookupModelDefault([openaiPreset], 'openai', 'unknown-model')).toBeNull();
  });

  it('creates draft row with provider/model displayName and defaults untouched rates to 0 in payload', () => {
    const row = createModelDraftRow('OpenAI', 'openai', 'gpt-5.4', [openaiPreset]);
    expect(row.displayName).toBe('OpenAI/gpt-5.4');
    expect(row.contextWindow).toBe('1050000');
    expect(row.maxOutput).toBe('128000');
    expect(row.supportsThinking).toBe(true);
    expect(row.officialRates?.input).toBe(2.5);

    const payload = draftRowToPayload(
      { format: 'openai_responses', provider: 'openai', baseUrl: 'https://api.openai.com/v1', key: 'sk-123' },
      row,
      [openaiPreset],
    );
    expect(payload.rates).toEqual({ input: 0, cacheRead: 0, cacheWrite: 0, output: 0, search: 0 });
    expect(payload.provider).toBe('openai');
  });

  it('clears incompatible preset provider when admin switches format for relay stations', () => {
    const row = createModelDraftRow('中转站', 'openai', 'gpt-5.4', [openaiPreset]);
    const payload = draftRowToPayload(
      { format: 'anthropic', provider: 'openai', baseUrl: 'https://relay.example', key: 'sk-1' },
      row,
      [openaiPreset],
    );
    expect(payload.provider).toBe('');
  });

  it('maps batch test failures back to draft rows by index', () => {
    const r0 = createModelDraftRow('OpenAI', 'openai', 'gpt-5.4', [openaiPreset]);
    const r1 = createModelDraftRow('OpenAI', 'openai', 'gpt-4.1', [openaiPreset]);
    const mapped = mapBatchFailures([r0, r1], [{ index: 1, model: 'gpt-4.1', displayName: 'OpenAI/gpt-4.1', message: '认证失败' }]);
    expect(mapped[0].testError).toBeUndefined();
    expect(mapped[1].testError).toBe('认证失败');
  });

  it('extracts provider prefix cleanly for edit mode and preserves custom aliases on model switch', () => {
    expect(extractProviderPrefix('OpenAI/gpt-5.4', 'gpt-5.4', 'OpenAI')).toBe('OpenAI');
    expect(extractProviderPrefix('OpenRouter/openai/gpt-5.4', 'openai/gpt-5.4', '')).toBe('OpenRouter');
    expect(extractProviderPrefix('教学主力', 'gpt-5.4', 'OpenAI')).toBe('OpenAI');

    const base = createModelDraftRow('OpenAI', 'openai', 'gpt-5.4', [openaiPreset]);
    const switched = selectDraftRowModel(base, 'gpt-4.1', 'OpenAI', 'openai', 'openai_responses', [openaiPreset]);
    expect(switched.model).toBe('gpt-4.1');
    expect(switched.displayName).toBe('OpenAI/gpt-4.1');
    expect(switched.supportsThinking).toBe(false);
    expect(switched.maxOutput).toBe('32768');

    const aliased = { ...base, displayName: '主力模型', displayNameCustomized: true };
    const switchedAliased = selectDraftRowModel(aliased, 'gpt-4.1', 'OpenAI', 'openai', 'openai_responses', [openaiPreset]);
    expect(switchedAliased.displayName).toBe('主力模型');
  });
});
