import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Languages, MessageCircleQuestionMark, NotebookPen, Pencil, Sparkles, Telescope, Trash2, Underline } from 'lucide-react';
import { toast } from 'sonner';
import { AnalysisPopover, type Anchor } from '@/components/analysis-popover';
import { api, ApiError } from '@/lib/api';
import { ANNOTATION_HASH, COLOR_LABEL, HIGHLIGHT_COLORS, TextMap, lookName, type Annotation, type Look, type Quote } from '@/lib/annotations';
import { ExplorationCard } from '@/components/exploration-card';
import { ExplorationList, ExplorationsDock } from '@/components/exploration-list';
import { ENTRY, ExplorationSheet, useSheet } from '@/components/exploration-sheet';
import { ExplorationZoom } from '@/components/exploration-zoom';
import { resolveExplorationDeepLink } from '@/lib/background-tasks';
import { getExploration, listedExplorations, listExplorations, overlapping, OVERLAP_TEXT, placePath, type Exploration, type ExplorationDetail, type Place } from '@/lib/explorations';
import { setParam, useSearch } from '@/lib/router';
import { Floating, spotOf, useFinishedSelection, type Spot } from '@/components/selection-bar';
import { scrollThen } from '@/lib/scroll-settle';
import { useMedia } from '@/lib/use-media';
import { claimTap } from '@/lib/use-lesson-bar';
import { unavailableText } from '@/lib/ai';
import { useUser } from '@/lib/session';
import { cn, highlightsSupported } from '@/lib/utils';

// one CSS highlight per look; underlines paint above highlights so an
// underline inside a highlight stays visible, and the annotation in focus
// (its note card picked, or its note being written) paints above both
const LOOKS = ['underline', ...HIGHLIGHT_COLORS] as const;
const highlightName = (look: string) => `ann-${look}`;
const ACTIVE = 'ann-active';
// the annotation the notes page jumped to, blinking
const FLASH = 'ann-flash';
export const supported = highlightsSupported;

// Wide screens keep notes in a rail beside the text (see .docs-notes in
// styles.css, which shows the rail at the same width); narrower ones show a
// note in the bar that opens on its annotation.
export const NOTE_RAIL_MEDIA = '(min-width: 1181px)';
// Where the rail takes the on-page toc's column: the toc is in a tab at the
// right edge (TocTab) instead. It matches the same range in styles.css.
export const TOC_TAB_MEDIA = '(min-width: 1181px) and (max-width: 1439.98px)';
// the gap between stacked cards in the rail
const CARD_GAP = 8;
// how far a pinned passage's card reaches past its text, each side
const PASSAGE_PAD_X = 4;
const PASSAGE_PAD_Y = 2;

const failed = (ex: unknown) => toast.error(ex instanceof ApiError ? ex.message : '操作失败');

// useTextMap maps the rendered text under root, afresh whenever React
// re-renders nodes inside it
export function useTextMap(root: HTMLElement | null) {
  const [version, setVersion] = useState(0);
  useEffect(() => {
    if (!root) return undefined;
    const mo = new MutationObserver(() => setVersion((v) => v + 1));
    mo.observe(root, { childList: true, subtree: true, characterData: true });
    // the map of the first render may be of what root held before this
    // commit replaced it (a paper's view switched, #257): map it again
    setVersion((v) => v + 1);
    return () => mo.disconnect();
  }, [root]);
  return useMemo(() => (root ? new TextMap(root) : null), [root, version]); // eslint-disable-line react-hooks/exhaustive-deps
}

// Placeable is what a mark is found by: its original quote, where the
// server found it, and on a paper's translation the translated words.
export interface Placeable { quote: string; range: { start: number; end: number } | null; translated?: string }

// Mapped is a selection as a mark keeps it: its quote, and where it is in
// the original text, as the server counts ranges.
export interface Mapped { quote: Quote | null; at: { start: number; end: number } | null }

// sameText picks the marks made on the same text as one with translated:
// the translation's or the original's, which never clash
const sameText = (translated?: string) => (m: { translated?: string }) => !!m.translated === !!translated;

// the first line box an annotation's text sits on
export const firstLine = (ranges: Range[]) => ranges.flatMap((r) => Array.from(r.getClientRects())).find((c) => c.width > 0 && c.height > 0) ?? null;

// a note being written: on a selection not yet annotated, or on an annotation
type Editing =
  | { spot: Spot; quote: Quote; ranges: Range[]; look: Look; draft: string }
  | { spot: Spot; id: number; draft: string };

