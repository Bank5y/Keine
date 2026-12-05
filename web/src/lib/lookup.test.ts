import { describe, expect, it } from 'vitest';
import { cardOf, creditText, fallbackNote, fromTranslation, splitSenses, type Result } from '@/lib/lookup';
import type { UnitView } from '@/lib/translation-align';

const units: UnitView[] = [
  { id: 'p1', kind: 'paragraph', state: 'done', source: ['p1.s1', 'p1.s2'], sentences: [{ id: 'p1.s1', html: '一。' }, { id: 'p1.s2', html: '二。' }] },
  { id: 'p2', kind: 'paragraph', state: 'done', whole: true, source: ['p2.s1', 'p2.s2'], sentences: [{ id: 'p2', html: '整段。' }] },
  { id: 'p3', kind: 'paragraph', state: 'pending', source: ['p3.s1'], sentences: [] },
];

describe('a selection translation card', () => {
  it('folds the web senses under the rest', () => {
    expect(splitSenses([{ domain: '计', means: ['a'] }, { pos: 'n.', means: ['b'] }, { domain: '网络', means: ['c'], web: true }]))
      .toEqual({ main: [{ domain: '计', means: ['a'] }, { pos: 'n.', means: ['b'] }], web: [{ domain: '网络', means: ['c'], web: true }] });
    expect(splitSenses(undefined)).toEqual({ main: [], web: [] });
  });
  it('heads a card by what was told of the selection', () => {
    const r = (x: Partial<Result>): Result => ({ source: 'dict', kind: 'word', found: true, dictionary: true, ...x });
    expect(cardOf(r({}))).toBe('word');
    expect(cardOf(r({ kind: 'phrase' }))).toBe('phrase');
    expect(cardOf(r({ source: 'ai', kind: 'entity', entity: { name: '反德西特空间' } }))).toBe('entity');
    expect(cardOf(r({ kind: 'sentence', found: false }))).toBe('sentence');
    expect(cardOf(r({ found: false }))).toBe('none');
  });
  it('says why the AI path fell back, and what the reader gets instead', () => {
    expect(fallbackNote(undefined, 'word')).toBe('');
    expect(fallbackNote({ from: 'ai', reason: 'credits' }, 'word')).toBe('今天的积分不够，已改用本地词典。');
    expect(fallbackNote({ from: 'ai', reason: 'unavailable' }, 'phrase')).toBe('站点还没有配置翻译模型，已改用本地词典。');
    expect(fallbackNote({ from: 'ai', reason: 'own_error' }, 'word')).toBe('你的自带模型出错了（没有改用站点的模型），已改用本地词典。');
    expect(fallbackNote({ from: 'ai', reason: 'error' }, 'sentence')).toBe('AI 没有完成，这句没有翻译。');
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
  it('formats attribution lines for layered and standalone dictionary results', () => {
    expect(creditText({ source: 'dict', kind: 'word', found: true, credit: 'Wiktionary（CC BY-SA 4.0）' })).toBe('释义来自 Wiktionary（CC BY-SA 4.0）');
    expect(creditText({ source: 'dict', kind: 'word', found: true, credit: 'ECDICT（MIT）· WordNet（CC BY 4.0）' })).toBe('释义来自 ECDICT（MIT）· WordNet（CC BY 4.0）');
    expect(creditText({ source: 'dict', kind: 'word', found: true, credit: 'WordNet（CC BY 4.0）· OMW' })).toBe('释义来自 WordNet（CC BY 4.0）· OMW');
    expect(creditText({ source: 'ai', kind: 'word', found: true, credit: 'AI 生成' })).toBe('AI 生成');
    expect(creditText({ source: 'dict', kind: 'word', found: false, credit: 'ECDICT（MIT）' })).toBe('');
    expect(creditText({ source: 'dict', kind: 'sentence', found: true, credit: 'AI 生成' })).toBe('');
    expect(creditText(null)).toBe('');
  });
});
