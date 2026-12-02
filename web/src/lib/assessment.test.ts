import { describe, expect, it } from 'vitest';
import { assessLabel, assessText, basisText, type Assessment } from './assessment';

const a = (over: Partial<Assessment>): Assessment => ({ overall: 3, scores: {}, basis: 'abstract', mine: false, stale: false, createdAt: '2026-12-02T08:00:00Z', ...over });

describe('basisText', () => {
  it('tells a preliminary assessment from one of the text, and a reader’s own', () => {
    expect(basisText(a({}))).toBe('据摘要 · 2026-12-02');
    expect(basisText(a({ basis: 'text' }))).toBe('据正文 · 2026-12-02');
    expect(basisText(a({ basis: 'text', mine: true }))).toBe('据正文（仅你可见） · 2026-12-02');
  });
});

describe('assessing the reader’s copy', () => {
  it('costs nothing on their own model', () => {
    expect(assessText({ credits: 0, own: true })).toBe('用你的自带模型评估，不扣积分');
    expect(assessText({ credits: 1.5, own: false })).toMatch(/^预计 .+ 积分$/);
  });
  it('is done again once done', () => {
    expect(assessLabel(null)).toBe('用正文评估');
    expect(assessLabel(a({}))).toBe('用正文评估');
    expect(assessLabel(a({ basis: 'text', mine: true }))).toBe('重新评估');
  });
});
