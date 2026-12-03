import { useRef, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { List } from 'lucide-react';
import { MathText } from '@/components/math-text';
import { useScrollFade } from '@/lib/use-scroll-fade';
import { cn } from '@/lib/utils';

// An item of an on-page toc: a heading of the text, sub for the level below;
// its label's $…$ formulas drawn (a paper's "$\mathcal{I}$-confluence").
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
          <MathText text={h.label} />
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

// TocTab is where the on-page toc goes in wide mode, and where the notes'
// rail takes its column (slim: its icon alone, clear of the cards): a tab at the right
// edge with the section in view (label), which slides the toc out when
// pointed at. Over the page, out of its entrance animation's transform,
// which would hold it. The panel sits in a clear margin (outline-tab-reach), so
// a pointer that strays just past its edge keeps it out; the card takes
// focus, which slides it out for the keyboard.
export function TocTab({ label, slim = false, children }: { label: string; slim?: boolean; children: ReactNode }) {
  return createPortal(
    <aside className={cn('outline-tab', slim && 'slim')} aria-label="目录">
      <span className="outline-tab-face" tabIndex={0}><List /><span><MathText text={label} /></span></span>
      <div className="outline-tab-reach"><div className="outline-tab-panel">{children}</div></div>
    </aside>,
    document.body,
  );
}
