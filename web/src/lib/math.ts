// Formulas in the assistant's replies and the quotes they answer: the
// prompts ask for TeX in $…$ (a paper's selection is written that way
// too). Finding them is here, light; drawing them (KaTeX) is in
// lib/tex, loaded once a formula is shown.

export interface Formula { tex: string; display: boolean }

// A formula in plain text: $$…$$, or $…$ with no space just inside its
// dollars and no digit just after the closing one, so 花了 $5 和 $10 stays
// text (Pandoc's rule).
const FORMULA = /\$\$([^$]+?)\$\$|\$(?!\s)([^$\n]+?)(?<!\s)\$(?!\d)/g;

// splitMath splits plain text (a quote) into its text and its formulas.
export function splitMath(text: string): (string | Formula)[] {
  const out: (string | Formula)[] = [];
  let at = 0;
  for (const m of text.matchAll(FORMULA)) {
    if (m.index > at) out.push(text.slice(at, m.index));
    out.push(m[1] !== undefined ? { tex: m[1].trim(), display: true } : { tex: m[2], display: false });
    at = m.index + m[0].length;
  }
  if (at < text.length || !out.length) out.push(text.slice(at));
  return out;
}
