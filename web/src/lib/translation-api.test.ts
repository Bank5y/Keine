import { describe, expect, it } from 'vitest';
import {
  activeSummaryText, apiSaveBody, canSaveAPIForm, formForProvider,
  type TranslationAPIState,
} from '@/lib/translation-api';

const sampleState: TranslationAPIState = {
  masterKey: true,
  activeProvider: 'deepl',
  providers: {
    deepl: { provider: 'deepl', displayName: 'DeepL', configured: true, keyLast4: '8:fx', secretLast4: '', deeplTier: 'free', region: '' },
    google: { provider: 'google', displayName: 'Google 翻译', configured: false, keyLast4: '', secretLast4: '', region: '' },
    microsoft: { provider: 'microsoft', displayName: '微软 Translator', configured: false, keyLast4: '', secretLast4: '', region: '' },
    youdao: { provider: 'youdao', displayName: '有道智云', configured: true, keyLast4: '1234', secretLast4: '5678', region: '' },
  },
};

describe('translation API settings helpers', () => {
  it('builds form state from saved provider metadata without plaintext keys', () => {
    expect(formForProvider(sampleState, 'deepl')).toEqual({
      provider: 'deepl', key: '', secret: '', deeplTier: 'free', region: '',
    });
    expect(formForProvider(sampleState, 'microsoft')).toEqual({
      provider: 'microsoft', key: '', secret: '', deeplTier: 'free', region: '',
    });
  });

  it('requires keys only when not yet configured', () => {
    expect(canSaveAPIForm(sampleState, formForProvider(sampleState, 'deepl'))).toBe(true);
    expect(canSaveAPIForm(sampleState, formForProvider(sampleState, 'google'))).toBe(false);
    expect(canSaveAPIForm(sampleState, { ...formForProvider(sampleState, 'google'), key: 'goog-key' })).toBe(true);
    expect(canSaveAPIForm(sampleState, { provider: 'youdao', key: 'app-id', secret: '', deeplTier: 'free', region: '' })).toBe(true);
    const noYoudao: TranslationAPIState = {
      ...sampleState,
      providers: { ...sampleState.providers, youdao: { ...sampleState.providers.youdao, configured: false, keyLast4: '', secretLast4: '' } },
    };
    expect(canSaveAPIForm(noYoudao, { provider: 'youdao', key: 'app-id', secret: '', deeplTier: 'free', region: '' })).toBe(false);
    expect(canSaveAPIForm(noYoudao, { provider: 'youdao', key: 'app-id', secret: 'sec', deeplTier: 'free', region: '' })).toBe(true);
    expect(canSaveAPIForm({ ...sampleState, masterKey: false }, { provider: 'google', key: 'k', secret: '', deeplTier: 'free', region: '' })).toBe(false);
  });

  it('serializes save payloads cleanly per provider', () => {
    expect(apiSaveBody({ provider: 'deepl', key: ' k ', secret: 'ignored', deeplTier: 'pro', region: 'eastasia' }))
      .toEqual({ provider: 'deepl', key: 'k', deeplTier: 'pro' });
    expect(apiSaveBody({ provider: 'microsoft', key: 'k', secret: '', deeplTier: 'free', region: ' eastasia ' }))
      .toEqual({ provider: 'microsoft', key: 'k', region: 'eastasia' });
    expect(apiSaveBody({ provider: 'youdao', key: 'id', secret: 'sec', deeplTier: 'free', region: '' }))
      .toEqual({ provider: 'youdao', key: 'id', secret: 'sec' });
  });

  it('summarizes active provider status for the user', () => {
    expect(activeSummaryText(sampleState)).toBe('当前生效：DeepL（Free · 末 4 位 8:fx）');
    expect(activeSummaryText({ ...sampleState, activeProvider: '' })).toBe('尚未保存可用的外接翻译服务商');
  });
});
