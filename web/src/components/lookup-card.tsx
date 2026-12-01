import { useEffect, useState } from 'react';
import { Languages, Sparkles, X } from 'lucide-react';
import { api, ApiError } from '@/lib/api';
import { fromTranslation, splitSenses, type Entity, type Entry, type Lookup } from '@/lib/lookup';
import type { UnitView } from '@/lib/translation-align';
import { cn } from '@/lib/utils';

// LookupCard is selection translation's card (#258), by what the selection
// is: a word's or a phrase's dictionary entry (free); a proper noun the
// dictionary lacks, told by the model; a sentence's translation, from the
// full translation when it has it (free) or else from the model. A word's
// card translates its sentence only when asked (看本句意思). Every card
// hands the selection to 分析. Nothing is kept.
export function LookupCard({ paperId, text, sentence, sentenceIds, wordSentenceIds, units, onAnalyze, onClose }: {
  paperId: number;
  // the selection, formulas as TeX, and the sentence it is in
  text: string;
  sentence: string;
  // the sentences the selection covers, and the one its start is in
  sentenceIds: string[];
  wordSentenceIds: string[];
  units: UnitView[] | null;
  onAnalyze: () => void;
  onClose: () => void;
}) {
  const [look, setLook] = useState<Lookup | null>(null);
  const [entity, setEntity] = useState<Entity | null | 'asking'>(null);
  const [err, setErr] = useState('');
  const base = `/api/papers/${paperId}/lookup`;
  useEffect(() => {
    let alive = true;
    api<Lookup>('POST', base, { text }).then((r) => {
      if (!alive) return;
      setLook(r);
      // with no dictionary downloaded, a word costs nothing until asked
      if (r.kind !== 'sentence' && !r.found && r.dictionary) {
        setEntity('asking');
        api<Entity>('POST', base + '/entity', { text, sentence }).then((e) => { if (alive) setEntity(e); })
          .catch((ex) => { if (alive) { setEntity(null); setErr(ex instanceof ApiError ? ex.message : '查询失败'); } });
      }
    }).catch((ex) => { if (alive) setErr(ex instanceof ApiError ? ex.message : '查询失败'); });
    return () => { alive = false; };
  }, [base, text, sentence]);

  const head = (
    <div className="lk-head">
      <span className="lk-kind">{look ? KIND[cardOf(look, entity)] : '翻译'}</span>
      <button type="button" className="lk-close" aria-label="关闭" onClick={onClose}><X /></button>
    </div>
  );
  const foot = (credit: string) => (
    <div className="lk-foot">
      <span>{credit}</span>
      <button type="button" className="ann-btn analyze" onClick={onAnalyze}><Sparkles />分析</button>
    </div>
  );
  let body;
  if (!look) body = <p className="lk-wait">{err || '查询中…'}</p>;
  else if (look.kind === 'sentence') body = <Translated paperId={paperId} text={text} ids={sentenceIds} units={units} bilingual />;
  else if (look.found && look.entry) body = <><WordEntry e={look.entry} /><SentenceMeaning paperId={paperId} text={sentence} ids={wordSentenceIds} units={units} /></>;
  else if (entity === 'asking') body = <p className="lk-wait">词典里没有「{text}」，正在请模型判断是不是专有名词…</p>;
  else if (entity && entity.entity) {
    body = (
      <>
        <div className="lk-word"><span className="lk-headword">{text}</span>{entity.category ? <span className="lk-tag">{entity.category}</span> : null}</div>
        <p className="lk-name">{entity.name}</p>
        {entity.intro ? <p className="lk-intro">{entity.intro}</p> : null}
        <SentenceMeaning paperId={paperId} text={sentence} ids={wordSentenceIds} units={units} />
      </>
    );
  } else {
    body = (
      <>
        <p className="lk-wait">{err || (look.dictionary ? `词典里没有「${text}」。` : '管理员还没有下载词典。')}</p>
        <SentenceMeaning paperId={paperId} text={sentence} ids={wordSentenceIds} units={units} />
      </>
    );
  }
  const credit = look && look.kind !== 'sentence' && look.found ? '释义来自 ECDICT（MIT）' : look?.kind === 'sentence' ? '' : entity && entity !== 'asking' ? 'AI 生成' : '';
  return <div className="lookup-card">{head}{body}{foot(credit)}</div>;
}