// Annotator lets the reader underline and highlight the text of a lesson and
// note on what he marks: selecting text offers a toolbar, clicking an
// annotation offers to restyle or delete it (each of several, where they
// overlap) and to write its note. On wide screens the notes sit as cards in
// the rail, each level with the line its annotation starts on; elsewhere the
// bar shows them. Explorations' passages show raised off the page on any
// screen; picked, an exploration's card opens in the rail on a wide one,
// and rises from the foot of a narrow one. The annotations are painted with the CSS Custom Highlight
// API, so the rendered Markdown is never touched.
// onPending hears how many of the reader's annotations on the lesson await
// migration; only attached annotations show in the text. On a narrow
// screen the lesson's top bar holds, in barSlot, how many explorations the
// lesson has, which opens their list.
// It works on a lesson (courseId and lessonId) or on a paper (paperId,
// #252, #253). On a paper's translation (#257), mapSelection turns a
// selection in the translated text into the original's quote it stands
// for and where it is (null when it is not in the translation), and placeQuote finds a
// mark in the translation by that quote. The original and the translation
// keep their marks apart: those made on the translation show where it
// shows (translation), those made on the original where the original
// does (original; in the side-by-side view (对照), both, each on its own side, and
// a selection is the translation's when it touches it, else the
// original's). lookup, on a
// paper (#258), offers 翻译 beside 分析 for a selection of the original
// text and is the card it opens; the card's 分析 analyses the selection.
export interface LookupArgs { quote: Quote; range: Range; analyze: () => void; ask: () => void; close: () => void }
export function Annotator({ courseId = 0, lessonId = 0, paperId, root, rail, barSlot, dockSlot, onPending, translation = false, original = true, mapSelection, placeQuote, lookup }: {
  courseId?: number; lessonId?: number; paperId?: number; root: HTMLElement | null; rail: HTMLElement | null; barSlot?: HTMLElement | null; dockSlot?: HTMLElement | null; onPending?: (n: number) => void;
  translation?: boolean; original?: boolean; mapSelection?: (range: Range) => Mapped | null; placeQuote?: (q: Placeable) => Range[] | null; lookup?: (sel: LookupArgs) => ReactNode;
}) {
  const place: Place = paperId ? { paperId } : { courseId, lessonId };
  // the marks of the text that shows: the translation's, the original's or both
  const ownText = (m: { translated?: string }) => (m.translated ? translation : original);
  const annotationsPath = placePath(place) + '/annotations';
  const [anns, setAnns] = useState<Annotation[]>([]);
  const map = useTextMap(root);
  // a mark on the translation is found through the original (placeQuote), none until it can be
  const where = (m: Placeable) => (m.translated ? placeQuote?.(m) ?? null : map?.place(m) ?? null);
  const placed = useMemo(() => {
    const out = new Map<number, Range[]>();
    if (map) for (const a of anns) { const r = where(a); if (r) out.set(a.id, r); }
    return out;
  }, [map, anns, placeQuote]); // eslint-disable-line react-hooks/exhaustive-deps
  // the reader's explorations on the text: all of them (allExps), and those
  // on the text that shows (exps), the only ones placed in it
  const [allExps, setExps] = useState<Exploration[]>([]);
  const exps = useMemo(() => allExps.filter(ownText), [allExps, translation, original]); // eslint-disable-line react-hooks/exhaustive-deps
  const placedExps = useMemo(() => {
    const out = new Map<number, Range[]>();
    if (map) for (const e of exps) { const r = where(e); if (r) out.set(e.id, r); }
    return out;
  }, [map, exps, placeQuote]); // eslint-disable-line react-hooks/exhaustive-deps
  // the exploration whose card is picked; reveal: bring its card into view
  const [activeExp, setActiveExp] = useState<number | null>(null);
  const [reveal, setReveal] = useState(0);
  // the exploration whose card is open in the rail (#180); busy: a dialog
  // of that card's is up (its dialogue, the delete confirmation), which
  // takes presses and Esc for itself
  const [openExp, setOpenExp] = useState<number | null>(null);
  const cardBusy = useRef(false);
  const [pick, setPick] = useState<{ spot: Spot; quote: Quote; range: Range; overlaps: boolean } | null>(null);
  // the selection 翻译 was asked of (#258)
  const [looking, setLooking] = useState<{ spot: Spot; quote: Quote; range: Range } | null>(null);
  const [open, setOpen] = useState<{ spot: Spot; ids: number[] } | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);
  // the annotation whose note card is picked, or whose text was clicked
  const [active, setActive] = useState<number | null>(null);
  const bar = useRef<HTMLDivElement>(null);
  // wide: the rail beside the text, with the cards in it, and 分析
  const wide = useMedia(NOTE_RAIL_MEDIA);
  const railed = wide && !!rail;
  // a narrow screen's sheet of explorations (see exploration-sheet.ts)
  // the system back on an analysis not yet pinned asks first, as closing
  // it any other way does: the back is held, its entry put back, and the
  // analysis asked to close; leaving is set once it goes for good
  const analysisUp = useRef(false);
  const leavingAnalysis = useRef(false);
  const closeAnalysis = useRef(() => {});
  const [sheet, sheetDispatch] = useSheet(() => {
    if (!analysisUp.current || leavingAnalysis.current) return false;
    history.pushState(ENTRY, '');
    closeAnalysis.current();
    return true;
  });
  const sheetUp = !wide && sheet.detent !== 'closed';
  // the exploration the sheet holds, if it holds one
  const sheetExp = sheet.body?.kind === 'exploration' ? sheet.body.id : null;
  const expsRef = useRef(exps);
  expsRef.current = exps;
  // 分析 is greyed out with the reason until the assistant is set up ('' once it is)
  const user = useUser();
  const unavailable = !user || user.aiAvailable ? '' : unavailableText(user.aiProblem, user.role === 'admin');
  const [analysis, setAnalysis] = useState<{ mode: 'analyze' | 'ask'; quote: Quote; ranges: Range[]; at: Anchor | null } | null>(null);
  analysisUp.current = !wide && sheet.body?.kind === 'analysis' && !!analysis;
  if (sheet.detent === 'closed') leavingAnalysis.current = false;
  const analyzing = useRef(false);
  analyzing.current = !!analysis;

  useEffect(() => {
    let alive = true;
    api<{ annotations: Annotation[] }>('GET', annotationsPath)
      .then((r) => {
        if (!alive) return;
        setAnns(r.annotations.filter((a) => a.state === 'attached' && ownText(a)));
        onPending?.(r.annotations.filter((a) => a.state === 'pending').length);
      }).catch(() => {});
    return () => { alive = false; };
  }, [annotationsPath]); // eslint-disable-line react-hooks/exhaustive-deps

  const [deepZoom, setDeepZoom] = useState<{ detail: ExplorationDetail; nodeId?: number } | null>(null);
  const [deepNodeId, setDeepNodeId] = useState<number | undefined>(undefined);
  const search = useSearch();
  useEffect(() => resolveExplorationDeepLink({
    search,
    wide,
    clearParams: () => {
      setParam('exploration', '');
      setParam('node', '');
    },
    openNarrow: (target) => {
      setDeepNodeId(target.nodeId);
      sheetDispatch({ type: 'openFull', id: target.explorationId, y: scrollY });
    },
    fetchDetail: getExploration,
    openDesktop: (detail, nodeId) => {
      setOpen(null);
      setEditing(null);
      setActive(null);
      setActiveExp(detail.id);
      setOpenExp(null);
      setDeepZoom({ detail, nodeId });
    },
    onError: (ex) => {
      toast.error(ex instanceof ApiError ? ex.message : '探索打不开，请稍后再试');
    },
  }), [search, wide, sheetDispatch]);

  useEffect(() => {
    let alive = true;
    listExplorations(place).then((list) => { if (alive) setExps(list); }).catch(() => {});
    return () => { alive = false; };
  }, [annotationsPath]); // eslint-disable-line react-hooks/exhaustive-deps

  // the sheet goes once the reader reads on under it; a wide screen closes it
  useEffect(() => {
    if (!sheetUp) return undefined;
    const onScroll = () => sheetDispatch({ type: 'scroll', y: scrollY });
    addEventListener('scroll', onScroll, { passive: true });
    return () => removeEventListener('scroll', onScroll);
  }, [sheetUp, sheetDispatch]);
  useEffect(() => {
    if (!wide) return;
    sheetDispatch({ type: 'close' });
    sheetDispatch({ type: 'tapText' });
  }, [wide, sheetDispatch]);

  // a pinned passage clicked in the text brings its card into view
  useEffect(() => {
    if (!reveal || activeExp == null) return;
    document.querySelector(`.exp-card[data-exploration="${activeExp}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  }, [reveal]); // eslint-disable-line react-hooks/exhaustive-deps

  // paint
  useEffect(() => {
    if (!supported()) return undefined;
    for (const look of LOOKS) {
      const h = new Highlight(...anns.filter((a) => lookName(a) === look).flatMap((a) => placed.get(a.id) ?? []));
      h.priority = look === 'underline' ? 1 : 0;
      CSS.highlights.set(highlightName(look), h);
    }
    return () => { for (const look of LOOKS) CSS.highlights.delete(highlightName(look)); };
  }, [anns, placed]);

  // paint the annotation in focus
  const focused = analysis ? analysis.ranges : editing ? ('id' in editing ? placed.get(editing.id) : editing.ranges) : (active != null ? placed.get(active) : undefined);
  useEffect(() => {
    if (!supported()) return undefined;
    const h = new Highlight(...(focused ?? []));
    h.priority = 2;
    CSS.highlights.set(ACTIVE, h);
    return () => { CSS.highlights.delete(ACTIVE); };
  }, [focused]);

  // opened at "#annotation-<id>" (from the notes page): bring that annotation
  // into view and flash it, once it is on the page
  const jumped = useRef(false);
  const [flash, setFlash] = useState<Range[] | null>(null);
  useEffect(() => {
    if (jumped.current || !location.hash.startsWith(ANNOTATION_HASH)) return;
    const id = Number(location.hash.slice(ANNOTATION_HASH.length));
    if (!placed.has(id)) return;
    jumped.current = true;
    const ranges = placed.get(id)!;
    // images above it may still be growing the text: aim again once they settled
    const aim = () => { const line = firstLine(ranges); if (line) window.scrollTo({ top: line.top + scrollY - innerHeight / 3, behavior: 'instant' }); };
    aim();
    window.setTimeout(aim, 350);
    // on, off, on, off: a short blink, left to run out should the lesson close
    [0, 350, 550, 1100].forEach((at, i) => window.setTimeout(() => setFlash(i % 2 ? null : ranges), at));
  }, [placed]);
  useEffect(() => {
    if (!supported() || !flash) return undefined;
    const h = new Highlight(...flash);
    h.priority = 3;
    CSS.highlights.set(FLASH, h);
    return () => { CSS.highlights.delete(FLASH); };
  }, [flash]);

  // a finished selection inside the text offers the toolbar
  useFinishedSelection(bar, () => {
    // while an analysis is open, a new selection only asks to close it
    if (!map || !root || analyzing.current) return;
    const s = getSelection();
    if (!s || s.isCollapsed || !s.rangeCount) { setPick(null); return; }
    const range = s.getRangeAt(0);
    const inside = root.contains(range.commonAncestorContainer);
    // on the translation, what maps to the original; a selection of the
    // original that shows (beside its translation, in the side-by-side view) is the original's
    const onTranslation = translation ? mapSelection?.(range) ?? null : null;
    const mapped = !inside ? null : onTranslation ?? (original ? { quote: map.quote(range), at: map.rangeOf(range) } : null);
    const quote = mapped?.quote;
    if (!mapped || !quote) { setPick(null); return; }
    setOpen(null);
    setEditing(null);
    setLooking(null);
    sheetDispatch({ type: 'tapText' });
    // as the server tells it: by where the selection is in the original
    const overlaps = !!overlapping(mapped.at, expsRef.current.filter(sameText(quote.translated)));
    setPick({ spot: spotOf(range.getBoundingClientRect()), quote, range: range.cloneRange(), overlaps });
  }, !!map && !!root);

  // a click on annotated text opens what lies under it, and picks its card
  useEffect(() => {
    if (!root) return undefined;
    const onClick = (e: MouseEvent) => {
      const s = getSelection();
      if (s && !s.isCollapsed) return;
      if ((e.target as HTMLElement).closest('a, img')) return;
      const hits: number[] = [];
      let at: DOMRect | null = null;
      for (const a of anns) {
        const rect = (placed.get(a.id) ?? []).flatMap((r) => Array.from(r.getClientRects())).find((c) => e.clientX >= c.left && e.clientX <= c.right && e.clientY >= c.top && e.clientY <= c.bottom);
        if (rect) { hits.push(a.id); at ??= rect; }
      }
      // a pinned passage picks its card, and brings it into view
      const within = (ranges: Range[]) => ranges.flatMap((r) => Array.from(r.getClientRects())).some((c) => e.clientX >= c.left - PASSAGE_PAD_X && e.clientX <= c.right + PASSAGE_PAD_X && e.clientY >= c.top - PASSAGE_PAD_Y && e.clientY <= c.bottom + PASSAGE_PAD_Y);
      const exp = [...placedExps].find(([, ranges]) => within(ranges))?.[0] ?? null;
      // the tap that puts a narrow screen's card away is spent on it
      if (hits.length || exp != null || sheetUp) claimTap(e);
      setEditing(null);
      setOpen(hits.length && at ? { spot: { x: e.clientX + scrollX, top: at.top + scrollY, bottom: at.bottom + scrollY }, ids: hits } : null);
      setActive(exp != null ? null : hits.find((id) => anns.find((a) => a.id === id)?.note) ?? null);
      if (!wide) {
        sheetDispatch(exp != null ? { type: 'tapPassage', id: exp, y: scrollY } : { type: 'tapText' });
        return;
      }
      setActiveExp(exp);
      setOpenExp(exp);
      if (exp != null) setReveal((n) => n + 1);
    };
    root.addEventListener('click', onClick);
    return () => root.removeEventListener('click', onClick);
  }, [root, anns, placed, placedExps, wide, sheetUp, sheetDispatch]);

  // an open bar closes on a click elsewhere or on Escape; so does the focus
  // on a card. A dialog over the page (a lightbox opened from a card or the
  // text) is a layer of its own: clicking in it, or Escape closing it, leaves
  // the card as it was.
  useEffect(() => {
    if (!open && !editing && active == null && activeExp == null) return undefined;
    const inside = (t: Node) => bar.current?.contains(t) || root?.contains(t) || (t instanceof Element && t.closest('.note-card, .exp-card, .exp-card-open, [role="dialog"]'));
    const clear = () => { setOpen(null); setEditing(null); setActive(null); setActiveExp(null); setOpenExp(null); };
    const onDown = (e: PointerEvent) => { if (!cardBusy.current && !inside(e.target as Node)) clear(); };
    // on the window's capture, ahead of the dialog closing itself on the same key
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !cardBusy.current && !document.querySelector('[role="dialog"]')) clear(); };
    document.addEventListener('pointerdown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => { document.removeEventListener('pointerdown', onDown); window.removeEventListener('keydown', onKey, true); };
  }, [open, editing, active, activeExp, root]);

  const create = async (look: Look, note?: string) => {
    const from = pick ?? (editing && 'quote' in editing ? editing : null);
    if (!from) return;
    try {
      const a = await api<Annotation>('POST', annotationsPath, { ...look, ...from.quote, ...(note ? { note } : {}) });
      setAnns((list) => [...list, a]);
      getSelection()?.removeAllRanges();
      setPick(null);
      setEditing(null);
      if (a.note) setActive(a.id);
    } catch (ex) { failed(ex); }
  };

  const restyle = async (id: number, look: Look) => {
    try {
      await api('PATCH', `/api/annotations/${id}`, look);
      setAnns((list) => list.map((a) => (a.id === id ? { ...a, style: look.style, color: look.style === 'highlight' ? look.color : null } : a)));
    } catch (ex) { failed(ex); }
  };

  const remove = async (id: number) => {
    try {
      await api('DELETE', `/api/annotations/${id}`);
      setAnns((list) => list.filter((a) => a.id !== id));
      setOpen((o) => (o && o.ids.length > 1 ? { ...o, ids: o.ids.filter((x) => x !== id) } : null));
      setActive((x) => (x === id ? null : x));
    } catch (ex) { failed(ex); }
  };

  // writeNote saves a note on an annotation; a blank one takes it off
  const writeNote = async (id: number, note: string) => {
    try {
      const blank = !note.trim();
      if (blank) await api('DELETE', `/api/annotations/${id}/note`);
      else await api('PUT', `/api/annotations/${id}/note`, { note });
      setAnns((list) => list.map((a) => (a.id === id ? { ...a, note: blank ? null : note } : a)));
      setEditing(null);
      setActive(blank ? null : id);
    } catch (ex) { failed(ex); }
  };

  // analyze opens the analysis (or inquiry) on a quote: in a popover under
  // its text on a wide screen, in half the screen on a narrow one
  const analyze = (quote: Quote, ranges: Range[], mode: 'analyze' | 'ask' = 'analyze') => {
    const rects = ranges.flatMap((r) => Array.from(r.getClientRects())).filter((c) => c.width > 0);
    if (!rects.length) return;
    const left = Math.min(...rects.map((c) => c.left));
    const bottom = Math.max(...rects.map((c) => c.bottom)) + scrollY;
    getSelection()?.removeAllRanges();
    setPick(null);
    setOpen(null);
    setEditing(null);
    setAnalysis({ mode, quote, ranges, at: wide ? { left, bottom } : null });
    if (!wide) sheetDispatch({ type: 'analyze' });
  };
  const pinned = (e: Exploration) => {
    setExps((list) => [...list, e]);
    setAnalysis(null);
    setActive(null);
    if (!wide) { sheetDispatch({ type: 'pinned', id: e.id, y: scrollY }); return; }
    setActiveExp(e.id);
    setOpenExp(null);
  };
  // the text's list of explorations (#286), and its title
  const listHeading = paperId ? '本篇探索' : '本讲探索';
  const listed = listedExplorations(allExps, ownText, map ? (id) => placedExps.has(id) : null);
  // an exploration picked in the list: the page scrolls smoothly to its
  // passage, as the on-page toc does, and once it is at rest the card comes
  // up, in the rail or (narrower) at the foot of the screen
  const scrolling = useRef<(() => void) | null>(null);
  useEffect(() => () => scrolling.current?.(), []);
  const pickExp = (id: number) => {
    const ranges = placedExps.get(id) ?? [];
    // a third of the way down the screen, as far as the page goes
    const aim = () => {
      const line = firstLine(ranges);
      return line ? Math.max(0, Math.min(line.top + scrollY - innerHeight / 3, document.documentElement.scrollHeight - innerHeight)) : null;
    };
    const cardUp = () => {
      scrolling.current = null;
      // the page may have moved under the scroll (an image loading above)
      const top = aim();
      if (top !== null && Math.abs(top - scrollY) > 2) window.scrollTo({ top, behavior: 'instant' });
      if (!wide) { sheetDispatch({ type: 'pickExploration', id, y: scrollY }); return; }
      setOpen(null); setEditing(null); setActive(null); setActiveExp(id); setOpenExp(id);
    };
    scrolling.current?.();
    const top = aim();
    if (top === null || Math.abs(top - scrollY) < 2) cardUp();
    else scrolling.current = scrollThen(top, cardUp);
  };

  // startNote opens the note editor on an annotation, at its text
  const startNote = (a: Annotation) => {
    const line = firstLine(placed.get(a.id) ?? []);
    const spot = open?.spot ?? (line ? spotOf(line) : null);
    if (!spot) return;
    setOpen(null);
    setEditing({ spot, id: a.id, draft: a.note ?? '' });
  };

  const noteActive = editing && 'id' in editing ? editing.id : active;
  let floating: ReactNode = null;
  if (editing) {
    const isNew = 'quote' in editing;
    floating = (
      <Floating spot={editing.spot} ref={bar} label={isNew ? '写笔记' : '编辑笔记'} stacked>
        {isNew ? <div className="ann-row"><Looks current={editing.look.style === 'underline' ? 'underline' : editing.look.color} onPick={(look) => setEditing({ ...editing, look })} /></div> : null}
        <NoteEditor draft={editing.draft} onDraft={(draft) => setEditing({ ...editing, draft })} canClear={!isNew}
          onSave={() => { if (isNew) void create(editing.look, editing.draft.trim() ? editing.draft : undefined); else void writeNote(editing.id, editing.draft); }}
          onCancel={() => setEditing(null)} />
      </Floating>
    );
  } else if (pick) {
    floating = (
      <Floating spot={pick.spot} ref={bar} label="标注">
        <Looks onPick={(look) => create(look)} />
        <span className="ann-sep" />
        <span className="ann-acts">
          <button type="button" className="ann-btn" onClick={() => { setEditing({ spot: pick.spot, quote: pick.quote, ranges: [pick.range], look: { style: 'highlight', color: 'yellow' }, draft: '' }); setPick(null); }}><NotebookPen />写笔记</button>
          <AnalyzeButton unavailable={unavailable || (pick.overlaps ? OVERLAP_TEXT : '')} onAnalyze={() => analyze(pick.quote, [pick.range], 'analyze')} />
          <AskButton unavailable={unavailable || (pick.overlaps ? OVERLAP_TEXT : '')} onAsk={() => analyze(pick.quote, [pick.range], 'ask')} />
          {lookup && pick.quote.translated === undefined ? (
            <button type="button" className="ann-btn" onClick={() => { setLooking({ spot: pick.spot, quote: pick.quote, range: pick.range }); setPick(null); }}><Languages />翻译</button>
          ) : null}
        </span>
      </Floating>
    );
  } else if (looking && lookup) {
    floating = (
      <Floating spot={looking.spot} ref={bar} label="翻译" stacked grows>
        {lookup({ quote: looking.quote, range: looking.range, close: () => setLooking(null), analyze: () => { const l = looking; setLooking(null); analyze(l.quote, [l.range], 'analyze'); }, ask: () => { const l = looking; setLooking(null); analyze(l.quote, [l.range], 'ask'); } })}
      </Floating>
    );
  } else if (open) {
    const opened = open.ids.map((id) => anns.find((a) => a.id === id)).filter((a): a is Annotation => !!a);
    // the note shows here unless its card is in the rail
    const shown = (a: Annotation) => !!a.note && !(railed && placed.has(a.id));
    floating = (
      <Floating spot={open.spot} ref={bar} label="编辑标注" stacked={opened.length > 1 || opened.some(shown)}>
        {opened.map((a) => (
          <div key={a.id} className="ann-item" data-annotation={a.id}>
            <div className="ann-row">
              {opened.length > 1 ? <span className="ann-quote" title={a.quote}>{a.quote}</span> : null}
              <Looks current={lookName(a)} onPick={(look) => restyle(a.id, look)} />
              <span className="ann-sep" />
              <span className="ann-acts">
                {a.note ? null : <button type="button" className="ann-btn" onClick={() => startNote(a)}><NotebookPen />写笔记</button>}
                <AnalyzeButton unavailable={unavailable || (overlapping(a.range, exps.filter(sameText(a.translated))) ? OVERLAP_TEXT : '')} onAnalyze={() => analyze({ quote: a.quote, prefix: a.prefix, suffix: a.suffix, ...(a.translated ? { translated: a.translated } : {}) }, placed.get(a.id) ?? [], 'analyze')} />
                <AskButton unavailable={unavailable || (overlapping(a.range, exps.filter(sameText(a.translated))) ? OVERLAP_TEXT : '')} onAsk={() => analyze({ quote: a.quote, prefix: a.prefix, suffix: a.suffix, ...(a.translated ? { translated: a.translated } : {}) }, placed.get(a.id) ?? [], 'ask')} />
                <button type="button" className="ann-btn danger" onClick={() => remove(a.id)}><Trash2 />删除</button>
              </span>
            </div>
            {shown(a) ? (
              <div className="ann-note">
                <p className="note-text">{a.note}</p>
                <div className="note-actions">
                  <button type="button" className="ann-btn" onClick={() => startNote(a)}><Pencil />编辑笔记</button>
                  <button type="button" className="ann-btn danger" onClick={() => writeNote(a.id, '')}><Trash2 />删除笔记</button>
                </div>
              </div>
            ) : null}
          </div>
        ))}
      </Floating>
    );
  }

  return (
    <>
      {railed && rail ? (
        <Rail rail={rail} root={root} items={[
          ...anns.filter((a) => a.note && placed.has(a.id)).map((a) => ({
            key: `note-${a.id}`, ranges: placed.get(a.id)!, start: a.range?.start ?? 0, active: a.id === noteActive,
            card: <NoteCard a={a} active={a.id === noteActive} onPick={() => { setOpen(null); setEditing(null); setActiveExp(null); setOpenExp(null); setActive(a.id); }}
              onEdit={() => startNote(a)} onDelete={() => writeNote(a.id, '')} />,
          })),
          ...exps.filter((e) => placedExps.has(e.id)).map((e) => ({
            key: `exp-${e.id}`, ranges: placedExps.get(e.id)!, start: e.range?.start ?? 0, active: e.id === activeExp,
            card: <ExplorationCard e={e} active={e.id === activeExp} open={e.id === openExp} anchor={() => firstLine(placedExps.get(e.id) ?? [])?.top}
              onPick={() => { setOpen(null); setEditing(null); setActive(null); setActiveExp(e.id); setOpenExp(e.id); }}
              onFold={() => setOpenExp(null)} onBusy={(on) => { cardBusy.current = on; }}
              onDeleted={(id) => { setOpenExp(null); setActiveExp(null); setExps((list) => list.filter((x) => x.id !== id)); }}
              onNodes={(id, nodes) => setExps((list) => list.map((x) => (x.id === id ? { ...x, nodes } : x)))} />,
          })),
        ]} />
      ) : null}
      {root ? <PinnedPassages root={root} placed={placedExps} active={wide ? activeExp : (sheetUp ? sheetExp : null)} /> : null}
      {!wide && barSlot ? createPortal(
        <button type="button" className="lesson-bar-exps" aria-label={listed.length ? `${listHeading} ${listed.length} 个` : listHeading}
          onClick={() => sheetDispatch({ type: 'openList' })}><Telescope aria-hidden />{listed.length || null}</button>,
        barSlot,
      ) : null}
      {dockSlot ? <ExplorationsDock slot={dockSlot} heading={listHeading} rows={listed} onPick={pickExp} /> : null}
      {wide ? null : (
        <ExplorationSheet sheet={sheet} exploration={allExps.find((e) => e.id === sheetExp) ?? null} initialNodeId={deepNodeId} send={sheetDispatch}
          half={sheet.body?.kind === 'list' ? <ExplorationList heading={listHeading} rows={listed} onPick={pickExp} />
            : sheet.body?.kind === 'analysis' && analysis ? (
              <AnalysisPopover place={place} quote={analysis.quote} at={null} mode={analysis.mode} docked={{ close: closeAnalysis }}
                onClose={() => { leavingAnalysis.current = true; setAnalysis(null); sheetDispatch({ type: 'close' }); }} onPinned={pinned} />
            ) : null}
          onDismiss={() => { if (sheet.body?.kind === 'analysis' && analysis) closeAnalysis.current(); else sheetDispatch({ type: 'tapBeside' }); }}
          onDetail={(x) => setExps((list) => list.map((e) => (e.id === x.id ? { ...e, nodes: x.nodes.length - 1 } : e)))}
          onDeleted={(id) => setExps((list) => list.filter((e) => e.id !== id))} />
      )}
      {floating}
      {wide && analysis ? (
        <AnalysisPopover place={place} quote={analysis.quote} at={analysis.at} mode={analysis.mode} onClose={() => setAnalysis(null)} onPinned={pinned} />
      ) : null}
      {wide && deepZoom ? (
        <ExplorationZoom
          key={`${deepZoom.detail.id}-${deepZoom.nodeId ?? 0}`}
          detail={deepZoom.detail}
          initialNodeId={deepZoom.nodeId}
          onClose={() => setDeepZoom(null)}
          onDetail={(x) => {
            setDeepZoom((cur) => (cur ? { ...cur, detail: x } : null));
            setExps((list) => list.map((e) => (e.id === x.id ? { ...e, nodes: x.nodes.length - 1 } : e)));
          }}
        />
      ) : null}
    </>
  );
}

// RailItem is a card in the rail: a note or an exploration, level with the
// first line of its text.
interface RailItem { key: string; ranges: Range[]; start: number; active: boolean; card: ReactNode }

// Rail lays the cards out in the rail: each level with the first line of
// its text, in the order of the text, pushed down below the one before
// where they would overlap. Notes and explorations share it.
function Rail({ rail, root, items }: { rail: HTMLElement; root: HTMLElement | null; items: RailItem[] }) {
  const slots = useRef(new Map<string, HTMLElement>());
  const [tops, setTops] = useState<Map<string, number>>(new Map());
  // the text and the rail reflow as the window resizes and images load
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const ro = new ResizeObserver(() => setTick((t) => t + 1));
    ro.observe(rail);
    if (root) ro.observe(root);
    return () => ro.disconnect();
  }, [rail, root]);

  useLayoutEffect(() => {
    const base = rail.getBoundingClientRect().top;
    const want = items.map((it) => ({ it, top: (firstLine(it.ranges)?.top ?? base) - base }))
      .sort((x, y) => x.top - y.top || x.it.start - y.it.start);
    const next = new Map<string, number>();
    let end = -Infinity;
    for (const { it, top } of want) {
      const at = Math.max(top, end + CARD_GAP);
      next.set(it.key, at);
      end = at + (slots.current.get(it.key)?.offsetHeight ?? 0);
    }
    setTops((prev) => (prev.size === next.size && [...next].every(([k, t]) => Math.abs((prev.get(k) ?? NaN) - t) < 0.5) ? prev : next));
  }, [rail, items, tick]); // items are new each render: a card grows as it opens

  return createPortal(
    items.map((it) => (
      <div key={it.key} ref={(el) => { if (el) slots.current.set(it.key, el); else slots.current.delete(it.key); }}
        className={cn('rail-slot', it.active && 'active')}
        style={{ top: tops.get(it.key) ?? 0, visibility: tops.has(it.key) ? undefined : 'hidden' }}>
        {it.card}
      </div>
    )),
    rail,
  );
}

function NoteCard({ a, active, onPick, onEdit, onDelete }: { a: Annotation; active: boolean; onPick: () => void; onEdit: () => void; onDelete: () => void }) {
  return (
    <div className={cn('note-card', active && 'active')} data-annotation={a.id} role="button" tabIndex={0}
      aria-pressed={active} aria-label={`笔记：${a.quote}`}
      onClick={onPick} onKeyDown={(e) => { if (e.key === 'Enter' && e.target === e.currentTarget) onPick(); }}>
      <div className={cn('note-quote', `look-${lookName(a)}`)}>{a.quote}</div>
      {/* a card that folds back starts again from its first line */}
      <p className="note-text" ref={(el) => { if (el && !active) el.scrollTop = 0; }}>{a.note}</p>
      <div className="note-actions">
        <button type="button" className="ann-btn" aria-label="编辑笔记" title="编辑笔记" onClick={(e) => { e.stopPropagation(); onEdit(); }}><Pencil /></button>
        <button type="button" className="ann-btn danger" aria-label="删除笔记" title="删除笔记" onClick={(e) => { e.stopPropagation(); onDelete(); }}><Trash2 /></button>
      </div>
    </div>
  );
}

// PinnedPassages draws the text of each exploration as a card raised a
// little off the page, one per line so a passage over several lines has
// full rounded ends on each. The cards sit under the text, so a highlight
// over the same words keeps its colour inside them.
function PinnedPassages({ root, placed, active }: { root: HTMLElement; placed: Map<number, Range[]>; active: number | null }) {
  const host = root.parentElement;
  const [boxes, setBoxes] = useState<{ key: string; id: number; left: number; top: number; width: number; height: number }[]>([]);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const ro = new ResizeObserver(() => setTick((t) => t + 1));
    ro.observe(root);
    return () => ro.disconnect();
  }, [root]);
  useLayoutEffect(() => {
    if (!host) return;
    const base = host.getBoundingClientRect();
    const out: typeof boxes = [];
    for (const [id, ranges] of placed) {
      lineBoxes(ranges).forEach((r, i) => out.push({
        key: `${id}-${i}`, id,
        left: r.left - base.left - PASSAGE_PAD_X, top: r.top - base.top - PASSAGE_PAD_Y,
        width: r.width + 2 * PASSAGE_PAD_X, height: r.height + 2 * PASSAGE_PAD_Y,
      }));
    }
    setBoxes(out);
  }, [host, placed, tick]);
  if (!host) return null;
  return createPortal(
    <div className="pinned-layer" aria-hidden>
      {boxes.map((b) => <span key={b.key} className={cn('pinned-passage', b.id === active && 'active')} style={{ left: b.left, top: b.top, width: b.width, height: b.height }} />)}
    </div>,
    host,
  );
}

// lineBoxes joins the boxes of some text into one per line.
function lineBoxes(ranges: Range[]) {
  const out: { left: number; top: number; right: number; bottom: number }[] = [];
  for (const c of ranges.flatMap((r) => Array.from(r.getClientRects()))) {
    if (c.width <= 0 || c.height <= 0) continue;
    const line = out.find((l) => Math.abs(l.top - c.top) < c.height / 2);
    if (line) {
      line.left = Math.min(line.left, c.left); line.right = Math.max(line.right, c.right);
      line.top = Math.min(line.top, c.top); line.bottom = Math.max(line.bottom, c.bottom);
    } else out.push({ left: c.left, top: c.top, right: c.right, bottom: c.bottom });
  }
  return out.map((l) => ({ left: l.left, top: l.top, width: l.right - l.left, height: l.bottom - l.top }));
}

function NoteEditor({ draft, onDraft, canClear, onSave, onCancel }: { draft: string; onDraft: (s: string) => void; canClear: boolean; onSave: () => void; onCancel: () => void }) {
  return (
    <div className="ann-editor">
      <textarea className="note-input" autoFocus rows={4} placeholder="写点什么…" aria-label="笔记" value={draft}
        onChange={(e) => onDraft(e.target.value)}
        onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); onSave(); } }} />
      <div className="note-actions">
        <span className="hint">⌘/Ctrl + Enter 保存</span>
        <button type="button" className="ann-btn" onClick={onCancel}>取消</button>
        <button type="button" className="ann-btn primary" disabled={!canClear && !draft.trim()} onClick={onSave}>保存</button>
      </div>
    </div>
  );
}

// AiButton renders an assistant action button (分析 / 问询). While the
// assistant is not set up, or the text already has an exploration, it stays,
// greyed out, and says why when pointed at or focused; it is aria-disabled
// rather than disabled, which would take the pointer away.
function AiButton({ unavailable, onClick, label, icon, iconOnly }: {
  unavailable: string; onClick: () => void; label: string; icon: ReactNode; iconOnly?: boolean;
}) {
  const tip = useId();
  const cls = cn('ann-btn analyze', iconOnly && 'ann-icon-btn');
  const body = iconOnly ? icon : <>{icon}{label}</>;
  if (!unavailable) {
    return <button type="button" className={cls} aria-label={label} title={iconOnly ? label : undefined} onClick={onClick}>{body}</button>;
  }
  return (
    <span className="ann-tip-host">
      <button type="button" className={cls} aria-label={label} aria-disabled="true" aria-describedby={tip}>{body}</button>
      <span className="ann-tip" id={tip} role="tooltip">{unavailable}</span>
    </span>
  );
}

function AnalyzeButton({ unavailable, onAnalyze }: { unavailable: string; onAnalyze: () => void }) {
  return <AiButton unavailable={unavailable} onClick={onAnalyze} label="分析" icon={<Sparkles />} />;
}

function AskButton({ unavailable, onAsk }: { unavailable: string; onAsk: () => void }) {
  return <AiButton unavailable={unavailable} onClick={onAsk} label="问询" icon={<MessageCircleQuestionMark />} iconOnly />;
}

function Looks({ current, onPick }: { current?: string; onPick: (look: Look) => void }) {
  return (
    <span className="ann-looks">
      <button type="button" className="ann-btn" aria-pressed={current === 'underline'} onClick={() => onPick({ style: 'underline' })}><Underline />横线</button>
      <span className="ann-label">荧光笔</span>
      {HIGHLIGHT_COLORS.map((c) => (
        <button key={c} type="button" className={cn('ann-swatch', `c-${c}`)} aria-pressed={current === c} aria-label={`荧光笔 ${COLOR_LABEL[c]}`} title={COLOR_LABEL[c]}
          onClick={() => onPick({ style: 'highlight', color: c })} />
      ))}
    </span>
  );
}

