import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { ArrowLeft, Check, Languages, List, Maximize2, Minimize2, Replace, Rows2, RotateCw } from 'lucide-react';
import { OnPageSide, OnPageToc, TocTab, type TocItem } from '@/components/on-page-toc';
import { Lightbox, openPicture, type Picture } from '@/components/zoom';
import { toast } from 'sonner';
import { Annotator, TOC_TAB_MEDIA, type LookupArgs, type Mapped, type Placeable } from '@/components/annotator';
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
import { useMedia } from '@/lib/use-media';
import { useNarrow } from '@/lib/use-narrow';
import { nearest } from '@/lib/hover-near';
import { cn } from '@/lib/utils';
import { originalCopy, spanOf, translatedDoc, translatedSentences } from '@/lib/translated-doc';
import { alignment, findAcross, headingTitles, linkedOf, originalSentences, type Linked, type UnitView } from '@/lib/translation-align';
import { TextMap } from '@/lib/annotations';
import { estimateText, translating, updatable, type Translation, type TranslationView } from '@/lib/translation';
import { useLookupMode, useUser } from '@/lib/session';

interface PaperText { id: number; source: string; version?: number; html: string; outline: OutlineEntry[] }

// the line under the top bars where a section counts as reached, and where
// the sentence read last is looked for
const LINE = 150;

type View = 'original' | 'translated' | 'compare';
const WIDE_KEY = 'keine:paper-wide';

