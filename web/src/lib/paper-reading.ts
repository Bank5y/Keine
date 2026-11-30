// The paper reader's pure parts: which section is current, which sentence
// the reader got to, what a pointer over the text should preview.

export interface OutlineEntry { id: string; kind: string; number?: string; title: string; children?: OutlineEntry[] }

// flatOutline lists the entries in reading order, subsections after their
// section.
export function flatOutline(outline: OutlineEntry[]): OutlineEntry[] {
  return outline.flatMap((s) => [s, ...(s.children ?? [])]);
}

// activeSection is the entry whose start the reader has scrolled past last
// (tops: each entry's top against the viewport, in reading order), or the
// first when none is yet.
export function activeSection(tops: { id: string; top: number }[], line: number): string {
  let active = tops[0]?.id ?? '';
  for (const t of tops) if (t.top <= line) active = t.id;
  return active;
}

// entryLabel is an outline entry as the outline shows it: its number, then
// its title.
export const entryLabel = (e: OutlineEntry) => (e.number ? `${e.number} ${e.title}` : e.title);

// Preview is what hovering or tapping a part of the text shows: a
// citation's reference, a footnote, the figure, table or equation a
// cross-reference points at.
export type PreviewKind = 'cite' | 'note' | 'ref';

// previewKind tells what an element of the text previews, by the classes
// LaTeXML gives it: a link into the bibliography is a citation, any other
// in-text link a cross-reference, a footnote mark its footnote.
export function previewKind(el: { tagName: string; className: string; href?: string; closestNote: boolean }): PreviewKind | null {
  if (el.closestNote && /\bltx_note_mark\b/.test(el.className)) return 'note';
  if (el.tagName !== 'A' || !/\bltx_ref\b/.test(el.className) || !el.href?.startsWith('#')) return null;
  return el.href.startsWith('#bib.') ? 'cite' : 'ref';
}
