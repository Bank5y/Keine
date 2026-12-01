import { describe, expect, it } from 'vitest';
import { fromTranslation, splitSenses } from '@/lib/lookup';
import type { UnitView } from '@/lib/translation-align';

const units: UnitView[] = [
  { id: 'p1', kind: 'paragraph', state: 'done', source: ['p1.s1', 'p1.s2'], sentences: [{ id: 'p1.s1', html: '一。' }, { id: 'p1.s2', html: '二。' }] },
  { id: 'p2', kind: 'paragraph', state: 'done', whole: true, source: ['p2.s1', 'p2.s2'], sentences: [{ id: 'p2', html: '整段。' }] },
  { id: 'p3', kind: 'paragraph', state: 'pending', source: ['p3.s1'], sentences: [] },
];

describe('a selection translation card', () => {
  it('folds the web senses under the rest', () => {
    expect(splitSenses([{ domain: '计', text: 'a' }, { pos: 'n.', text: 'b' }, { domain: '网络', text: 'c', web: true }]))
      .toEqual({ main: [{ domain: '计', text: 'a' }, { pos: 'n.', text: 'b' }], web: [{ domain: '网络', text: 'c', web: true }] });
  });
  it('takes a sentence from the full translation when it is there', () => {
    expect(fromTranslation(['p1.s2'], units)).toBe('二。');
    expect(fromTranslation(['p1.s1', 'p1.s2'], units)).toBe('一。二。');
    expect(fromTranslation(['p2.s1', 'p2.s2'], units)).toBe('整段。');
  });
  it('asks the model when any of it is not translated', () => {
    expect(fromTranslation(['p1.s2', 'p3.s1'], units)).toBeNull();
    expect(fromTranslation(['p1.s1'], null)).toBeNull();
    expect(fromTranslation([], units)).toBeNull();
  });
});