// PaperReadView reads a paper as a lesson is read: the way back at
// the left, the text, the section outline at the right. A glass dock at
// the bottom right picks the view (#256): the original, as it opens, the
// translation in its place, or both, each paragraph over its translation;
// and widens the text, the outline tucked into a tab at the right edge
// that slides it out when pointed at.
export function PaperReadView({ id }: { id: number }) {
  const narrow = useNarrow();
  const barShown = useLessonBar(narrow);
  const [p, setP] = useState<PaperDetail | null>(null);
  const [status, setStatus] = useState<TextStatus | null>(null);
  const [text, setText] = useState<PaperText | null>(null);
  const [err, setErr] = useState('');
  const [read, setRead] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [lightbox, setLightbox] = useState<Picture | null>(null);
  const body = useRef<HTMLDivElement>(null);
  // the rendered text and the rail of notes, for the annotator
  const [textEl, setTextEl] = useState<HTMLDivElement | null>(null);
  const [rail, setRail] = useState<HTMLElement | null>(null);
  // where the annotator puts the button of the paper's explorations (#286):
  // the narrow top bar, or the dock
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null);
  const [dockSlot, setDockSlot] = useState<HTMLElement | null>(null);
  const asked = useRef(false);
  const tr = useTranslation(id, status?.state === 'ready');
  // the original, unless a link asks for the translation (an annotation made on it, from the notes page)
  const [chosen, setChosen] = useState<View>(() => (new URLSearchParams(location.search).get('view') === 'translated' ? 'translated' : 'original'));
  const [wide, setWide] = useState(() => localStorage.getItem(WIDE_KEY) === '1');
  const tocTab = useMedia(TOC_TAB_MEDIA);
  // the translated views need a translation that has started
  const view: View = tr.units ? chosen : 'original';
  const align = useMemo(() => alignment(tr.units ?? []), [tr.units]);
  // a change of view or width keeps the reader where they were
  const keep = useKeepPlace(body, align, `${view} ${wide}`);
  const widen = (v: boolean) => { keep(); setWide(v); localStorage.setItem(WIDE_KEY, v ? '1' : ''); };
  // a pick is not kept: the paper opens as the original next time
  const choose = (v: View) => { keep(); setChosen(v); };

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
  const titles = useMemo(() => (view === 'translated' && tr.units ? headingTitles(tr.units) : undefined), [view, tr.units]);
  const linked = useLinked(body, align, view === 'compare');
  // the original text, out of sight, which a selection in the translation
  // is mapped onto (#257)
  const [orig, setOrig] = useState<HTMLDivElement | null>(null);
  // (kept while the view is translated: laid is laid out again each time the translation is asked for)
  const translatedShown = !!laid;
  const origHTML = useMemo(() => ({ __html: translatedShown && text ? originalCopy(text.html) : '' }), [translatedShown, text]);
  const mapSelection = (range: Range): Mapped | null => {
    if (!body.current || !orig) return null;
    const ids = translatedSentences(range, body.current);
    if (!ids.length) return null;
    const r = spanOf(orig, originalSentences(ids, align));
    const map = new TextMap(orig);
    const q = r ? map.quote(r) : null;
    return q && { quote: { ...q, translated: range.toString().trim() }, at: map.rangeOf(r!) };
  };
  // a mark made on the translation, found there: the translated
  // sentences of the original ones its quote is in, narrowed to its
  // translated words when they are still there
  const placeQuote = useMemo(() => {
    if (!laid || !orig) return undefined;
    const map = new TextMap(orig);
    return (q: Placeable): Range[] | null => {
      const root = body.current;
      const ranges = map.place(q);
      if (!root || !ranges) return null;
      const ids = [...orig.querySelectorAll<HTMLElement>('.ltx_s[data-s]')].filter((s) => ranges.some((r) => r.intersectsNode(s))).map((s) => s.dataset.s!);
      const els = [...new Set(ids.flatMap((i) => linkedOf(align, i).trans))]
        .flatMap((id) => [...root.querySelectorAll<HTMLElement>(`.ltx_s.tr[data-s="${CSS.escape(id)}"]`)]);
      if (!els.length) return null;
      return (q.translated && narrowed(els, q.translated)) || els.map((el) => { const r = document.createRange(); r.selectNodeContents(el); return r; });
    };
  }, [laid, orig, align]);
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
  const outlineNav = <OnPageToc title={p?.title ?? '论文'} items={outlineItems(text?.outline ?? [], titles)} active={active} onPick={jump} onTop={() => setDrawer(false)} />;
  const activeLabel = outlineItems(text?.outline ?? [], titles).find((i) => i.id === active)?.label ?? '目录';
  // a failed unit's 重试, in the text
  const onText = (e: ReactMouseEvent) => {
    const b = (e.target as Element).closest<HTMLElement>('[data-retry]');
    if (b) { void tr.retry(b.dataset.retry!); return; }
    // a figure's image opens in the lightbox
    const img = (e.target as Element).closest('img');
    if (img && body.current?.contains(img)) { openPicture(img, setLightbox); return; }
    linked.onClick(e);
    preview.onClick(e);
  };

  return (
    <div className={cn('page enter docs paper-docs with-notes', view === 'compare' && 'compare', wide && !narrow && 'wide')}>
      {narrow ? createPortal(
        <header className={cn('lesson-bar', !barShown && 'away')} inert={!barShown}>
          <Link className="lesson-bar-btn" href={`/papers/${id}`} aria-label="返回论文"><ArrowLeft /></Link>
          <span className="lesson-bar-title">{p?.title ?? ''}</span>
          <span className="lesson-bar-slot" ref={setBarSlot} />
          <button type="button" className="lesson-bar-btn" aria-label="目录" onClick={() => setDrawer(true)} disabled={!text}><List /></button>
        </header>,
        document.body,
      ) : null}
      <aside className="docs-side docs-left paper-left" aria-label="返回">
        <Link className="back" href={`/papers/${id}`}><ArrowLeft />返回论文</Link>
      </aside>
      <div className="docs-main">
        {err ? <Empty glyph="阙" title={err} /> : null}
        {!err && status && !text ? <Waiting p={p} status={status} onRetry={retry} /> : null}
        {text ? (
          <article className={cn('paper-doc fresh', view !== 'original' && `view-${view}`)} onClick={onText}
            onMouseOver={preview.onOver} onMouseOut={preview.onOut} onMouseMove={linked.onMove} onMouseLeave={linked.onLeave}>
            <div className="paper-text" ref={(el) => { body.current = el; setTextEl(el); }} dangerouslySetInnerHTML={html} />
            <div className="paper-source">{textSource({ state: 'ready', source: text.source as 'arxiv' | 'ar5iv', version: text.version, personal: false })} · <a href={arxivURL(p?.arxivId ?? '', 'abs')} target="_blank" rel="noreferrer">在 arXiv 查看</a></div>
            <div className="done-bar">
              {read ? <><span className="ok"><Check />这篇论文已读</span><Button variant="text" size="bare" onClick={() => markRead(false)}>标为未读</Button></>
                : <><span>读完了?</span><Button variant="outline" size="sm" onClick={() => markRead(true)}><Check />标为已读</Button></>}
            </div>
          </article>
        ) : null}
        {text ? <Annotator key={`annotations-${text.id}-${view}`} paperId={id} root={textEl} rail={rail} barSlot={narrow ? barSlot : null} dockSlot={narrow ? null : dockSlot} translation={view !== 'original'} original={view !== 'translated'}
          mapSelection={view === 'original' ? undefined : mapSelection} placeQuote={view === 'original' ? undefined : placeQuote} lookup={lookup} /> : null}
        {laid ? <div className="paper-text paper-original" ref={setOrig} hidden aria-hidden dangerouslySetInnerHTML={origHTML} /> : null}
        {!err && !status ? <ReaderSkeleton /> : null}
      </div>
      <aside className="docs-notes" ref={setRail} aria-label="笔记" />
      <OnPageSide label="目录">{text ? outlineNav : null}</OnPageSide>
      {/* over the page, out of its entrance animation's transform, which would hold them */}
      {text && (wide || tocTab) && !narrow ? <TocTab slim={tocTab} label={activeLabel}>{outlineNav}</TocTab> : null}
      <Drawer open={drawer} onOpenChange={setDrawer} side="right" title="目录">{outlineNav}</Drawer>
      {text ? createPortal(<Dock view={view} onChoose={choose} t={tr.view} onStart={tr.start} onUpdate={tr.update} wide={wide} onWide={narrow ? null : () => widen(!wide)} onToc={narrow ? null : () => setDrawer(true)} slot={setDockSlot} />, document.body) : null}
      {lightbox ? <Lightbox picture={lightbox} onClose={() => setLightbox(null)} /> : null}
      {preview.shown ? <PreviewBox {...preview.shown} onEnter={preview.keep} onLeave={preview.hide} /> : null}
    </div>
  );
}

