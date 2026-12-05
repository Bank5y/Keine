import { describe, expect, it } from 'vitest';
import {
  DEFAULT_ANALYSIS_SETTINGS,
  loadDialogueToggles,
  resolveAskToggles,
  resolveToggle,
  saveDialogueToggles,
  type ModelCapability,
} from '@/lib/run-toggles';

const fullCap: ModelCapability = { webSearch: true, thinking: true, modelName: 'DeepSeek/deepseek-chat', source: 'site' };
const noThinkCap: ModelCapability = {
  webSearch: true,
  thinking: false,
  thinkingReason: '当前生效模型不支持思考',
  modelName: 'OpenAI/gpt-4.1',
  source: 'site',
};
const noWebCap: ModelCapability = {
  webSearch: false,
  webSearchReason: '当前自带模型已设为不联网',
  thinking: true,
  modelName: 'claude-sonnet-4-6',
  source: 'own',
};

describe('run-toggles (#308)', () => {
  it('clamps desired toggle by model capability', () => {
    expect(resolveToggle(true, true)).toBe(true);
    expect(resolveToggle(true, false)).toBe(false);
    expect(resolveToggle(false, true)).toBe(false);
  });

  it('inherits personal settings for inquiry and tracks temporary overrides without mutating personal defaults', () => {
    const personal = { webSearch: true, thinking: false };
    const inherited = resolveAskToggles(personal, {}, fullCap);
    expect(inherited.webSearch).toBe(true);
    expect(inherited.thinking).toBe(false);
    expect(inherited.webOverridden).toBe(false);
    expect(inherited.thinkOverridden).toBe(false);

    const overridden = resolveAskToggles(personal, { webSearch: false, thinking: true }, fullCap);
    expect(overridden.webSearch).toBe(false);
    expect(overridden.thinking).toBe(true);
    expect(overridden.webOverridden).toBe(true);
    expect(overridden.thinkOverridden).toBe(true);
    expect(personal).toEqual({ webSearch: true, thinking: false });
  });

  it('disables and clamps unsupported capabilities with reasons', () => {
    const res = resolveAskToggles({ webSearch: true, thinking: true }, { webSearch: true, thinking: true }, noThinkCap);
    expect(res.webSearch).toBe(true);
    expect(res.thinking).toBe(false);
    expect(res.canThink).toBe(false);
    expect(res.thinkReason).toBe('当前生效模型不支持思考');

    const res2 = resolveAskToggles(DEFAULT_ANALYSIS_SETTINGS, {}, noWebCap);
    expect(res2.webSearch).toBe(false);
    expect(res2.canWeb).toBe(false);
    expect(res2.webReason).toBe('当前自带模型已设为不联网');
  });

  it('persists dialogue toggles in storage with safe fallback', () => {
    const mem = new Map<string, string>();
    const storage = {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => { mem.set(k, v); },
    };
    expect(loadDialogueToggles(storage)).toEqual({ webSearch: true, thinking: false });
    saveDialogueToggles({ webSearch: false, thinking: true }, storage);
    expect(loadDialogueToggles(storage)).toEqual({ webSearch: false, thinking: true });
  });
});
