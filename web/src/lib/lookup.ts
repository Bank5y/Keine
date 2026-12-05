import type { UnitView } from '@/lib/translation-align';

// Selection translation (#258): what the server tells of a selection, on
// the reader's path (#276), and the parts of a card. Every path tells the
// same structure (#282); a card renders its fields, the empty ones not.

export type LookupMode = 'dict' | 'api' | 'ai';
export type LookupKind = 'word' | 'phrase' | 'entity' | 'sentence';
export interface Phonetic { region?: 'uk' | 'us'; symbol: string }
export interface Sense { pos?: string; domain?: string; means: string[]; web?: boolean }
export interface Form { name: string; words: string[] }
export interface Relation { type: 'synonym' | 'antonym' | 'hypernym' | 'hyponym'; words: string[] }
export interface Entity { name: string; category?: string; intro?: string }
export interface Fallback { from: 'ai' | 'api'; reason: 'unavailable' | 'credits' | 'error' | 'own_error' | 'no_key' | 'invalid_key' | 'quota' }
export interface Result {
  source: 'dict' | 'api' | 'ai';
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

const FELL_BACK: Record<Fallback['reason'], string> = {
  unavailable: '站点还没有配置翻译模型',
  credits: '今天的积分不够',
  error: 'AI 没有完成',
  own_error: '你的自带模型出错了（没有改用站点的模型）',
  no_key: '还没有填写外接翻译 API 的 key',
  invalid_key: '外接翻译 API 的 key 无效',
  quota: '外接翻译 API 额度已用完',
};

// fallbackNote says why the AI or API path could not answer, and what the
// reader gets instead: the dictionary's entry, or for a sentence nothing.
export function fallbackNote(f: Fallback | undefined, kind: LookupKind): string {
  if (!f) return '';
  const why = f.from === 'api' && f.reason === 'error' ? '外接翻译 API 出错了' : FELL_BACK[f.reason];
  return why + (kind === 'sentence' ? '，这句没有翻译。' : '，已改用本地词典。');
}

export const canTranslateSelection = (mode: LookupMode) => mode === 'ai' || mode === 'api';

export const isAPICard = (r: Result) => r.source === 'api' && r.found && r.kind !== 'sentence';

export function sentenceMeaningLabel(free: boolean, mode: LookupMode): string {
  return free || mode === 'api' ? '看本句意思' : '看本句意思（调用模型，扣积分）';
}

export function sentenceSourceCredit(free: boolean, apiCredit: string): string {
  return free ? '取自全文译文' : apiCredit || 'AI 生成';
}

export function notFoundNote(r: Result, text: string, mode: LookupMode): string {
  const why = r.dictionary ? `词典里没有「${text}」。` : '管理员还没有下载词典。';
  return mode === 'dict' ? `${why}在「我的」里开启 AI 释义或外接翻译 API，词典里没有的词也能翻译。` : why;
}

export const RELATION_LABEL: Record<Relation['type'], string> = { synonym: '近义', antonym: '反义', hypernym: '上位', hyponym: '下位' };

// creditText formats the attribution footer of a lookup card.
export function creditText(r: Pick<Result, 'source' | 'credit' | 'kind' | 'found'> | null): string {
  if (!r || r.kind === 'sentence' || !r.found || !r.credit) return '';
  return r.source === 'dict' ? `释义来自 ${r.credit}` : r.credit;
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
