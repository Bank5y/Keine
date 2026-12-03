import { describe, expect, it } from 'vitest';
import { alignment, findAcross, headingTitles, linkedOf, originalSentences, plainTitle, type UnitView } from '@/lib/translation-align';

const units: UnitView[] = [
  { id: 'S1.p1.1', kind: 'paragraph', state: 'done', source: ['S1.p1.1.s1', 'S1.p1.1.s2'], sentences: [{ id: 'S1.p1.1.s1', html: '一。' }, { id: 'S1.p1.1.s2', html: '二。' }] },
  { id: 'S1.p2.1', kind: 'paragraph', state: 'done', whole: true, source: ['S1.p2.1.s1', 'S1.p2.1.s2', 'S1.p2.1.s3'], sentences: [{ id: 'S1.p2.1', html: '整段。' }] },
  { id: 'S1.p3.1', kind: 'paragraph', state: 'pending', source: ['S1.p3.1.s1'], sentences: [] },
  { id: 'S1.title', kind: 'heading', state: 'done', source: ['S1.title'], sentences: [{ id: 'S1.title', html: '<span class="ltx_tag ltx_tag_section">1 </span>引言 &amp; 背景' }] },
];

describe('alignment', () => {
  const a = alignment(units);
  it('links a sentence to its translation', () => {
    expect(linkedOf(a, 'S1.p1.1.s2')).toEqual({ orig: ['S1.p1.1.s2'], trans: ['S1.p1.1.s2'] });
  });
  it('links a paragraph kept whole as a whole, from either side', () => {
    const whole = { orig: ['S1.p2.1.s1', 'S1.p2.1.s2', 'S1.p2.1.s3'], trans: ['S1.p2.1'] };
    expect(linkedOf(a, 'S1.p2.1.s2')).toEqual(whole);
    expect(linkedOf(a, 'S1.p2.1')).toEqual(whole);
  });
  it('links a sentence not translated yet to itself', () => {
    expect(linkedOf(a, 'S1.p3.1.s1')).toEqual({ orig: ['S1.p3.1.s1'], trans: ['S1.p3.1.s1'] });
  });
});

describe('translated titles', () => {
  it('leaves out the number and the markup', () => {
    expect(plainTitle('<span class="ltx_tag ltx_tag_section">1 </span>引言 &amp; 背景')).toBe('引言 & 背景');
    expect(headingTitles(units)).toEqual({ S1: '引言 & 背景' });
    // a formula as its TeX, which the outline draws
    expect(plainTitle('<span class="ltx_tag ltx_tag_subsection">4.1 </span><math id="S4.SS1.m1" class="ltx_Math" alttext="\\mathcal{I}" display="inline"><semantics><mi class="ltx_font_mathcaligraphic">ℐ</mi><annotation encoding="application/x-tex">\\mathcal{I}</annotation></semantics></math>-汇合性：判据定义'))
      .toBe('$\\mathcal{I}$-汇合性：判据定义');
  });
});

describe('a selection in the translation', () => {
  const a = alignment(units);
  it('stands for the whole original sentence it is in', () => {
    expect(originalSentences(['S1.p1.1.s2'], a)).toEqual(['S1.p1.1.s2']);
  });
  it('across sentences, for each of them', () => {
    expect(originalSentences(['S1.p1.1.s1', 'S1.p1.1.s2'], a)).toEqual(['S1.p1.1.s1', 'S1.p1.1.s2']);
  });
  it('in a paragraph kept whole, for the whole paragraph', () => {
    expect(originalSentences(['S1.p2.1'], a)).toEqual(['S1.p2.1.s1', 'S1.p2.1.s2', 'S1.p2.1.s3']);
  });
  it('across a sentence and a whole paragraph, for both, once each', () => {
    expect(originalSentences(['S1.p1.1.s2', 'S1.p2.1', 'S1.p2.1'], a)).toEqual(['S1.p1.1.s2', 'S1.p2.1.s1', 'S1.p2.1.s2', 'S1.p2.1.s3']);
  });
});

describe('findAcross', () => {
  it('finds words within one text', () => {
    expect(findAcross(['冻结的大语言模型。'], '大语言')).toEqual({ start: [0, 3], end: [0, 6] });
  });
  it('finds words running on into the next text', () => {
    expect(findAcross(['一个模型。', '它会行动。'], '模型。它会')).toEqual({ start: [0, 2], end: [1, 2] });
  });
  it('lets whitespace differ', () => {
    expect(findAcross(['推理 和', '行动'], '推理和 行动')).toEqual({ start: [0, 0], end: [1, 2] });
  });
  it('is null when the words are not there', () => {
    expect(findAcross(['一个模型。'], '行动')).toBeNull();
    expect(findAcross(['一个模型。'], '  ')).toBeNull();
  });
});
