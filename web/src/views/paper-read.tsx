import { useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { ArrowLeft, Check, Languages, List, RotateCw } from 'lucide-react';
import { toast } from 'sonner';
import { Annotator, type LookupArgs } from '@/components/annotator';
import { LookupCard } from '@/components/lookup-card';
import { Empty } from '@/components/common';
import { Drawer } from '@/components/drawer';
import { Skeleton } from '@/components/skeleton';
import { Button } from '@/components/ui/button';
import { api, ApiError } from '@/lib/api';
import { activeSection, entryLabel, flatOutline, previewKind, type OutlineEntry, type PreviewKind } from '@/lib/paper-reading';
import { arxivURL, fetchingText, SECTION_DELAY, SECTION_EVENT, textSource, type PaperDetail, type TextStatus } from '@/lib/papers';
import { Link } from '@/lib/router';
import { useLessonBar } from '@/lib/use-lesson-bar';
import { useNarrow } from '@/lib/use-narrow';
import { cn } from '@/lib/utils';
import { spanOf, translatedDoc, translatedSentences } from '@/lib/translated-doc';
import { alignment, headingTitles, linkedOf, originalSentences, type UnitView } from '@/lib/translation-align';
import { lookName, TextMap, type Annotation, type Quote } from '@/lib/annotations';
import type { Exploration } from '@/lib/explorations';
import { estimateText, translating, type Translation, type TranslationView } from '@/lib/translation';
import { useUser } from '@/lib/session';

interface PaperText { id: number; source: string; version?: number; html: string; outline: OutlineEntry[] }

// the line under the top bars where a section counts as reached, and where
// the sentence read last is looked for
const LINE = 150;

type View = 'original' | 'translated' | 'compare';
const VIEW_KEY = 'keine:paper-view';

// PaperReadView reads a paper: its text with the section outline at the
// right, no course sidebar (#242), in one of three views (#256): the
// original, the translated text, or both side by side.
export function PaperReadView({ id }: { id: number }) {
  const narrow = useNarrow();
  const barShown = useLessonBar(narrow);
  const [p, setP] = useState<PaperDetail | null>(null);
  const [status, setStatus] = useState<TextStatus | null>(null);
  const [text, setText] = useState<PaperText | null>(null);
  const [err, setErr] = useState('');
  const [read, setRead] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  // the rendered text and the rail of notes, for the annotator
  const [textEl, setTextEl] = useState<HTMLDivElement | null>(null);
  const [rail, setRail] = useState<HTMLElement | null>(null);
  const asked = useRef(false);
  const tr = useTranslation(id, status?.state === 'ready');
  const [chosen, setChosen] = useState<View>(() => (localStorage.getItem(VIEW_KEY) as View | null) ?? 'original');
  // the translated views need a translation that has started
  const view: View = tr.units ? chosen : 'original';
  const choose = (v: View) => { setChosen(v); localStorage.setItem(VIEW_KEY, v); };

  const load = () => api<{ paper: PaperDetail; text: TextStatus }>('GET', `/api/papers/${id}`).then((r) => {
    setP(r.paper);
    setRead(r.paper.reading.read);
    setStatus(r.text);
    document.title = `${r.paper.title} · Keine`;
    return r.text;
  });
  useEffect(() => {
    setText(null);
    asked.current = false;
    load().catch((e) => setErr(e.message));
    return () => { document.title = 'Keine'; };
  }, [id]); // eslint-disable-line react-hooks/exhaustive-deps

  // a personal copy is fetched when its reader first opens the paper; the
  // reader waits while the text is on its way
  useEffect(() => {
    if (!status) return undefined;
    if (status.state === 'absent' && !asked.current) {
      asked.current = true;
      api<{ text: TextStatus }>('POST', `/api/papers/${id}/text`).then((r) => setStatus(r.text)).catch((e) => setErr(e.message));
      return undefined;
    }
    if (status.state === 'ready' && !text) {
      api<{ text: PaperText }>('GET', `/api/papers/${id}/text`).then((r) => setText(r.text)).catch((e) => setErr(e.message));
      return undefined;
    }
    if (!fetchingText(status)) return undefined;
    const t = setTimeout(() => { load().catch(() => {}); }, 3000);
    return () => clearTimeout(t);
  }, [id, status, text]); // eslint-disable-line react-hooks/exhaustive-deps

  const outline = useMemo(() => flatOutline(text?.outline ?? []), [text]);
  const active = useActiveSection(outline, !!text);
  usePosition(id, text, p?.reading.position ?? '', body);
  const preview = usePreview(body);
  const laid = useMemo(() => (text && tr.units && view !== 'original' ? translatedDoc(text.html, tr.units, view) : null), [text, tr.units, view]);
  const align = useMemo(() => alignment(tr.units ?? []), [tr.units]);
  const titles = useMemo(() => (view === 'translated' && tr.units ? headingTitles(tr.units) : undefined), [view, tr.units]);
  const linked = useLinked(body, align, view === 'compare');
  const peek = usePeek(body, laid?.originals, view === 'translated');
  // the original text, out of sight, which a selection in the translation
  // is mapped onto (#257)
  const [orig, setOrig] = useState<HTMLDivElement | null>(null);
  // (without its ids, which the text that shows keeps)
  const origHTML = useMemo(() => ({ __html: laid ? (text?.html ?? '').replace(/\sid="[^"]*"/g, '') : '' }), [laid, text]);
  const mapSelection = (range: Range): Quote | null => {
    if (!body.current || !orig) return null;
    const ids = translatedSentences(range, body.current);
    if (!ids.length) return null;
    const r = spanOf(orig, originalSentences(ids, align));
    const q = r ? new TextMap(orig).quote(r) : null;
    return q && { ...q, translated: range.toString().trim() };
  };
  const [anns, setAnns] = useState<Annotation[]>([]);
  const [exps, setExps] = useState<Exploration[]>([]);
  // 翻译 on a selection of the original (#258): the sentences it covers,
  // and the one it starts in, formulas as TeX
  const lookup = ({ quote, range, analyze, close }: LookupArgs) => {
    const root = body.current;
    const spans = root ? [...root.querySelectorAll<HTMLElement>('.ltx_s[data-s]:not(.tr)')].filter((el) => range.intersectsNode(el)) : [];
    let sentence = '';
    if (root && spans[0]) {
      const r = document.createRange();
      r.selectNodeContents(spans[0]);
      sentence = new TextMap(root).quote(r)?.quote ?? '';
    }
    return <LookupCard paperId={id} text={quote.quote} sentence={sentence} sentenceIds={spans.map((el) => el.dataset.s!)}
      wordSentenceIds={spans.slice(0, 1).map((el) => el.dataset.s!)} units={tr.units} onAnalyze={analyze} onClose={close} />;
  };
  useTranslatedMarks(body, orig, anns, exps, align, laid?.html);

  const markRead = async (v: boolean) => {
    try {
      await api('PUT', `/api/papers/${id}/reading`, { read: v });
      setRead(v);
      if (v) toast.success('已标为已读');
    } catch (ex) { toast.error(ex instanceof ApiError ? ex.message : '操作失败'); }
  };
  const retry = async () => {
    try { setStatus((await api<{ text: TextStatus }>('POST', `/api/papers/${id}/text`)).text); } catch (ex) { toast.error(ex instanceof ApiError ? ex.message : '操作失败'); }
  };
  const jump = (sid: string) => {
    setDrawer(false);
    const el = document.getElementById(sid);
    if (el) scrollTo({ top: el.getBoundingClientRect().top + scrollY - LINE + 24, behavior: 'smooth' });
  };
  // an answer's link to a section of this paper, once the dialogue over it has closed
  useEffect(() => {
    let timer = 0;
    const go = (e: Event) => { timer = window.setTimeout(() => jump((e as CustomEvent<string>).detail), SECTION_DELAY); };
    addEventListener(SECTION_EVENT, go);
    return () => { removeEventListener(SECTION_EVENT, go); clearTimeout(timer); };
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const html = useMemo(() => ({ __html: laid?.html ?? text?.html ?? '' }), [text, laid]);
  const outlineNav = <OutlineNav entries={text?.outline ?? []} active={active} onPick={jump} titles={titles} />;
  // a failed unit's 重试, in the text
  const onText = (e: ReactMouseEvent) => {
    const b = (e.target as Element).closest<HTMLElement>('[data-retry]');
    if (b) { void tr.retry(b.dataset.retry!); return; }
    linked.onClick(e);
    preview.onClick(e);
  };

  return (
    <div className={cn('page enter docs paper-docs', view === 'original' && 'with-notes', view === 'compare' && 'compare')}>
      {narrow ? createPortal(
        <header className={cn('lesson-bar', !barShown && 'away')} inert={!barShown}>
          <Link className="lesson-bar-btn" href={`/papers/${id}`} aria-label="返回论文"><ArrowLeft /></Link>
          <span className="lesson-bar-title">{p?.title ?? ''}</span>
          <button type="button" className="lesson-bar-btn" aria-label="节目录" onClick={() => setDrawer(true)} disabled={!text}><List /></button>
        </header>,
        document.body,
      ) : null}
      <div className="docs-main">
        <div className="paper-bar">
          {narrow ? null : <Link className="back" href={`/papers/${id}`}><ArrowLeft />论文</Link>}
          <ViewSwitch view={view} onChoose={choose} t={tr.view} onStart={tr.start} />
          <span className="paper-bar-gap" />
          {!narrow && text ? <Button variant="ghost" size="sm" className="paper-outline-btn" onClick={() => setDrawer(true)}><List />节目录</Button> : null}
          {p ? <ReadButton read={read} onToggle={() => markRead(!read)} /> : null}
        </div>
        {err ? <Empty glyph="阙" title={err} /> : null}
        {!err && status && !text ? <Waiting p={p} status={status} onRetry={retry} /> : null}
        {text ? (
          <article className={cn('paper-doc fresh', view !== 'original' && `view-${view}`)} onClick={onText}
            onMouseOver={(e) => { preview.onOver(e); linked.onOver(e); peek.onOver(e); }} onMouseOut={(e) => { preview.onOut(e); linked.onOut(e); peek.onOut(e); }}>
            <div className="paper-text" ref={(el) => { body.current = el; setTextEl(el); }} dangerouslySetInnerHTML={html} />
            <div className="paper-source">{textSource({ state: 'ready', source: text.source as 'arxiv' | 'ar5iv', version: text.version, personal: false })} · <a href={arxivURL(p?.arxivId ?? '', 'abs')} target="_blank" rel="noreferrer">在 arXiv 查看</a></div>
            <div className="done-bar">
              {read ? <><span className="ok"><Check />这篇论文已读</span><Button variant="text" size="bare" onClick={() => markRead(false)}>标为未读</Button></>
                : <><span>读完了?</span><Button variant="outline" size="sm" onClick={() => markRead(true)}><Check />标为已读</Button></>}
            </div>
          </article>
        ) : null}
        {text ? <Annotator key={`annotations-${text.id}-${view}`} paperId={id} root={textEl} rail={view === 'original' ? rail : null}
          mapSelection={view === 'original' ? undefined : mapSelection} onAnnotations={(a, e) => { setAnns(a); setExps(e); }} lookup={lookup} /> : null}
        {laid ? <div className="paper-text paper-original" ref={setOrig} hidden aria-hidden dangerouslySetInnerHTML={origHTML} /> : null}
        {!err && !status ? <ReaderSkeleton /> : null}
      </div>
      <aside className="docs-notes" ref={setRail} aria-label="笔记" />
      <aside className="docs-side docs-right paper-outline" aria-label="节目录">{text ? outlineNav : null}</aside>
      <Drawer open={drawer} onOpenChange={setDrawer} side="right" title="节目录">{outlineNav}</Drawer>
      {preview.shown ? <PreviewBox {...preview.shown} onEnter={preview.keep} onLeave={preview.hide} /> : null}
      {peek.shown ? <PreviewBox kind="ref" {...peek.shown} onEnter={() => {}} onLeave={peek.hide} /> : null}
    </div>
  );
}

// ViewSwitch picks how the text shows: the original, or once the full
// translation has started the translation or both side by side. Before,
// 翻译全文 with what it is expected to cost; while it runs, its progress.
function ViewSwitch({ view, onChoose, t, onStart }: { view: View; onChoose: (v: View) => void; t: TranslationView | null; onStart: () => void }) {
  const none = !t || t.translation.state === 'none';
  // the full translation is the AI path's (#276)
  const ai = (useUser()?.lookupMode ?? 'ai') === 'ai';
  const item = (v: View, label: string) => (
    <button type="button" role="radio" aria-checked={view === v} className={view === v ? 'active' : undefined}
      disabled={v !== 'original' && none} title={v !== 'original' && none ? '全文翻译后可用' : undefined} onClick={() => onChoose(v)}>{label}</button>
  );
  return (
    <>
      <div className="view-switch" role="radiogroup" aria-label="视图">
        {item('original', '原文')}{item('translated', '转换')}{item('compare', '对照')}
      </div>
      {none && t?.estimate ? (
        <span className="paper-translate">
          <Button variant="ghost" size="sm" disabled={!ai} onClick={onStart}><Languages />翻译全文</Button>
          <span className="paper-translate-cost">{ai ? estimateText(t.estimate) : '要在「我的」里开启 AI 释义'}</span>
        </span>
      ) : null}
      {t && !none ? <TranslationProgress t={t.translation} /> : null}
    </>
  );
}

// TranslationProgress is the bar's word on a translation that is not
// through, or that left units untranslated.
function TranslationProgress({ t }: { t: Translation }) {
  if (t.state === 'done' && !t.failed) return null;
  const pct = t.total ? Math.round(((t.done + t.failed) / t.total) * 100) : 0;
  let what = `翻译中 ${t.done}/${t.total}`;
  if (t.state === 'paused') what = `翻译已暂停 ${t.done}/${t.total}`;
  if (t.state === 'done') what = `${t.failed} 段未能翻译`;
  return (
    <span className={cn('paper-tr-progress', t.state)} role="status">
      {t.state !== 'done' ? <span className="bar"><span style={{ width: `${pct}%` }} /></span> : null}
      {what}
    </span>
  );
}

// useTranslatedMarks shows the reader's annotations and explorations on
// the translation (#257): each translated sentence whose original one
// touches, an annotation's in its look, fainter, with a mark when it has a
// note; an exploration's raised faintly, as its passage is in the original.
function useTranslatedMarks(body: React.RefObject<HTMLDivElement | null>, orig: HTMLDivElement | null, anns: Annotation[], exps: Exploration[], align: Map<string, { orig: string[]; trans: string[] }>, html: string | undefined) {
  useEffect(() => {
    const root = body.current;
    if (!root || !orig || !html) return undefined;
    const map = new TextMap(orig);
    const marked: HTMLElement[] = [];
    const mark = (at: { quote: string; range: { start: number; end: number } | null }, classes: string[]) => {
      const ranges = map.place(at);
      if (!ranges) return;
      const ids = [...orig.querySelectorAll<HTMLElement>('.ltx_s[data-s]')].filter((s) => ranges.some((r) => r.intersectsNode(s))).map((s) => s.dataset.s!);
      for (const id of new Set(ids.flatMap((i) => linkedOf(align, i).trans))) {
        for (const el of root.querySelectorAll<HTMLElement>(`.ltx_s.tr[data-s="${CSS.escape(id)}"]`)) {
          el.classList.add(...classes);
          marked.push(el);
        }
      }
    };
    for (const a of anns) mark(a, ['ann-faint', `ann-faint-${lookName(a)}`, ...(a.note ? ['ann-faint-note'] : [])]);
    for (const e of exps) mark(e, ['ann-faint', 'ann-faint-exploration']);
    return () => marked.forEach((el) => el.classList.remove(...[...el.classList].filter((c) => c.startsWith('ann-faint'))));
  }, [body, orig, anns, exps, align, html]);
}

// useTranslation follows the reader's translation of the paper, once the
// text is ready: its status and estimate, and once it has started, its
// units, asked again every few seconds while it runs.
function useTranslation(id: number, ready: boolean) {
  const [view, setView] = useState<TranslationView | null>(null);
  const [units, setUnits] = useState<UnitView[] | null>(null);
  const url = `/api/papers/${id}/translation`;
  const loadText = () => api<{ translation: Translation; units: UnitView[] }>('GET', url + '/text').then((r) => {
    setUnits(r.units);
    setView((v) => ({ translation: r.translation, estimate: v?.estimate ?? null }));
  });
  useEffect(() => {
    setView(null);
    setUnits(null);
    if (!ready) return;
    api<TranslationView>('GET', url).then((v) => {
      setView(v);
      if (v.translation.state !== 'none') void loadText().catch(() => {});
    }).catch(() => {});
  }, [url, ready]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!view || !translating(view.translation)) return undefined;
    const t = setTimeout(() => { loadText().catch(() => {}); }, 3000);
    return () => clearTimeout(t);
  }, [view]); // eslint-disable-line react-hooks/exhaustive-deps
  const post = async (path: string) => {
    try {
      await api('POST', url + path);
      await loadText();
    } catch (ex) { toast.error(ex instanceof ApiError ? ex.message : '操作失败'); }
  };
  return { view, units, start: () => post(''), retry: (unit: string) => post(`/units/${encodeURIComponent(unit)}/retry`) };
}

// useLinked lights up, in the side-by-side view, a sentence and its
// counterpart on the other side as the reader hovers either (a tap on a
// touch screen); a paragraph kept whole lights up whole.
function useLinked(body: React.RefObject<HTMLDivElement | null>, align: Map<string, { orig: string[]; trans: string[] }>, on: boolean) {
  const lit = useRef<HTMLElement[]>([]);
  const clear = () => { lit.current.forEach((el) => el.classList.remove('linked')); lit.current = []; };
  const light = (e: ReactMouseEvent) => {
    const s = (e.target as Element).closest<HTMLElement>('.ltx_s[data-s]');
    clear();
    if (!on || !s || !body.current?.contains(s)) return;
    const l = linkedOf(align, s.dataset.s!);
    for (const id of new Set([...l.orig, ...l.trans])) {
      body.current.querySelectorAll<HTMLElement>(`.ltx_s[data-s="${CSS.escape(id)}"]`).forEach((el) => { el.classList.add('linked'); lit.current.push(el); });
    }
  };
  useEffect(() => { if (!on) clear(); }, [on]);
  return {
    onOver: (e: ReactMouseEvent) => { if (matchMedia('(hover: hover)').matches) light(e); },
    onOut: (e: ReactMouseEvent) => { if (matchMedia('(hover: hover)').matches && !(e.relatedTarget as Element | null)?.closest?.('.ltx_s.linked')) clear(); },
    onClick: (e: ReactMouseEvent) => { if (!matchMedia('(hover: hover)').matches) light(e); },
  };
}

// usePeek shows, in the translated view, a sentence's original once the
// reader has held the pointer on it for half a second.
function usePeek(body: React.RefObject<HTMLDivElement | null>, originals: Map<string, string> | undefined, on: boolean) {
  const [shown, setShown] = useState<{ html: string; x: number; y: number; below: boolean } | null>(null);
  const timer = useRef(0);
  const hide = () => { clearTimeout(timer.current); setShown(null); };
  useEffect(() => hide, [on]);
  return {
    shown: on ? shown : null,
    hide,
    onOver: (e: ReactMouseEvent) => {
      const s = (e.target as Element).closest<HTMLElement>('.ltx_s.tr[data-s]');
      if (!on || !s || !body.current?.contains(s) || !originals || !matchMedia('(hover: hover)').matches) return;
      if ((e.target as Element).closest('a.ltx_ref, .ltx_note_mark')) return;
      clearTimeout(timer.current);
      timer.current = window.setTimeout(() => {
        const html = originals.get(s.dataset.s!);
        if (!html) return;
        const r = s.getBoundingClientRect();
        const below = r.top < innerHeight / 2;
        setShown({ html, x: Math.min(Math.max(e.clientX, 180), innerWidth - 180), y: below ? r.bottom + 8 : r.top - 8, below });
      }, 500);
    },
    onOut: (e: ReactMouseEvent) => {
      if ((e.target as Element).closest('.ltx_s.tr[data-s]')) { clearTimeout(timer.current); setShown(null); }
    },
  };
}

function ReadButton({ read, onToggle }: { read: boolean; onToggle: () => void }) {
  return read
    ? <Button variant="ghost" size="sm" className="read-mark done" onClick={onToggle} title="标为未读"><Check />已读</Button>
    : <Button variant="outline" size="sm" className="read-mark" onClick={onToggle}><Check />标为已读</Button>;
}

function OutlineNav({ entries, active, onPick, titles }: { entries: OutlineEntry[]; active: string; onPick: (id: string) => void; titles?: Record<string, string> }) {
  const item = (e: OutlineEntry, sub: boolean) => (
    <a key={e.id} href={'#' + e.id} className={cn('op-item', sub && 'sub', e.id === active && 'active')}
      onClick={(ev) => { ev.preventDefault(); history.replaceState(null, '', '#' + e.id); onPick(e.id); }}>
      {titles?.[e.id] ? entryLabel({ ...e, title: titles[e.id] }) : entryLabel(e)}
    </a>
  );
  return (
    <nav className="on-page">
      <div className="on-page-title">节目录</div>
      {entries.map((e) => [item(e, false), ...(e.children ?? []).map((c) => item(c, true))])}
    </nav>
  );
}

// Waiting shows the text on its way, or why it will not come.
function Waiting({ p, status, onRetry }: { p: PaperDetail | null; status: TextStatus; onRetry: () => void }) {
  if (status.state === 'none') {
    return (
      <Empty glyph="无" title="arXiv 没有这篇论文的 HTML 版本">
        <div>{p ? <a className="underline" href={arxivURL(p.arxivId, 'pdf', p.version)} target="_blank" rel="noreferrer">在 arXiv 查看 PDF</a> : null}</div>
      </Empty>
    );
  }
  if (status.state === 'failed') {
    return (
      <Empty glyph="阙" title={`获取正文失败：${status.error || '未知原因'}`}>
        <Button variant="outline" size="sm" onClick={onRetry}><RotateCw />重试</Button>
      </Empty>
    );
  }
  return (
    <div className="paper-waiting" role="status">
      <p>{status.personal ? '正在从 arXiv 获取你的正文副本…' : '正在从 arXiv 获取正文…'}</p>
      <ReaderSkeleton />
    </div>
  );
}

function ReaderSkeleton() {
  return (
    <div className="reader-doc space-y-4">
      <Skeleton className="my-6 h-8 w-4/5" />
      {Array.from({ length: 8 }).map((_, i) => <Skeleton key={i} className="h-4" />)}
    </div>
  );
}

// useActiveSection follows the outline entry the reader has scrolled to.
function useActiveSection(entries: OutlineEntry[], ready: boolean): string {
  const [active, setActive] = useState('');
  useEffect(() => {
    if (!ready || !entries.length) return undefined;
    let frame = 0;
    const update = () => {
      frame = 0;
      const tops = entries.flatMap((e) => {
        const el = document.getElementById(e.id);
        return el ? [{ id: e.id, top: el.getBoundingClientRect().top }] : [];
      });
      setActive(activeSection(tops, LINE));
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(update); };
    update();
    addEventListener('scroll', onScroll, { passive: true });
    return () => { removeEventListener('scroll', onScroll); cancelAnimationFrame(frame); };
  }, [entries, ready]);
  return active;
}

// usePosition brings the reader back to the sentence they got to, and
// keeps the one they have in view as they read.
function usePosition(id: number, text: PaperText | null, from: string, body: React.RefObject<HTMLDivElement | null>) {
  const restored = useRef<number | null>(null);
  useEffect(() => {
    const root = body.current;
    if (!text || !root || restored.current === text.id) return undefined;
    restored.current = text.id;
    const target = location.hash ? document.getElementById(decodeURIComponent(location.hash.slice(1))) : from ? root.querySelector(`[data-s="${CSS.escape(from)}"]`) : null;
    if (target) scrollTo({ top: target.getBoundingClientRect().top + scrollY - LINE + 24 });
    let last = from;
    let timer = 0;
    const save = () => {
      // the first sentence that reaches below the line
      let s: string | undefined;
      for (const el of root.querySelectorAll<HTMLElement>('[data-s]')) {
        if (el.getBoundingClientRect().bottom > LINE) { s = el.dataset.s; break; }
      }
      if (!s || s === last) return;
      last = s;
      api('PUT', `/api/papers/${id}/reading`, { position: s }).catch(() => {});
    };
    const onScroll = () => { clearTimeout(timer); timer = window.setTimeout(save, 1200); };
    addEventListener('scroll', onScroll, { passive: true });
    return () => { removeEventListener('scroll', onScroll); clearTimeout(timer); };
  }, [id, text, from, body]);
}

interface Shown { kind: PreviewKind; html: string; x: number; y: number; below: boolean }

// usePreview previews, on hover (or a tap on a footnote or a citation),
// what a part of the text points at: a reference, a footnote, a figure,
// table or equation.
function usePreview(body: React.RefObject<HTMLDivElement | null>) {
  const [shown, setShown] = useState<Shown | null>(null);
  const timer = useRef(0);
  const hide = () => { clearTimeout(timer.current); timer.current = window.setTimeout(() => setShown(null), 180); };
  const keep = () => clearTimeout(timer.current);

  const target = (e: ReactMouseEvent): { el: HTMLElement; kind: PreviewKind } | null => {
    const el = (e.target as Element).closest<HTMLElement>('a.ltx_ref, .ltx_note_mark');
    if (!el || !body.current?.contains(el)) return null;
    const kind = previewKind({ tagName: el.tagName, className: el.className, href: el.getAttribute('href') ?? undefined, closestNote: !!el.closest('.ltx_note') });
    return kind ? { el, kind } : null;
  };
  const contentOf = (el: HTMLElement, kind: PreviewKind): string => {
    if (kind === 'note') return el.closest('.ltx_note')?.querySelector('.ltx_note_content')?.innerHTML ?? '';
    const to = document.getElementById(decodeURIComponent((el.getAttribute('href') ?? '').slice(1)));
    if (!to) return '';
    if (kind === 'cite') return to.innerHTML;
    // a section previews as its heading, anything else as itself
    if (to.tagName === 'SECTION') return to.querySelector('.ltx_title')?.outerHTML ?? '';
    return to.outerHTML.replace(/\sid="[^"]*"/g, '');
  };
  const show = (el: HTMLElement, kind: PreviewKind) => {
    const html = contentOf(el, kind);
    if (!html) return;
    const r = el.getBoundingClientRect();
    const below = r.top < innerHeight / 2;
    setShown({ kind, html, x: Math.min(Math.max(r.left + r.width / 2, 180), innerWidth - 180), y: below ? r.bottom + 8 : r.top - 8, below });
  };
  const onOver = (e: ReactMouseEvent) => {
    const t = target(e);
    if (!t || !matchMedia('(hover: hover)').matches) return;
    clearTimeout(timer.current);
    timer.current = window.setTimeout(() => show(t.el, t.kind), 250);
  };
  const onOut = (e: ReactMouseEvent) => { if (target(e)) hide(); };
  const onClick = (e: ReactMouseEvent) => {
    const t = target(e);
    if (!t || t.kind === 'ref') return;
    // a citation or a footnote shows in place rather than jumping away
    e.preventDefault();
    clearTimeout(timer.current);
    show(t.el, t.kind);
  };
  useEffect(() => {
    if (!shown) return undefined;
    const away = (e: PointerEvent) => { if (!(e.target as Element).closest('.paper-preview, a.ltx_ref, .ltx_note_mark')) setShown(null); };
    const gone = () => setShown(null);
    document.addEventListener('pointerdown', away);
    addEventListener('scroll', gone, { passive: true, once: true });
    return () => { document.removeEventListener('pointerdown', away); removeEventListener('scroll', gone); };
  }, [shown]);
  return { shown, onOver, onOut, onClick, keep, hide };
}

function PreviewBox({ kind, html, x, y, below, onEnter, onLeave }: Shown & { onEnter: () => void; onLeave: () => void }) {
  return createPortal(
    <div className={cn('paper-preview', kind, below ? 'below' : 'above')} style={{ left: x, top: y }} role="tooltip" onMouseEnter={onEnter} onMouseLeave={onLeave}>
      <div className="paper-text" dangerouslySetInnerHTML={{ __html: html }} />
    </div>,
    document.body,
  );
}