// Dock is the glass dock at the bottom right. At its top, slot, where
// the annotator puts the button of the paper's explorations (#286). 翻译 opens, above
// it, the translation in the original's place and both, one over the
// other (picked again, back to the original); before the full translation
// has started, 翻译全文 with what it is expected to cost; while it runs,
// its progress; once through with units translated with an older
// version of the prompt, 更新译文 with what that costs. Below, 宽屏 widens the text, and where the outline has no
// column, 目录 opens it.
function Dock({ view, onChoose, t, onStart, onUpdate, wide, onWide, onToc, slot }: {
  view: View; onChoose: (v: View) => void; t: TranslationView | null; onStart: () => void; onUpdate: () => void;
  wide: boolean; onWide: (() => void) | null; onToc: (() => void) | null; slot: (el: HTMLElement | null) => void;
}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const none = !t || t.translation.state === 'none';
  const mode = useLookupMode();
  const canTranslate = mode !== 'dict';
  useEffect(() => {
    if (!open) return undefined;
    const away = (e: PointerEvent) => { if (!box.current?.contains(e.target as Node)) setOpen(false); };
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    document.addEventListener('pointerdown', away);
    addEventListener('keydown', esc);
    return () => { document.removeEventListener('pointerdown', away); removeEventListener('keydown', esc); };
  }, [open]);
  const pick = (v: View) => { onChoose(view === v ? 'original' : v); setOpen(false); };
  const item = (v: View, label: string, icon: React.ReactNode) => (
    <button type="button" className={cn('dock-btn', view === v && 'on')} role="radio" aria-checked={view === v} aria-label={label} title={label} onClick={() => pick(v)} tabIndex={open ? 0 : -1}>{icon}</button>
  );
  return (
    <div className="paper-dock" ref={box}>
      <div className={cn('dock-more', open && 'open')} role="radiogroup" aria-label="视图" inert={!open}>
        {none ? (
          <div className="dock-start">
            {t?.estimate ? <Button variant="ghost" size="sm" disabled={!canTranslate} onClick={() => { onStart(); }}><Languages />翻译全文</Button> : null}
            <span className="dock-note">
              {!t?.estimate
                ? (mode === 'api' ? '还没有配置外接翻译 API 的 key' : '全文翻译暂不可用')
                : canTranslate
                  ? estimateText(t.estimate)
                  : '要在「我的」里开启 AI 释义或外接翻译 API'}
            </span>
          </div>
        ) : (
          <>
            {updatable(t.translation) ? (
              <div className="dock-start">
                <Button variant="ghost" size="sm" disabled={!canTranslate} onClick={onUpdate}><RotateCw />更新译文</Button>
                <span className="dock-note">
                  {t.translation.outdated} 段是旧版译法
                  {canTranslate ? (t.estimate ? ` · ${estimateText(t.estimate)}` : '') : ' · 要在「我的」里开启 AI 释义或外接翻译 API'}
                </span>
              </div>
            ) : null}
            <TranslationProgress t={t.translation} />
            {item('compare', '双语对照', <Rows2 />)}
            {item('translated', '译文替换原文', <Replace />)}
          </>
        )}
      </div>
      <div className="dock-bar">
        <span className="contents" ref={slot} />
        <button type="button" className={cn('dock-btn', (view !== 'original' || open) && 'on')} aria-expanded={open} aria-label="翻译" title="翻译" onClick={() => setOpen((o) => !o)}>
          <Languages />
          {t && translating(t.translation) ? <span className="dock-dot" /> : null}
        </button>
        {onWide ? <button type="button" className={cn('dock-btn dock-wide', wide && 'on')} aria-pressed={wide} aria-label={wide ? '退出宽屏' : '宽屏'} title={wide ? '退出宽屏' : '宽屏'} onClick={onWide}>{wide ? <Minimize2 /> : <Maximize2 />}</button> : null}
        {onToc ? <button type="button" className="dock-btn dock-toc" aria-label="目录" title="目录" onClick={onToc}><List /></button> : null}
      </div>
    </div>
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

// useTranslation follows the reader's translation of the paper, once the
// text is ready: its status and estimate, and once it has started, its
// units, asked again every few seconds while it runs.
function useTranslation(id: number, ready: boolean) {
  const user = useUser();
  const mode = useLookupMode();
  const apiKey = `${user?.translationApi?.provider ?? ''}:${user?.translationApi?.configured ?? false}`;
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
  }, [url, ready, mode, apiKey]); // eslint-disable-line react-hooks/exhaustive-deps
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
  return { view, units, start: () => post(''), update: () => post('/update'), retry: (unit: string) => post(`/units/${encodeURIComponent(unit)}/retry`) };
}

