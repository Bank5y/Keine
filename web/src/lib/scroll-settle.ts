// scrollThen scrolls the page smoothly to top, the way the on-page toc
// does, and calls done once the page has come to rest (#286). It watches
// the scroll itself rather than waiting for scrollend, which not every
// browser fires; it gives up waiting after MAX_MS in any case. It returns
// a function that stops waiting without calling done.

// frames the page must hold still to count as at rest, and the longest wait
const STILL_FRAMES = 4;
const MAX_MS = 2000;

export function scrollThen(top: number, done: () => void): () => void {
  const start = performance.now();
  let frame = 0;
  let last = scrollY;
  let still = 0;
  const tick = () => {
    const y = scrollY;
    still = y === last ? still + 1 : 0;
    last = y;
    // a smooth scroll may take a frame or two to set off: hold still only counts once it has
    const settled = still >= STILL_FRAMES && (Math.abs(y - top) < 2 || performance.now() - start > 150);
    if (settled || performance.now() - start > MAX_MS) { frame = 0; done(); return; }
    frame = requestAnimationFrame(tick);
  };
  window.scrollTo({ top, behavior: 'smooth' });
  frame = requestAnimationFrame(tick);
  return () => { if (frame) cancelAnimationFrame(frame); frame = 0; };
}
