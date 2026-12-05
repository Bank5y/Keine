// How the sentences of a paper's text and of its full translation answer
// each other (#256), for the side-by-side view's linked highlight and the
// translated view's peek at the original: sentence by sentence, or, for a
// paragraph kept whole (整段对齐), the whole paragraph on both sides.

export interface UnitView {
  id: string;
  kind: 'title' | 'heading' | 'paragraph' | 'caption' | 'footnote';
  state: 'pending' | 'done' | 'failed';
  error?: string;
  // with the model now (a unit being updated is done and translating)
  translating?: boolean;
  // the ids of the sentences it translates
  source: string[];
  whole?: boolean;
  sentences: { id: string; html: string }[];
}

// Linked are the sentences to light up together: on the original side and
// on the translation's, by their data-s.
export interface Linked { orig: string[]; trans: string[] }

// alignment maps a sentence id of either side to what it is linked with.
export function alignment(units: UnitView[]): Map<string, Linked> {
  const out = new Map<string, Linked>();
  for (const u of units) {
    if (u.state !== 'done') continue;
    if (u.whole) {
      const l = { orig: u.source, trans: [u.id] };
      for (const id of [...u.source, u.id]) out.set(id, l);
      continue;
    }
    for (const s of u.sentences) out.set(s.id, { orig: [s.id], trans: [s.id] });
  }
  return out;
}

// linkedOf is what a sentence is linked with: itself on both sides when
// its unit is not translated (yet).
export const linkedOf = (a: Map<string, Linked>, id: string): Linked => a.get(id) ?? { orig: [id], trans: [id] };

// plainTitle is a heading's translation as plain text, for the outline:
// its number tag and markup left out, a formula as its TeX in $…$ (as the
// original's outline has it, which the outline draws): its MathML's text
// would read ℐ\mathcal{I}, its symbols run into its TeX annotation.
export function plainTitle(html: string): string {
  return html
    .replace(/<span class="ltx_tag[^"]*">[\s\S]*?<\/span>/, '')
    .replace(/<math\b[^>]*?\balttext="([^"]*)"[^>]*>[\s\S]*?<\/math>/g, (_, tex: string) => `$${tex}$`)
    .replace(/<[^>]+>/g, '')
    .replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&#34;|&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&')
    .trim();
}

// headingTitles are the translated titles of the sections and
// subsections, by their ids, for the outline in the translated view.
export function headingTitles(units: UnitView[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const u of units) {
    if (u.kind !== 'heading' || u.state !== 'done' || !u.sentences.length) continue;
    out[u.id.replace(/\.title$/, '')] = plainTitle(u.sentences[0].html);
  }
  return out;
}

// originalSentences are the original sentences a selection in the
// translation stands for (#257): those of the translated sentences it
// touches, whole, in reading order; a paragraph kept whole stands for all
// of its sentences.
export function originalSentences(selected: string[], a: Map<string, Linked>): string[] {
  const out: string[] = [];
  for (const id of selected) {
    for (const o of linkedOf(a, id).orig) if (!out.includes(o)) out.push(o);
  }
  return out;
}

// findAcross finds words, whitespace aside, in texts read one after the
// other (the text nodes of a mark's translated sentences, ): where they
// start and end, each as [which text, offset in it]; null when they are
// not there.
export function findAcross(texts: string[], words: string): { start: [number, number]; end: [number, number] } | null {
  const want = words.replace(/\s+/g, '');
  if (!want) return null;
  // the texts' non-space characters, each with where it is
  const at: [number, number][] = [];
  let hay = '';
  texts.forEach((t, i) => {
    for (let j = 0; j < t.length; j++) {
      if (/\s/.test(t[j])) continue;
      hay += t[j];
      at.push([i, j]);
    }
  });
  const i = hay.indexOf(want);
  if (i < 0) return null;
  const last = at[i + want.length - 1];
  return { start: at[i], end: [last[0], last[1] + 1] };
}
