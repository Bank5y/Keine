import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Telescope, X } from 'lucide-react';
import { Empty } from '@/components/common';
import { MathText } from '@/components/math-text';
import type { ListedExploration } from '@/lib/explorations';
import { cn } from '@/lib/utils';

// ExplorationList is the text's explorations (#286), as listedExplorations
// orders them: each its title, concept and how many nodes. A narrow
// screen's half sheet holds it, a wider one the popover over the dock.
// Those not on the page are greyed, say why and take no press; a press on
// another picks it. heading is 本讲探索 or 本篇探索; onClose, when given,
// puts a ✕ in the head.
export function ExplorationList({ heading, rows, onPick, onClose }: {
  heading: string; rows: ListedExploration[]; onPick: (id: number) => void; onClose?: () => void;
}) {
  return (
    <div className="exp-list">
      <h2 className="exp-list-head">
        <Telescope aria-hidden />{heading}<span>{rows.length} 个</span>
        {onClose ? <button type="button" className="exp-list-close" aria-label="关闭" onClick={onClose}><X /></button> : null}
      </h2>
      {rows.length ? (
        <ul>
          {rows.map(({ e, off }) => (
            <li key={e.id} className={cn(off && 'off')}>
              <button type="button" disabled={!!off} onClick={() => onPick(e.id)}>
                <b><MathText text={e.title} /></b>
                <span><MathText text={e.concept} /></span>
                {off || e.nodes > 0 ? (
                  <small>{off ? <em>{off}</em> : null}{e.nodes > 0 ? `节点 ${e.nodes}` : null}</small>
                ) : null}
              </button>
            </li>
          ))}
        </ul>
      ) : <Empty glyph="空" />}
    </div>
  );
}

// ExplorationsDock is the list's button in the reading page's dock (slot),
// with the count of the text's explorations, and the list it pops up
// beside the dock. Esc, a press away from it, or picking one closes it.
export function ExplorationsDock({ slot, heading, rows, onPick }: {
  slot: HTMLElement; heading: string; rows: ListedExploration[]; onPick: (id: number) => void;
}) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return undefined;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    const onDown = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!pop.current?.contains(t) && !button.current?.contains(t)) setOpen(false);
    };
    addEventListener('keydown', onKey);
    addEventListener('pointerdown', onDown);
    return () => { removeEventListener('keydown', onKey); removeEventListener('pointerdown', onDown); };
  }, [open]);
  const n = rows.length;
  return (
    <>
      {createPortal(
        <button type="button" ref={button} className={cn('dock-btn dock-exps', open && 'on')} aria-expanded={open}
          aria-label={n ? `${heading} ${n} 个` : heading} title={heading} onClick={() => setOpen((o) => !o)}>
          <Telescope />{n ? <span className="dock-count">{n}</span> : null}
        </button>,
        slot,
      )}
      {open ? createPortal(
        <div className="dock-pop" ref={pop} role="dialog" aria-label={heading}>
          <ExplorationList heading={heading} rows={rows} onClose={() => setOpen(false)}
            onPick={(id) => { setOpen(false); onPick(id); }} />
        </div>,
        document.body,
      ) : null}
    </>
  );
}