type Card = 'word' | 'phrase' | 'entity' | 'sentence' | 'none';
const KIND: Record<Card, string> = { word: '单词', phrase: '词组', entity: '专有名词', sentence: '句子', none: '翻译' };
function cardOf(l: Lookup, e: Entity | null | 'asking'): Card {
  if (l.kind === 'sentence') return 'sentence';
  if (l.found) return l.kind;
  return e && e !== 'asking' && e.entity ? 'entity' : 'none';
}

function WordEntry({ e }: { e: Entry }) {
  const { main, web } = splitSenses(e.senses);
  return (
    <>
      <div className="lk-word">
        <span className="lk-headword">{e.headword}</span>
        {e.phonetic ? <span className="lk-phonetic">/{e.phonetic}/</span> : null}
        {e.lemma ? <span className="lk-lemma">原形 {e.lemma}</span> : null}
      </div>
      <ul className="lk-senses">
        {main.map((s, i) => <li key={i}>{s.pos ? <span className="lk-pos">{s.pos}</span> : null}{s.domain ? <span className="lk-domain">{s.domain}</span> : null}{s.text}</li>)}
      </ul>
      {web.length ? (
        <details className="lk-web">
          <summary>网络释义</summary>
          <ul className="lk-senses">{web.map((s, i) => <li key={i}>{s.text}</li>)}</ul>
        </details>
      ) : null}
      {e.forms.length ? <p className="lk-forms">{e.forms.map((f) => `${f.label} ${f.word}`).join('　')}</p> : null}
    </>
  );
}

// SentenceMeaning translates the sentence a word is in, once asked.
function SentenceMeaning({ paperId, text, ids, units }: { paperId: number; text: string; ids: string[]; units: UnitView[] | null }) {
  const [asked, setAsked] = useState(false);
  if (!text) return null;
  if (!asked) {
    const free = fromTranslation(ids, units) !== null;
    return <button type="button" className="lk-more" onClick={() => setAsked(true)}><Languages />看本句意思{free ? '' : '（调用模型，扣积分）'}</button>;
  }
  return <div className="lk-sentence"><Translated paperId={paperId} text={text} ids={ids} units={units} /></div>;
}

// Translated is a sentence's translation: the full translation's, else
// the model's; bilingual offers the original above it too.
function Translated({ paperId, text, ids, units, bilingual }: { paperId: number; text: string; ids: string[]; units: UnitView[] | null; bilingual?: boolean }) {
  const free = fromTranslation(ids, units);
  const [got, setGot] = useState<string | null>(null);
  const [err, setErr] = useState('');
  const [both, setBoth] = useState(false);
  useEffect(() => {
    if (free !== null) return undefined;
    let alive = true;
    api<{ translation: string }>('POST', `/api/papers/${paperId}/lookup/translation`, { text }).then((r) => { if (alive) setGot(r.translation); })
      .catch((ex) => { if (alive) setErr(ex instanceof ApiError ? ex.message : '翻译失败'); });
    return () => { alive = false; };
  }, [paperId, text, free]);
  return (
    <>
      {bilingual ? (
        <div className="lk-switch" role="radiogroup" aria-label="显示">
          <button type="button" role="radio" aria-checked={!both} className={cn(!both && 'active')} onClick={() => setBoth(false)}>仅译文</button>
          <button type="button" role="radio" aria-checked={both} className={cn(both && 'active')} onClick={() => setBoth(true)}>双语</button>
        </div>
      ) : null}
      {both ? <p className="lk-orig">{text}</p> : null}
      {free !== null ? <p className="lk-tr paper-text" dangerouslySetInnerHTML={{ __html: free }} />
        : got !== null ? <p className="lk-tr">{got}</p>
          : <p className="lk-wait">{err || '翻译中…'}</p>}
      <p className="lk-source">{free !== null ? '取自全文译文' : got !== null ? 'AI 生成' : ''}</p>
    </>
  );
}
