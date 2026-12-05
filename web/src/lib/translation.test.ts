import { describe, expect, it } from 'vitest';
import { estimateText, failureText, progress, statusText, translating, translationProgressText, updatable, type Translation } from '@/lib/translation';

const t = (over: Partial<Translation>): Translation => ({
  state: 'running', personal: false, requester: true, total: 10, done: 4, failed: 1, whole: 0, outdated: 0, sections: [], failedUnits: [], ...over,
});

describe('translation status', () => {
  it('is updatable once through with units translated the older way', () => {
    expect(updatable(t({ state: 'done', outdated: 3 }))).toBe(true);
    expect(updatable(t({ state: 'done', outdated: 0 }))).toBe(false);
    expect(updatable(t({ state: 'running', outdated: 3 }))).toBe(false);
  });
  it('keeps asking while it is queued or running', () => {
    expect(translating(t({ state: 'queued' }))).toBe(true);
    expect(translating(t({ state: 'running' }))).toBe(true);
    expect(translating(t({ state: 'paused' }))).toBe(false);
    expect(translating(t({ state: 'done' }))).toBe(false);
  });
  it('counts failed units as through', () => {
    expect(progress(t({}))).toBe(0.5);
    expect(progress(t({ total: 0, done: 0, failed: 0 }))).toBe(0);
  });
  it('says where it stands', () => {
    expect(statusText(t({}))).toBe('正在翻译 · 4 / 10 段');
    expect(statusText(t({ state: 'paused', paused: 'credits' }))).toBe('翻译已暂停：发起人今天的积分用完了 · 4 / 10 段');
    expect(statusText(t({ state: 'done', done: 9, failed: 1, whole: 2 }))).toBe('全文译文已就绪 · 共 10 段 · 2 段整段对齐 · 1 段未能翻译');
    expect(statusText(t({ state: 'done', done: 10, failed: 0 }))).toBe('全文译文已就绪 · 共 10 段');
  });
  it('tells the cost, or that the reader’s own model is free', () => {
    expect(estimateText({ credits: 1.234, own: false })).toMatch(/^预计 1\.2\d? 积分$/);
    expect(estimateText({ credits: 0, own: true })).toBe('用你的自带模型翻译，不扣积分');
    expect(estimateText({ credits: 0, own: false, api: true, provider: 'DeepL' })).toBe('用外接翻译 API（DeepL）翻译，不扣积分');
  });
  it('says why a unit failed', () => {
    expect(failureText('misaligned')).toBe('译文和原文的句子对不上');
    expect(failureText('provider_error')).toBe('模型出错');
    expect(failureText('api_no_key')).toContain('key');
    expect(failureText('api_invalid_key')).toContain('无效');
    expect(failureText('api_quota')).toContain('额度');
    expect(failureText('api_error')).toContain('外接翻译 API');
  });
  it('formats compact reader progress text with API check hint when api_* failed', () => {
    expect(translationProgressText(t({ state: 'running', done: 4, total: 10 }))).toBe('翻译中 4/10');
    expect(translationProgressText(t({ state: 'paused', done: 4, total: 10 }))).toBe('翻译已暂停 4/10');
    expect(translationProgressText(t({
      state: 'done',
      done: 9,
      failed: 1,
      failedUnits: [{ id: 'p1', section: 's1', error: 'misaligned' }],
    }))).toBe('1 段未能翻译');
    expect(translationProgressText(t({
      state: 'done',
      done: 8,
      failed: 2,
      failedUnits: [{ id: 'p1', section: 's1', error: 'api_invalid_key' }],
    }))).toBe('2 段未能翻译（请检查 key 或额度）');
    expect(translationProgressText(t({
      state: 'done',
      done: 8,
      failed: 2,
      failedUnits: [{ id: 'p1', section: 's1', error: 'api_quota' }],
    }))).toBe('2 段未能翻译（请检查 key 或额度）');
  });
});
