import { describe, expect, it } from 'vitest';
import { failedUnitLabel } from '@/lib/translated-doc';

// Seam: failedUnitLabel in translated-doc.ts (pure label helper used by compare & translated views).
// Catches: displaying specific failure reasons (key/quota/misaligned) on failed units and falling back
// cleanly when error is absent.
describe('failedUnitLabel', () => {
  it('shows failure reason when error code is present', () => {
    expect(failedUnitLabel('api_invalid_key')).toBe('未能翻译：外接翻译 API 的 key 无效，请检查设置后重试');
    expect(failedUnitLabel('api_quota')).toBe('未能翻译：外接翻译 API 额度已用完，请检查账户额度后重试');
    expect(failedUnitLabel('api_no_key')).toBe('未能翻译：还没有填写外接翻译 API 的 key，请在「我的」页面配置后重试');
    expect(failedUnitLabel('misaligned')).toBe('未能翻译：译文和原文的句子对不上');
  });

  it('falls back to plain label when error is empty or omitted', () => {
    expect(failedUnitLabel(undefined)).toBe('未能翻译');
    expect(failedUnitLabel('')).toBe('未能翻译');
  });
});
