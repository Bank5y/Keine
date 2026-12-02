import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { createPortal } from 'react-dom';
import { ArrowDown, ArrowLeft, ArrowUp, Check, ChevronLeft, ChevronRight, List, ListTree, Maximize2, Minimize2, PanelLeft } from 'lucide-react';
import { Annotator } from '@/components/annotator';
import { Button } from '@/components/ui/button';
import { Empty } from '@/components/common';
import { Drawer } from '@/components/drawer';
import { FOLD_MS, Fold, useChapterFolds } from '@/components/fold';
import { ProgressBar, StateMark } from '@/components/progress';
import { LazyMarkdown } from '@/components/lazy-markdown';
import { Skeleton } from '@/components/skeleton';
import { Tabs } from '@/components/tabs';
import { LessonVideoView } from '@/components/video';
import { Lightbox, openPicture, type Picture } from '@/components/zoom';
import { api } from '@/lib/api';
import { migrateURL } from '@/lib/annotations';
import { lessonURL, pad2, readable, type CourseDetail, type LessonItem, type LessonState, type LessonText } from '@/lib/courses';
import { useReadingProgress } from '@/lib/use-reading-progress';
import { Link, navigate } from '@/lib/router';
import { useHeadings, type Heading } from '@/lib/use-headings';
import { useScrollFade } from '@/lib/use-scroll-fade';
import { OnPageSide, OnPageToc, TocTab } from '@/components/on-page-toc';
import { useLessonBar } from '@/lib/use-lesson-bar';
import { useNarrow } from '@/lib/use-narrow';
import { cn } from '@/lib/utils';
import { SubscribeButton } from '@/components/peek';
import { useCourse } from '@/views/course';

// a text that opens with its own "# title" shows that instead of ours; a
// video lesson keeps our title above the player and drops the text's
const opensWithTitle = (md: string) => /^\s*#\s/.test(md);
const withoutTitle = (md: string) => md.replace(/^\s*#\s[^\n]*\n?/, '');

// neighbours finds the readable lessons before and after one, across chapters.
function neighbours(c: CourseDetail | null, lessonId: number) {
  const flat: LessonItem[] = c ? c.chapters.flatMap((ch) => ch.lessons).filter(readable) : [];
  const i = flat.findIndex((l) => l.id === lessonId);
  return { prev: i > 0 ? flat[i - 1] : null, next: i >= 0 && i < flat.length - 1 ? flat[i + 1] : null };
}

// how long a switch may keep the previous lesson on screen before the
// skeleton takes its place
const STALE_MS = 300;


const WIDE_KEY = 'keine:lesson-wide';

const isField = (t: EventTarget | null) => t instanceof HTMLElement && /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName);


