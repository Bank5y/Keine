import { lazy, Suspense } from 'react';
import { splitMath } from '@/lib/math';

// the formula itself, with KaTeX: loaded once a formula is shown
const Formula = lazy(() => import('@/lib/tex').then(({ texToMathML }) => ({
  default: ({ tex, display }: { tex: string; display: boolean }) => <span className="math" dangerouslySetInnerHTML={{ __html: texToMathML(tex, display) }} />,
})));

// MathText is a line of an assistant's text that is not Markdown (a title,
// a concept, the quote it answers), its $…$ formulas drawn; until they
// are, they show as their TeX.
export function MathText({ text }: { text: string }) {
  const parts = splitMath(text);
  if (parts.length === 1 && typeof parts[0] === 'string') return <>{text}</>;
  return (
    <>
      {parts.map((p, i) => (typeof p === 'string' ? p : (
        <Suspense key={i} fallback={p.tex}><Formula tex={p.tex} display={p.display} /></Suspense>
      )))}
    </>
  );
}
