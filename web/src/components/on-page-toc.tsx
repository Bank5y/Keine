import { useRef, type ReactNode } from 'react';
import { useScrollFade } from '@/lib/use-scroll-fade';
import { cn } from '@/lib/utils';

// An item of an on-page toc: a heading of the text, sub for the level below.
export interface TocItem { id: string; label: string; sub?: boolean }

// OnPageToc is the text's own headings, the one in view marked: a lesson's
// (本讲目录) and a paper's sections (节目录). heading is what tops it: the
// toc's name, or a lesson's title in the phone's sheet.
export function OnPageToc({ title, heading, items, active, onPick }: {
  title: string;
  heading?: ReactNode;
  items: TocItem[];
  active: string;
  onPick: (id: string) => void;
}) {
  return (
    <nav className="on-page" aria-label={title}>
      {heading ?? <div className="on-page-title">{title}</div>}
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