// one empty list for every render without a lesson, so effects on it stay put
const NO_HEADINGS: Heading[] = [];
export function LessonView({ courseId, lessonId }: { courseId: number; lessonId: number }) {
  const { course, reload } = useCourse(courseId);
  // switching lessons keeps this view (and the course sidebar) mounted: the
  // previous lesson stays on screen, faded, until the next one arrives
  const [lesson, setLesson] = useState<LessonText | null>(null);
  const [slow, setSlow] = useState(false);
  const [err, setErr] = useState('');
  const [lightbox, setLightbox] = useState<Picture | null>(null);
  // wide: the text takes the columns' room, as a paper's does; the course's
  // contents behind a button, the lesson's headings in a tab at the right edge
  const [wide, setWide] = useState(() => localStorage.getItem(WIDE_KEY) === '1');
  const widen = (v: boolean) => { setWide(v); localStorage.setItem(WIDE_KEY, v ? '1' : ''); };
  // on a narrow screen one drawer holds both, on tabs ('sheet')
  const [drawer, setDrawer] = useState<'' | 'toc' | 'headings' | 'sheet'>('');
  const [sheetTab, setSheetTab] = useState<'headings' | 'toc'>('headings');
  const narrow = useNarrow();
  const barShown = useLessonBar(narrow);
  const doc = useRef<HTMLElement>(null);
  // the rendered Markdown of the shown lesson, once the renderer has loaded
  const [prose, setProse] = useState<HTMLElement | null>(null);
  // the rail the notes sit in on wide screens, beside the text of a column
  const [rail, setRail] = useState<HTMLElement | null>(null);
  // where the annotator puts the button of the lesson's explorations in the dock (#286)
  const [dockSlot, setDockSlot] = useState<HTMLElement | null>(null);
  // where a narrow screen's top bar holds the count of the lesson's explorations
  const [barSlot, setBarSlot] = useState<HTMLElement | null>(null);
  const noted = course?.type === 'column';
  // how many of the reader's annotations on the current lesson await migration
  const [pending, setPending] = useState<{ lesson: number; n: number } | null>(null);
  const current = lesson?.id === lessonId ? lesson : null;
  // a video gives way at once: kept on screen it would play on unseen, and
  // its last position would no longer reach the lesson it belongs to
  const shown = current ?? (slow || lesson?.video ? null : lesson);
  const { headings: found, active, jump } = useHeadings(doc, shown?.id);
  const headings = current ? found : NO_HEADINGS;

  // opened at "#heading": go there once that heading has rendered
  const hashDone = useRef<number | null>(null);
  useEffect(() => {
    if (!current || hashDone.current === current.id || !location.hash) return;
    let id = location.hash.slice(1);
    try { id = decodeURIComponent(id); } catch { /* keep it as written */ }
    if (!headings.some((h) => h.id === id)) return;
    hashDone.current = current.id;
    jump(id, 'instant');
  }, [current, headings, jump]);
  const { prev, next } = useMemo(() => neighbours(course, lessonId), [course, lessonId]);
  const { state, setDone, autoDone, savePosition } = useReadingProgress(courseId, current, doc, reload);

  useEffect(() => {
    let alive = true;
    setErr('');
    setDrawer('');
    setLightbox(null);
    setSlow(false);
    const t = setTimeout(() => setSlow(true), STALE_MS);
    api<LessonText>('GET', `/api/courses/${courseId}/lessons/${lessonId}`).then((l) => {
      if (!alive) return;
      setLesson(l);
      document.title = `${l.title} · Keine`;
    }).catch((e) => { if (alive) setErr(e.message); }).finally(() => clearTimeout(t));
    return () => { alive = false; clearTimeout(t); document.title = 'Keine'; };
  }, [courseId, lessonId]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey || isField(e.target)) return;
      const to = e.key === 'ArrowLeft' ? prev : (e.key === 'ArrowRight' ? next : null);
      if (to) navigate(lessonURL(courseId, to.id));
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [courseId, prev, next]);

  const onClick = (e: MouseEvent) => {
    const t = e.target as HTMLElement;
    // a diagram opens its own lightbox (#184)
    if (t.tagName !== 'IMG' || !t.closest('.prose') || t.closest('.mermaid-diagram')) return;
    openPicture(t as HTMLImageElement, setLightbox);
  };

  const toc = course ? (
    <>
      <SubscribeButton c={course} onSubscribed={() => void reload()} className="drawer-subscribe" />
      <CourseToc c={course} current={lessonId} />
    </>
  ) : <Skeleton className="h-40" />;
  const pickHeading = (id: string) => { setDrawer(''); jump(id, 'smooth'); };
  const tocItems = headings.map((h) => ({ id: h.id, label: h.text, sub: h.level === 3 }));
  const onThisPage = <OnPageToc title={shown?.title ?? '本讲'} items={tocItems} active={active} onPick={pickHeading} onTop={() => setDrawer('')} />;

  return (
    <div className={cn('page enter docs lesson-docs', noted && 'with-notes', wide && !narrow && 'wide')} onClick={onClick}>
      {narrow ? createPortal(
        <LessonTopBar courseId={courseId} title={shown?.title ?? ''} shown={barShown} slot={setBarSlot} onList={() => { setSheetTab('headings'); setDrawer('sheet'); }} />,
        document.body,
      ) : null}
      <aside className="docs-side docs-left" aria-label="课程目录">
        <Link className="back" href={`/courses/${courseId}?tab=toc`}><ArrowLeft />返回课程</Link>
        {course ? <SubscribeButton c={course} onSubscribed={() => void reload()} className="side-subscribe" /> : null}
        {course ? <CourseToc c={course} current={lessonId} docked /> : <Skeleton className="h-40" />}
      </aside>

      <div className="docs-main">
        <div className="docs-bar">
          <Button variant="ghost" size="sm" onClick={() => setDrawer('toc')}><PanelLeft />目录</Button>
          {headings.length ? <Button variant="ghost" size="sm" className="docs-bar-headings" onClick={() => setDrawer('headings')}><ListTree />本讲</Button> : null}
        </div>
        {err ? <Empty glyph="阙" title={err} /> : null}
        {!err && !shown ? <ReaderSkeleton /> : null}
        {current && pending?.lesson === current.id && pending.n > 0 ? (
          <div className="migrate-banner" role="status">
            <span>本讲内容已更新，你有 {pending.n} 条标注待迁移</span>
            <Link href={migrateURL(courseId, current.id)}>去迁移<ChevronRight /></Link>
          </div>
        ) : null}
        {!err && shown ? (
          <article key={shown.id} className={cn('reader-doc', current ? 'fresh' : 'stale')} ref={doc} aria-busy={!current}>
            {course ? <div className="kicker">{course.title}</div> : null}
            {shown.video || !opensWithTitle(shown.markdown) ? <h1>{shown.title}</h1> : null}
            {shown.video ? <LessonVideoView video={shown.video} position={shown.position} onPosition={savePosition} onNearlyDone={autoDone} /> : null}
            {shown.markdown ? <LazyMarkdown text={shown.video ? withoutTitle(shown.markdown) : shown.markdown} base={shown.base} className="reader-prose" rootRef={setProse} />
              : (shown.video ? null : <p className="text-ink-3">这一讲没有文字内容。</p>)}
          </article>
        ) : null}
        {current && course?.type === 'column' && current.markdown
          ? <Annotator key={`annotations-${current.id}`} courseId={courseId} lessonId={current.id} root={prose} rail={rail} barSlot={barSlot} dockSlot={dockSlot}
            onPending={(n) => setPending({ lesson: current.id, n })} /> : null}
        {current ? <DoneBar state={state} onToggle={() => setDone(state !== 'done')} /> : null}
        {!err && shown ? (
          <nav className="reader-nav" aria-label="翻页">
            <NavCard courseId={courseId} item={prev} dir="prev" />
            <NavCard courseId={courseId} item={next} dir="next" />
          </nav>
        ) : null}
      </div>

      {noted ? <aside className="docs-notes" ref={setRail} aria-label="笔记" /> : null}
      <OnPageSide label="目录">{headings.length ? onThisPage : null}</OnPageSide>

      <Drawer open={drawer === 'toc'} onOpenChange={(v) => setDrawer(v ? 'toc' : '')} side="left" title="课程目录">{toc}</Drawer>
      <Drawer open={drawer === 'headings'} onOpenChange={(v) => setDrawer(v ? 'headings' : '')} side="right" title="目录">{onThisPage}</Drawer>
      <Drawer open={drawer === 'sheet'} onOpenChange={(v) => setDrawer(v ? 'sheet' : '')} side="right" title="本讲与目录" className="lesson-sheet"
        head={<Tabs className="toc-tabs" tabClassName="toc-tab" value={sheetTab} onChange={setSheetTab} items={[['headings', '本讲'], ['toc', '目录']]} />}>
        {sheetTab === 'headings'
          ? (headings.length ? onThisPage : <p className="text-ink-3">这一讲没有小标题。</p>)
          : toc}
      </Drawer>
      {wide && !narrow && headings.length ? <TocTab label={headings.find((h) => h.id === active)?.text ?? '本讲'}>{onThisPage}</TocTab> : null}
      {narrow ? null : createPortal(
        <div className="paper-dock lesson-dock">
          <div className="dock-bar">
            <span className="contents" ref={setDockSlot} />
            {wide ? <button type="button" className="dock-btn" aria-label="课程目录" title="课程目录" onClick={() => setDrawer('toc')}><PanelLeft /></button> : null}
            <button type="button" className={cn('dock-btn', wide && 'on')} aria-pressed={wide} aria-label={wide ? '退出宽屏' : '宽屏'} title={wide ? '退出宽屏' : '宽屏'} onClick={() => widen(!wide)}>{wide ? <Minimize2 /> : <Maximize2 />}</button>
          </div>
        </div>,
        document.body,
      )}
      {lightbox ? <Lightbox picture={lightbox} onClose={() => setLightbox(null)} /> : null}
    </div>
  );
}

