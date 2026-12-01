import { useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { ArrowLeft, Check, List, RotateCw } from 'lucide-react';
import { toast } from 'sonner';
import { Annotator } from '@/components/annotator';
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

interface PaperText { id: number; source: string; version?: number; html: string; outline: OutlineEntry[] }

// the line under the top bars where a section counts as reached, and where
// the sentence read last is looked for
const LINE = 150;

// PaperReadView reads a paper: its text with the section outline at the
// right, no course sidebar (#242). Only the original text shows for now;
// the translated and side-by-side views come with the full translation.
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
  const html = useMemo(() => ({ __html: text?.html ?? '' }), [text]);
  const outlineNav = <OutlineNav entries={text?.outline ?? []} active={active} onPick={jump} />;

  return (
    <div className="page enter docs paper-docs with-notes">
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
          <ViewSwitch />
          <span className="paper-bar-gap" />
          {!narrow && text ? <Button variant="ghost" size="sm" className="paper-outline-btn" onClick={() => setDrawer(true)}><List />节目录</Button> : null}
          {p ? <ReadButton read={read} onToggle={() => markRead(!read)} /> : null}
        </div>
        {err ? <Empty glyph="阙" title={err} /> : null}
        {!err && status && !text ? <Waiting p={p} status={status} onRetry={retry} /> : null}
        {text ? (
          <article className="paper-doc fresh" onClick={preview.onClick} onMouseOver={preview.onOver} onMouseOut={preview.onOut}>
            <div className="paper-text" ref={(el) => { body.current = el; setTextEl(el); }} dangerouslySetInnerHTML={html} />
            <div className="paper-source">{textSource({ state: 'ready', source: text.source as 'arxiv' | 'ar5iv', version: text.version, personal: false })} · <a href={arxivURL(p?.arxivId ?? '', 'abs')} target="_blank" rel="noreferrer">在 arXiv 查看</a></div>
            <div className="done-bar">
              {read ? <><span className="ok"><Check />这篇论文已读</span><Button variant="text" size="bare" onClick={() => markRead(false)}>标为未读</Button></>
                : <><span>读完了?</span><Button variant="outline" size="sm" onClick={() => markRead(true)}><Check />标为已读</Button></>}
            </div>
          </article>
        ) : null}
        {text ? <Annotator key={`annotations-${text.id}`} paperId={id} root={textEl} rail={rail} /> : null}
        {!err && !status ? <ReaderSkeleton /> : null}
      </div>
      <aside className="docs-notes" ref={setRail} aria-label="笔记" />
      <aside className="docs-side docs-right paper-outline" aria-label="节目录">{text ? outlineNav : null}</aside>
      <Drawer open={drawer} onOpenChange={setDrawer} side="right" title="节目录">{outlineNav}</Drawer>
      {preview.shown ? <PreviewBox {...preview.shown} onEnter={preview.keep} onLeave={preview.hide} /> : null}
    </div>
  );
}

// ViewSwitch picks how the text shows: the original, or (once the full
// translation is there) the translation or both side by side.
function ViewSwitch() {
  return (
    <div className="view-switch" role="radiogroup" aria-label="视图">
      <button type="button" role="radio" aria-checked="true" className="active">原文</button>
      <button type="button" role="radio" aria-checked="false" disabled title="全文翻译后可用">转换</button>
      <button type="button" role="radio" aria-checked="false" disabled title="全文翻译后可用">对照</button>
    </div>
  );
}

function ReadButton({ read, onToggle }: { read: boolean; onToggle: () => void }) {
  return read
    ? <Button variant="ghost" size="sm" className="read-mark done" onClick={onToggle} title="标为未读"><Check />已读</Button>
    : <Button variant="outline" size="sm" className="read-mark" onClick={onToggle}><Check />标为已读</Button>;
}

function OutlineNav({ entries, active, onPick }: { entries: OutlineEntry[]; active: string; onPick: (id: string) => void }) {
  const item = (e: OutlineEntry, sub: boolean) => (
    <a key={e.id} href={'#' + e.id} className={cn('op-item', sub && 'sub', e.id === active && 'active')}
      onClick={(ev) => { ev.preventDefault(); history.replaceState(null, '', '#' + e.id); onPick(e.id); }}>
      {entryLabel(e)}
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
