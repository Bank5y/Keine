import { useEffect, useState } from 'react';
import { Languages, MessageCircleQuestionMark, Sparkles, X } from 'lucide-react';
import { api, ApiError } from '@/lib/api';
import {
  canTranslateSelection, cardOf, creditText, fallbackNote, fromTranslation, isAPICard,
  notFoundNote, RELATION_LABEL, sentenceMeaningLabel, sentenceSourceCredit, splitSenses,
  type Card, type LookupMode, type Result, type Sense,
} from '@/lib/lookup';
import { useLookupMode } from '@/lib/session';
import type { UnitView } from '@/lib/translation-align';
import { cn } from '@/lib/utils';

// LookupCard is selection translation's card (#258), on the reader's path
// (#276, #278): what the server tells of a word or phrase, the same
// structure whichever path told it (#282) — the dictionary's entry (free),
// an external translation API's translation, or the model's explanation in
// the light of its sentence; when it cannot answer, the dictionary's and
// why. A sentence comes from the full translation when it has it (free),
// else on the AI or API path from the backend. Every card hands the
// selection to 分析. Nothing is kept.
export function LookupCard({ paperId, text, sentence, sentenceIds, wordSentenceIds, units, onAnalyze, onAsk, onClose }: {
  paperId: number;
  // the selection, formulas as TeX, and the sentence it is in
  text: string;
  sentence: string;
  // the sentences the selection covers, and the one its start is in
  sentenceIds: string[];
  wordSentenceIds: string[];
  units: UnitView[] | null;
  onAnalyze: () => void;
  onAsk?: () => void;
  onClose: () => void;
}) {
  const mode = useLookupMode();
  const [look, setLook] = useState<Result | null>(null);
  const [err, setErr] = useState('');
  useEffect(() => {
    let alive = true;
    api<Result>('POST', `/api/papers/${paperId}/lookup`, { text, sentence }).then((r) => { if (alive) setLook(r); })
      .catch((ex) => { if (alive) setErr(ex instanceof ApiError ? ex.message : '查询失败'); });
    return () => { alive = false; };
  }, [paperId, text, sentence]);

  const head = (
    <div className="lk-head">
      <span className="lk-kind">{look ? KIND[cardOf(look)] : '翻译'}</span>
      <button type="button" className="lk-close" aria-label="关闭" onClick={onClose}><X /></button>
    </div>
  );
  let body;
  if (!look) body = <p className="lk-wait">{err || '查询中…'}</p>;
  else if (look.kind === 'sentence') body = <Translated paperId={paperId} text={text} ids={sentenceIds} units={units} mode={mode} bilingual />;
  else {
    const note = fallbackNote(look.fallback, look.kind);
    body = (
      <>
        {note ? <p className="lk-fallback" role="status">{note}</p> : null}
        {!look.found ? <p className="lk-wait">{notFoundNote(look, text, mode)}</p>
          : isAPICard(look) ? <APITranslationBody r={look} />
            : <EntryBody r={look} />}
        <SentenceMeaning paperId={paperId} text={sentence} ids={wordSentenceIds} units={units} mode={mode} />
        {look.found && !isAPICard(look) && look.contextual ? <div className="lk-contextual"><span className="lk-contextual-label">上下文释义</span><p>{look.contextual}</p></div> : null}
      </>
    );
  }
  return (
    <div className="lookup-card">
      {head}{body}
      <div className="lk-foot">
        <span>{creditText(look)}</span>
        <span className="lk-foot-acts">
          <button type="button" className="ann-btn analyze" onClick={onAnalyze}><Sparkles />分析</button>
          {onAsk ? <button type="button" className="ann-btn analyze ann-icon-btn" aria-label="问询" title="问询" onClick={onAsk}><MessageCircleQuestionMark /></button> : null}
        </span>
      </div>
    </div>
  );
}

const KIND: Record<Card, string> = { word: '单词', phrase: '词组', entity: '专有名词', sentence: '句子', none: '翻译' };

function APITranslationBody({ r }: { r: Result }) {
  return (
    <>
      {r.headword ? <div className="lk-word"><span className="lk-headword">{r.headword}</span></div> : null}
      <p className="lk-tr">{r.translation}</p>
    </>
  );
}