// LessonTopBar is the lesson's own top bar on a narrow screen: back to the
// course's contents, the lesson's title, and the drawer of this lesson's
// headings and the course's contents; slot is where the annotator puts the
// count of the lesson's explorations. It slides away while reading.
function LessonTopBar({ courseId, title, shown, slot, onList }: { courseId: number; title: string; shown: boolean; slot: (el: HTMLElement | null) => void; onList: () => void }) {
  return (
    <header className={cn('lesson-bar', !shown && 'away')} inert={!shown}>
      <Link className="lesson-bar-btn" href={`/courses/${courseId}?tab=toc`} aria-label="返回课程"><ArrowLeft /></Link>
      <span className="lesson-bar-title">{title}</span>
      <span className="lesson-bar-slot" ref={slot} />
      <button type="button" className="lesson-bar-btn" aria-label="本讲与目录" onClick={onList}><List /></button>
    </header>
  );
}

function DoneBar({ state, onToggle }: { state: LessonState; onToggle: () => void }) {
  return (
    <div className="done-bar">
      {state === 'done'
        ? <><span className="ok"><Check />这一讲已学完</span><Button variant="text" size="bare" onClick={onToggle}>标记为未学完</Button></>
        : <><span>读到这里了?</span><Button variant="outline" size="sm" onClick={onToggle}><Check />标记为已学完</Button></>}
    </div>
  );
}

