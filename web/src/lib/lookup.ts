import type { UnitView } from '@/lib/translation-align';

// Selection translation (#258): what the server says of a selection, and
// the parts of a card.

export type LookupKind = 'word' | 'phrase' | 'sentence';
export interface Sense { pos?: string; domain?: string; text: string; web?: boolean }
export interface Form { label: string; word: string }
export interface Entry { kind: LookupKind; headword: string; lemma?: string; phonetic?: string; senses: Sense[]; forms: Form[]; tags?: string }
export interface Lookup { kind: LookupKind; found: boolean; dictionary: boolean; entry?: Entry }
export interface Entity { entity: boolean; name?: string; category?: string; intro?: string }

// splitSenses puts the web's senses apart, folded under the rest.
export function splitSenses(senses: Sense[]): { main: Sense[]; web: Sense[] } {
  return { main: senses.filter((s) => !s.web), web: senses.filter((s) => s.web) };
}

// fromTranslation is the full translation of the sentences (by id), when
// each of them is translated: free, no model asked. A sentence of a
// paragraph kept whole stands for its whole paragraph, given once.
export function fromTranslation(ids: string[], units: UnitView[] | null): string | null {
  if (!ids.length || !units) return null;
  const out: string[] = [];
  const done = new Set<string>();
  for (const id of ids) {
    const u = units.find((x) => x.source.includes(id));
    if (!u || u.state !== 'done') return null;
    if (u.whole) {
      if (!done.has(u.id)) out.push(u.sentences[0]?.html ?? '');
      done.add(u.id);
      continue;
    }
    const s = u.sentences.find((x) => x.id === id);
    if (!s) return null;
    out.push(s.html);
  }
  return out.join('');
}