// EntryBody is a word's, phrase's or proper noun's card body: each field
// the result has but its meaning in the sentence, which the card shows
// last, boxed off.
function EntryBody({ r }: { r: Result }) {
  const { main, web } = splitSenses(r.senses);
  return (
    <>
      <div className="lk-word">
        <span className="lk-headword">{r.headword}</span>
        {r.phonetics?.map((p, i) => <span key={i} className="lk-phonetic">{p.region ? `${p.region === 'uk' ? '英' : '美'} ` : ''}/{p.symbol}/</span>)}
        {r.lemma ? <span className="lk-lemma">原形 {r.lemma}</span> : null}
        {r.entity?.category ? <span className="lk-tag">{r.entity.category}</span> : null}
      </div>
      {r.entity ? (
        <>
          <p className="lk-name">{r.entity.name}</p>
          {r.entity.intro ? <p className="lk-intro">{r.entity.intro}</p> : null}
        </>
      ) : null}
      {main.length ? <ul className="lk-senses">{main.map((s, i) => <SenseLine key={i} s={s} />)}</ul> : null}
      {web.length ? (
        <details className="lk-web">
          <summary>网络释义</summary>
          <ul className="lk-senses">{web.map((s, i) => <SenseLine key={i} s={s} />)}</ul>
        </details>
      ) : null}
      {r.forms?.length ? <p className="lk-forms">{r.forms.map((f) => `${f.name} ${f.words.join(' / ')}`).join('　')}</p> : null}
      {r.relations?.length ? (
        <ul className="lk-relations" aria-label="语义关系">
          {r.relations.map((x) => (
            <li key={x.type}>
              <span className="lk-rel-type">{RELATION_LABEL[x.type]}</span>
              <span>{x.words.join(', ')}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </>
  );
}

function SenseLine({ s }: { s: Sense }) {
  return <li>{s.pos ? <span className="lk-pos">{s.pos}</span> : null}{s.domain && !s.web ? <span className="lk-domain">{s.domain}</span> : null}{s.means.join('；')}</li>;
}

// SentenceMeaning translates the sentence a word is in, once asked: from
// the full translation, or on the AI / API path from the backend.
function SentenceMeaning({ paperId, text, ids, units, mode }: { paperId: number; text: string; ids: string[]; units: UnitView[] | null; mode: LookupMode }) {
  const [asked, setAsked] = useState(false);
  const free = fromTranslation(ids, units) !== null;
  if (!text || (!free && !canTranslateSelection(mode))) return null;
  if (!asked) return <button type="button" className="lk-more" onClick={() => setAsked(true)}><Languages />{sentenceMeaningLabel(free, mode)}</button>;
  return <div className="lk-sentence"><Translated paperId={paperId} text={text} ids={ids} units={units} mode={mode} /></div>;
}

// Translated is a sentence's translation: the full translation's, else on
// the AI or API path the backend's (or why it has none); bilingual offers
// the original above it too.
function Translated({ paperId, text, ids, units, mode, bilingual }: { paperId: number; text: string; ids: string[]; units: UnitView[] | null; mode: LookupMode; bilingual?: boolean }) {
  const free = fromTranslation(ids, units);
  const canTranslate = canTranslateSelection(mode);
  const [got, setGot] = useState<string | null>(null);
  const [credit, setCredit] = useState('');
  const [err, setErr] = useState('');
  const [both, setBoth] = useState(false);
  useEffect(() => {
    if (free !== null) return undefined;
    if (!canTranslate) { setErr('普通路径不翻译句子。在「我的」里开启 AI 释义或外接翻译 API 后可用。'); return undefined; }
    let alive = true;
    api<Result>('POST', `/api/papers/${paperId}/lookup/translation`, { text }).then((r) => {
      if (!alive) return;
      if (r.translation) { setGot(r.translation); setCredit(r.credit ?? ''); }
      else setErr(fallbackNote(r.fallback, 'sentence') || '翻译失败');
    }).catch((ex) => { if (alive) setErr(ex instanceof ApiError ? ex.message : '翻译失败'); });
    return () => { alive = false; };
  }, [paperId, text, free, canTranslate]);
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
      <p className="lk-source">{sentenceSourceCredit(free !== null, credit)}</p>
    </>
  );
}