// CourseToc lists the course by chapter; the chapter of the current lesson
// opens by itself. Docked in the sidebar it scrolls on its own, fades at the
// edges and offers a button back to the current lesson once it is out of view.
function CourseToc({ c, current, docked }: { c: CourseDetail; current: number; docked?: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  const ref = useRef<HTMLDivElement>(null);
  const chapterOf = useMemo(() => new Map(c.chapters.flatMap((ch) => ch.lessons.map((l) => [l.id, ch.id] as const))), [c]);
  const folds = useChapterFolds(() => { const ch = chapterOf.get(current); return ch == null ? [] : [ch]; });
  const [locate, setLocate] = useState<'up' | 'down' | null>(null);
  const currentCh = chapterOf.get(current);
  const currentOpen = currentCh != null && folds.isOpen(currentCh);

  // centre brings the current lesson to the middle of the box, after its
  // chapter has finished opening
  const centre = (behavior: ScrollBehavior, wait: number) => setTimeout(() => {
    const b = box.current;
    const row = b?.querySelector<HTMLElement>('.side-l.current');
    if (!b || !row) return;
    const r = row.getBoundingClientRect();
    const br = b.getBoundingClientRect();
    b.scrollTo({ top: b.scrollTop + r.top - br.top - (b.clientHeight - r.height) / 2, behavior });
  }, wait);

  // a new current lesson: open its chapter and, if it is out of view, bring
  // it in; the drawer just shows it
  const first = useRef(true);
  useEffect(() => {
    const wasOpen = currentOpen;
    if (currentCh != null) folds.expand(currentCh);
    if (!docked) {
      ref.current?.querySelector('.current')?.scrollIntoView({ block: 'nearest' });
      return undefined;
    }
    if (first.current) { first.current = false; const t = centre('instant', 0); return () => clearTimeout(t); }
    const b = box.current;
    const row = b?.querySelector('.side-l.current');
    if (!b || !row) return undefined;
    const r = row.getBoundingClientRect();
    const br = b.getBoundingClientRect();
    if (wasOpen && r.top >= br.top && r.bottom <= br.bottom) return undefined;
    const t = centre('smooth', wasOpen ? 0 : FOLD_MS);
    return () => clearTimeout(t);
  }, [current]); // eslint-disable-line react-hooks/exhaustive-deps

  // the button shows while the current lesson is hidden in a closed chapter
  // or scrolled out of view, pointing the way to it
  const check = () => {
    const b = box.current;
    if (!b || currentCh == null) return;
    const target = b.querySelector<HTMLElement>(currentOpen ? '.side-l.current' : `[data-chapter="${currentCh}"]`);
    if (!target) return;
    const r = target.getBoundingClientRect();
    const br = b.getBoundingClientRect();
    const dir = r.top < br.top ? 'up' : (r.bottom > br.bottom ? 'down' : null);
    setLocate(currentOpen ? dir : (dir ?? 'down'));
  };
  useScrollFade(docked ? box : noBox, check);
  useEffect(check); // the open chapters may have changed

  let n = 0;
  const list = (
    <div className="side-toc" ref={ref}>
      <div className="side-title">{c.title}</div>
      <div className="side-progress"><ProgressBar done={c.progress.done} total={c.progress.total} /><span>{c.progress.done} / {c.progress.total}</span></div>
      {c.chapters.map((ch, i) => {
        const open = folds.isOpen(ch.id);
        return (
          <div className="side-ch" key={ch.id}>
            <button type="button" className={cn('side-ch-head', open && 'open')} data-chapter={ch.id} aria-expanded={open} onClick={() => folds.toggle(ch.id)}>
              <ChevronRight className="chev" /><span className="no">{pad2(i + 1)}</span><span className="t">{ch.title}</span>
              {ch.total ? <span className={cn('meta', ch.done === ch.total && 'complete')}>{ch.done}/{ch.total}</span> : <span className="meta upcoming-mark">待更新</span>}
            </button>
            <Fold open={open}>
              {!ch.lessons.length ? <span className="side-l upcoming empty-chapter" aria-disabled="true"><span className="t">这一章还没有讲</span><span className="upcoming-mark">待更新</span></span> : null}
              {ch.lessons.map((l) => {
                n++;
                if (l.upcoming) {
                  return (
                    <span key={l.id} className="side-l upcoming" aria-disabled="true">
                      <span className="no">{pad2(n)}</span>
                      <span className="t">{l.title}</span>
                      <span className="upcoming-mark">待更新</span>
                    </span>
                  );
                }
                if (l.unavailable) {
                  return (
                    <span key={l.id} className="side-l unavailable" aria-disabled="true">
                      <span className="no">{pad2(n)}</span>
                      <span className="t">{l.title}</span>
                      <span className="gone-mark">已下架</span>
                    </span>
                  );
                }
                return (
                  <Link key={l.id} href={lessonURL(c.id, l.id)} className={cn('side-l', l.id === current && 'current')} aria-current={l.id === current ? 'page' : undefined}>
                    <span className="no">{pad2(n)}</span>
                    <span className="t">{l.title}</span>
                    <StateMark state={l.state} compact />
                  </Link>
                );
              })}
            </Fold>
          </div>
        );
      })}
    </div>
  );
  if (!docked) return list;
  return (
    <>
      <div className="side-scroll side-fade" ref={box}>{list}</div>
      {locate ? (
        <button type="button" className="side-locate" onClick={() => { if (currentCh != null) folds.expand(currentCh); centre('smooth', currentOpen ? 0 : FOLD_MS); }}>
          {locate === 'up' ? <ArrowUp /> : <ArrowDown />}当前讲
        </button>
      ) : null}
    </>
  );
}

const noBox = { current: null };

function NavCard({ courseId, item, dir }: { courseId: number; item: LessonItem | null; dir: 'prev' | 'next' }) {
  if (!item) return <span className={`rn ${dir} none`}><span className="lbl">{dir === 'prev' ? '已是第一讲' : '已是最后一讲'}</span></span>;
  return (
    <Link className={`rn ${dir}`} href={lessonURL(courseId, item.id)}>
      <span className="lbl">{dir === 'prev' ? <><ChevronLeft />上一讲</> : <>下一讲<ChevronRight /></>}</span>
      <span className="t">{item.title}</span>
    </Link>
  );
}

function ReaderSkeleton() {
  return (
    <div className="reader-doc space-y-4">
      <Skeleton className="h-3 w-1/3" />
      <Skeleton className="my-6 h-8 w-4/5" />
      {Array.from({ length: 8 }).map((_, i) => <Skeleton key={i} className="h-4" />)}
    </div>
  );
}
