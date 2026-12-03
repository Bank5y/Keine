import katex from 'katex';

// Drawing formulas: TeX as MathML, like the paper's own formulas, which
// the browser draws with no fonts or style sheet of KaTeX's. Heavy, so
// loaded once a formula is shown (lib/math finds them).

// texToMathML is a formula's MathML; one KaTeX cannot read shows as its
// TeX. trust stays off: no \href, \url or HTML from the TeX.
export function texToMathML(tex: string, display: boolean): string {
  const out = katex.renderToString(tex, { output: 'mathml', displayMode: display, throwOnError: false, trust: false });
  const from = out.indexOf('<math'), to = out.lastIndexOf('</math>');
  return accents(alphabets(from >= 0 && to > from ? out.slice(from, to + '</math>'.length) : out));
}

// accents writes \hat's and \tilde's mark as the accent it is (ˆ, ˜):
// KaTeX writes ASCII's ^ and ~, which a MathML font draws full height, a
// caret floating over the letter.
function accents(mathml: string): string {
  return mathml.replace(/(<mover accent="true">(?:(?!<mover)[\s\S])*?<mo(?: stretchy="true")?>)([\^~])(<\/mo><\/mover>)/g,
    (_, open: string, mark: string, close: string) => open + (mark === '^' ? '\u02c6' : '\u02dc') + close);
}

// The letters of a math alphabet (\mathcal, \mathbb, \mathbf…) as
// Unicode's mathematical ones, as LaTeXML writes a paper's: KaTeX marks
// them mathvariant, which MathML Core (Chromium) does not draw, so
// $\mathcal{I}$ would be a plain I where the paper has ℐ. By alphabet, the
// code points of A, a and 0 (none: no digits), then the letters Unicode
// had before (the holes in the block).
const ALPHABETS: Record<string, [number, number, number, string]> = {
  'bold': [0x1d400, 0x1d41a, 0x1d7ce, ''],
  'bold-italic': [0x1d468, 0x1d482, 0, ''],
  'script': [0x1d49c, 0x1d4b6, 0, 'BℬEℰFℱHℋIℐLℒMℳRℛeℯgℊoℴ'],
  'bold-script': [0x1d4d0, 0x1d4ea, 0, ''],
  'fraktur': [0x1d504, 0x1d51e, 0, 'CℭHℌIℑRℜZℨ'],
  'double-struck': [0x1d538, 0x1d552, 0x1d7d8, 'CℂHℍNℕPℙQℚRℝZℤ'],
  'bold-fraktur': [0x1d56c, 0x1d586, 0, ''],
  'sans-serif': [0x1d5a0, 0x1d5ba, 0x1d7e2, ''],
  'bold-sans-serif': [0x1d5d4, 0x1d5ee, 0x1d7ec, ''],
  'monospace': [0x1d670, 0x1d68a, 0x1d7f6, ''],
};

function alphabets(mathml: string): string {
  return mathml.replace(/<(mi|mn|mtext) mathvariant="([a-z-]+)">([A-Za-z0-9]+)<\/\1>/g, (all, tag: string, variant: string, text: string) => {
    const a = ALPHABETS[variant];
    if (!a) return all;
    const [upper, lower, digit, holes] = a;
    let out = '';
    for (const c of text) {
      const hole = holes.indexOf(c);
      if (hole >= 0 && hole % 2 === 0) out += holes[hole + 1];
      else if (c >= 'A' && c <= 'Z') out += String.fromCodePoint(upper + c.charCodeAt(0) - 65);
      else if (c >= 'a' && c <= 'z') out += String.fromCodePoint(lower + c.charCodeAt(0) - 97);
      else if (digit) out += String.fromCodePoint(digit + c.charCodeAt(0) - 48);
      else return all;
    }
    return `<${tag}>${out}</${tag}>`;
  });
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
