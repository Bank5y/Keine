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
