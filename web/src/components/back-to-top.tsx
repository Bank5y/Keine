import { useEffect, useState } from 'react';
import { ArrowUp } from 'lucide-react';

// BackToTop is a button at the bottom right that takes the reader back to
// the top of a long page, shown once they have scrolled a screen down.
export function BackToTop() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const look = () => setShown(scrollY > innerHeight);
    look();
    addEventListener('scroll', look, { passive: true });
    return () => removeEventListener('scroll', look);
  }, []);
  return (
    <button type="button" className={shown ? 'to-top shown' : 'to-top'} aria-label="回到顶部" title="回到顶部" tabIndex={shown ? 0 : -1}
      onClick={() => scrollTo({ top: 0, behavior: 'smooth' })}>
      <ArrowUp />
    </button>
  );
}
