import { describe, expect, it } from 'vitest';
import { splitMath } from '@/lib/math';
import { rehypeMath, texToMathML } from '@/lib/tex';

type El = { type: string; tagName?: string; properties?: Record<string, unknown>; value?: string; children?: El[] };
const code = (tex: string, ...cls: string[]): El => ({ type: 'element', tagName: 'code', properties: { className: cls }, children: [{ type: 'text', value: tex }] });

describe('formulas in an assistant reply', () => {
  it('splits a quote at its $…$ formulas, a dollar amount staying text', () => {
    expect(splitMath('设 $a_i * b_i$ 与 $$\\sum_i x_i$$。')).toEqual(['设 ', { tex: 'a_i * b_i', display: false }, ' 与 ', { tex: '\\sum_i x_i', display: true }, '。']);
    expect(splitMath('花了 $5 和 $10')).toEqual(['花了 $5 和 $10']);
    expect(splitMath('no math')).toEqual(['no math']);
    expect(splitMath('$ x $ 不算')).toEqual(['$ x $ 不算']);
  });

  it('writes a math alphabet in Unicode\'s letters, as a paper has them', () => {
    expect(texToMathML('\\mathcal{I}', false)).toContain('<mi>ℐ</mi>');
    expect(texToMathML('\\mathcal{A}', false)).toContain('<mi>𝒜</mi>');
    expect(texToMathML('\\mathbb{R}^n', false)).toContain('<mi>ℝ</mi>');
    expect(texToMathML('\\mathbf{x1}', false)).toMatch(/<mi>𝐱<\/mi><mn>𝟏<\/mn>/);
    // a letter with no Unicode form in its alphabet is left to mathvariant
    expect(texToMathML('\\mathcal{1}', false)).toContain('mathvariant="script"');
    expect(texToMathML('\\mathrm{d}', false)).toContain('mathvariant="normal"');
  });

  it('writes \\hat\'s and \\tilde\'s mark as an accent, not ASCII\'s ^ and ~', () => {
    expect(texToMathML('\\hat{A}', false)).toContain('<mo>\u02c6</mo></mover>');
    expect(texToMathML('\\mathcal{\\hat{A}}', false)).toContain('<mi>𝒜</mi><mo>\u02c6</mo></mover>');
    expect(texToMathML('\\tilde{x}', false)).toContain('<mo>\u02dc</mo></mover>');
    expect(texToMathML('x^2 \\sim y', false)).not.toMatch(/\u02c6|\u02dc/);
    // an accent before another mark set over (not an accent) leaves that one be
    expect(texToMathML('\\bar{x}\\overset{\\wedge}{y}', false)).not.toMatch(/\u02c6/);
  });

  it('writes TeX as MathML, inline or as a block', () => {
    expect(texToMathML('x^2', false)).toMatch(/^<math[^>]*><semantics>/);
    expect(texToMathML('x^2', true)).toContain('display="block"');
    // a formula it cannot read still shows, as its TeX
    expect(texToMathML('\\frac{', false)).toContain('\\frac{');
  });

  it('turns the math remark-math leaves into MathML, other code as it was', () => {
    const tree: El = {
      type: 'root',
      children: [
        { type: 'element', tagName: 'p', children: [{ type: 'text', value: '设 ' }, code('a_i', 'language-math'), code('fmt.Println', 'language-go')] },
        { type: 'element', tagName: 'pre', children: [code('\\sum_i x_i', 'language-math')] },
      ],
    };
    rehypeMath()(tree);
    const [p, pre] = tree.children!;
    expect(p.children![1]).toMatchObject({ type: 'raw' });
    expect(p.children![1].value).toMatch(/^<math/);
    expect(p.children![2].tagName).toBe('code');
    expect(pre).toMatchObject({ type: 'raw' });
    expect(pre.value).toContain('display="block"');
  });
});