// useLinked lights up, in the side-by-side view, a sentence and its
// counterpart on the other side as the reader hovers either (a tap on a
// touch screen); a paragraph kept whole lights up whole. A sentence is
// hovered over its words and the space around them (LINK_REACH), and
// stays lit while the pointer is within that reach or until it reaches
// another, so the gaps between lines and sentences do not make it flicker.
const LINK_REACH = { x: 12, y: 8 };
const SENTENCE = '.ltx_s[data-s]';
function useLinked(body: React.RefObject<HTMLDivElement | null>, align: Map<string, Linked>, on: boolean) {
  const lit = useRef<HTMLElement[]>([]);
  const litKey = useRef('');
  const frame = useRef(0);
  const clear = () => { lit.current.forEach((el) => el.classList.remove('linked')); lit.current = []; litKey.current = ''; };
  const light = (s: HTMLElement) => {
    const l = linkedOf(align, s.dataset.s!);
    const key = [...l.orig, '|', ...l.trans].join(' ');
    if (key === litKey.current) return;
    clear();
    litKey.current = key;
    for (const id of new Set([...l.orig, ...l.trans])) {
      body.current!.querySelectorAll<HTMLElement>(`.ltx_s[data-s="${CSS.escape(id)}"]`).forEach((el) => { el.classList.add('linked'); lit.current.push(el); });
    }
  };
  // the sentence the point is on or in reach of: among those lit and those
  // of the block it is in
  const at = (t: Element, x: number, y: number): HTMLElement | null => {
    const root = body.current;
    if (!root || !root.contains(t)) return null;
    const direct = t.closest<HTMLElement>(SENTENCE);
    if (direct && root.contains(direct)) return direct;
    // off any block (the margins of the text): only the one lit, not every sentence of the paper
    const block = t.closest('.cmp-row, figure, .ltx_title, .ltx_para, p');
    const inBlock = block && root.contains(block) ? [...block.querySelectorAll<HTMLElement>(SENTENCE)] : [];
    const cands = [...new Set([...lit.current, ...inBlock])];
    const i = nearest(cands.map((el) => [...el.getClientRects()]), { x, y }, LINK_REACH);
    return i < 0 ? null : cands[i];
  };
  const hover = (t: Element, x: number, y: number) => {
    const s = at(t, x, y);
    if (s) light(s);
    else clear();
  };
  useEffect(() => { if (!on) clear(); }, [on]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => cancelAnimationFrame(frame.current), []);
  const canHover = () => matchMedia('(hover: hover)').matches;
  return {
    onMove: (e: ReactMouseEvent) => {
      if (!on || !canHover()) return;
      const t = e.target as Element;
      const { clientX: x, clientY: y } = e;
      cancelAnimationFrame(frame.current);
      frame.current = requestAnimationFrame(() => hover(t, x, y));
    },
    onLeave: () => { cancelAnimationFrame(frame.current); clear(); },
    onClick: (e: ReactMouseEvent) => { if (on && !canHover()) hover(e.target as Element, e.clientX, e.clientY); },
  };
}

