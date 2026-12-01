import { useRef, type ReactNode } from 'react';
import { useScrollFade } from '@/lib/use-scroll-fade';
import { cn } from '@/lib/utils';

// An item of an on-page toc: a heading of the text, sub for the level below.
export interface TocItem { id: string; label: string; sub?: boolean }

// OnPageToc is the text's own headings, the one in view marked: a lesson's
// and a paper's sections (节目录). It is topped by the text's title (the lesson's or
// the paper's), which takes the page back up to it; onTop is told then.
export function OnPageToc({ title, items, active, onPick, onTop }: {
  title: string;
  items: TocItem[];
  active: string;
  onPick: (id: string) => void;
  onTop?: () => void;
}) {
  return (
    <nav className="on-page" aria-label={title}>
      <a href="#" className="on-page-title"
        onClick={(e) => { e.preventDefault(); history.replaceState(null, '', location.pathname + location.search); scrollTo({ top: 0, behavior: 'smooth' }); onTop?.(); }}>
        {title}
      </a>
      {items.map((h) => (
        <a key={h.id} href={'#' + h.id} className={cn('op-item', h.sub && 'sub', h.id === active && 'active')}
          onClick={(e) => { e.preventDefault(); history.replaceState(null, '', '#' + h.id); onPick(h.id); }}>
          {h.label}
        </a>
      ))}
    </nav>
  );
}

// OnPageSide is the right column the on-page toc is docked in on a wide
// screen: it sticks, scrolls on its own with no scrollbar, and fades at
// the edge with more to scroll.
export function OnPageSide({ label, children }: { label: string; children: ReactNode }) {
  const box = useRef<HTMLElement>(null);
  useScrollFade(box);
  return <aside className="docs-side docs-right side-fade" ref={box} aria-label={label}>{children}</aside>;
}
