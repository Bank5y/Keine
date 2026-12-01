// nearest is which of several things, each laid out as boxes (a
// sentence's line boxes), a point is over or within reach of: reach
// stretches each box by pad on either side, so the space between lines
// and between sentences counts as the nearest one's. The closest wins
// where reaches overlap; -1 when none is in reach.
export interface Box { left: number; top: number; right: number; bottom: number }

export function nearest(things: Box[][], p: { x: number; y: number }, pad: { x: number; y: number }): number {
  let best = -1;
  let bestD = Infinity;
  things.forEach((boxes, i) => {
    for (const b of boxes) {
      const dx = Math.max(b.left - p.x, 0, p.x - b.right);
      const dy = Math.max(b.top - p.y, 0, p.y - b.bottom);
      if (dx > pad.x || dy > pad.y) continue;
      const d = Math.hypot(dx, dy);
      if (d < bestD) { bestD = d; best = i; }
    }
  });
  return best;
}
