import katex from 'katex';

// Drawing formulas: TeX as MathML, like the paper's own formulas, which
// the browser draws with no fonts or style sheet of KaTeX's. Heavy, so
// loaded once a formula is shown (lib/math finds them).

// texToMathML is a formula's MathML; one KaTeX cannot read shows as its
// TeX. trust stays off: no \href, \url or HTML from the TeX.
export function texToMathML(tex: string, display: boolean): string {
  const out = katex.renderToString(tex, { output: 'mathml', displayMode: display, throwOnError: false, trust: false });
  const from = out.indexOf('<math'), to = out.lastIndexOf('</math>');
  return from >= 0 && to > from ? out.slice(from, to + '</math>'.length) : out;
}

type Node = { type: string; tagName?: string; properties?: { className?: unknown }; value?: string; children?: Node[] };

const isMath = (n: Node) => n.type === 'element' && n.tagName === 'code' && Array.isArray(n.properties?.className) && n.properties.className.includes('language-math');
const texOf = (n: Node): string => n.children?.map((c) => (c.type === 'text' ? c.value ?? '' : texOf(c))).join('') ?? '';

// rehypeMath turns the formulas remark-math leaves (code.language-math,
// in a pre when it is a block) into MathML, as raw nodes for rehype-raw to
// read after sanitizing: KaTeX writes them, not the reply.
export function rehypeMath() {
  const walk = (n: Node) => {
    n.children = n.children?.map((c) => {
      if (isMath(c)) return { type: 'raw', value: texToMathML(texOf(c), false) };
      if (c.type === 'element' && c.tagName === 'pre' && c.children?.length === 1 && isMath(c.children[0])) return { type: 'raw', value: texToMathML(texOf(c.children[0]), true) };
      walk(c);
      return c;
    });
  };
  return (tree: Node) => { walk(tree); };
}