// useKeepPlace keeps the reader at the sentence they were reading through
// a change of layout (key): keep, called just before it, notes the first
// sentence reaching below the line and where it is on the screen; once the
// change is on the page, that sentence, or its counterpart in the text now
// shown, is put back there (again once the columns' widths and images above have settled).
function useKeepPlace(body: React.RefObject<HTMLDivElement | null>, align: Map<string, Linked>, key: string) {
  const kept = useRef<{ id: string; top: number } | null>(null);
  useLayoutEffect(() => {
    const k = kept.current;
    const root = body.current;
    kept.current = null;
    if (!k || !root) return undefined;
    const l = linkedOf(align, k.id);
    const find = () => {
      for (const id of [k.id, ...l.orig, ...l.trans]) {
        const sel = `[data-s="${CSS.escape(id)}"]`;
        const el = root.querySelector(`${sel}:not(.tr)`) ?? root.querySelector(sel);
        if (el) return el;
      }
      return null;
    };
    const aim = () => {
      const el = find();
      if (el) scrollTo({ top: el.getBoundingClientRect().top + scrollY - k.top, behavior: 'instant' });
    };
    aim();
    const t = window.setTimeout(aim, 450);
    return () => clearTimeout(t);
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  return () => {
    const root = body.current;
    if (!root) return;
    for (const el of root.querySelectorAll<HTMLElement>('[data-s]')) {
      const r = el.getBoundingClientRect();
      if (r.bottom > LINE && r.height > 0) { kept.current = { id: el.dataset.s!, top: r.top >= 0 ? r.top : LINE - 24 }; return; }
    }
  };
}

// narrowed is the ranges of the translated words in the sentences els,
// read in order; null when they are not there.
function narrowed(els: HTMLElement[], words: string): Range[] | null {
  const nodes: Text[] = [];
  for (const el of els) {
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    for (let n = w.nextNode(); n; n = w.nextNode()) nodes.push(n as Text);
  }
  const at = findAcross(nodes.map((n) => n.data), words);
  if (!at) return null;
  const r = document.createRange();
  r.setStart(nodes[at.start[0]], at.start[1]);
  r.setEnd(nodes[at.end[0]], at.end[1]);
  return [r];
}

// outlineItems is a paper's outline as its toc's items: each section,
// then its subsections; titles, in the translated views, the sections'
// translated titles.
function outlineItems(entries: OutlineEntry[], titles?: Record<string, string>): TocItem[] {
  const item = (e: OutlineEntry, sub: boolean) => ({ id: e.id, sub, label: entryLabel(titles?.[e.id] ? { ...e, title: titles[e.id] } : e) });
  return entries.flatMap((e) => [item(e, false), ...(e.children ?? []).map((c) => item(c, true))]);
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
