import type { UnitView } from '@/lib/translation-align';

// Selection translation (#258): what the server tells of a selection, on
// the reader's path (#276), and the parts of a card. Every path tells the
// same structure (#282); a card renders its fields, the empty ones not.

export type LookupMode = 'dict' | 'ai';
export type LookupKind = 'word' | 'phrase' | 'entity' | 'sentence';
export interface Phonetic { region?: 'uk' | 'us'; symbol: string }
export interface Sense { pos?: string; domain?: string; means: string[]; web?: boolean }
export interface Form { name: string; words: string[] }
export interface Relation { type: 'synonym' | 'antonym' | 'hypernym' | 'hyponym'; words: string[] }
export interface Entity { name: string; category?: string; intro?: string }
export interface Fallback { from: 'ai'; reason: 'unavailable' | 'credits' | 'error' | 'own_error' }
export interface Result {
  source: 'dict' | 'ai';
  credit?: string;
  kind: LookupKind;
  // false: nothing to show (a word the dictionary lacks, a sentence not translated)
  found: boolean;
  // the local dictionary is downloaded
  dictionary: boolean;
  headword?: string;
  lemma?: string;
  phonetics?: Phonetic[];
  senses?: Sense[];
  forms?: Form[];
  relations?: Relation[];
  contextual?: string;
  entity?: Entity;
  translation?: string;
  fallback?: Fallback;
}

// splitSenses puts the web's senses apart, folded under the rest.
export function splitSenses(senses: Sense[] | undefined): { main: Sense[]; web: Sense[] } {
  const all = senses ?? [];
  return { main: all.filter((s) => !s.web), web: all.filter((s) => s.web) };
}

export type Card = LookupKind | 'none';

// cardOf is what a card is headed as: what was told, or none when nothing was.
export function cardOf(r: Result): Card {
  if (r.kind === 'sentence') return 'sentence';
  if (r.kind === 'entity' && r.entity) return 'entity';
  return r.found ? r.kind : 'none';
}

// creditLine formats the source attribution at the bottom of a card.
export function creditLine(r: Pick<Result, 'kind' | 'found' | 'source' | 'credit'> | null): string {
  if (!r || r.kind === 'sentence' || !r.found || !r.credit) return '';
  return r.source === 'dict' ? `释义来自 ${r.credit}` : r.credit;
}

const FELL_BACK: Record<Fallback['reason'], string> = {
  unavailable: '站点还没有配置翻译模型',
  credits: '今天的积分不够',
  error: 'AI 没有完成',
  own_error: '你的自带模型出错了（没有改用站点的模型）',
};

// fallbackNote says why the AI path could not answer, and what the reader
// gets instead: the dictionary's entry, or for a sentence nothing.
export function fallbackNote(f: Fallback | undefined, kind: LookupKind): string {
  if (!f) return '';
  return FELL_BACK[f.reason] + (kind === 'sentence' ? '，这句没有翻译。' : '，已改用本地词典。');
}

export const RELATION_LABEL: Record<Relation['type'], string> = { synonym: '近义', antonym: '反义', hypernym: '上位', hyponym: '下位' };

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
