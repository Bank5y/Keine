import { useState } from 'react';
import { toast } from 'sonner';
import { Gauge } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { api, ApiError } from '@/lib/api';
import { assessLabel, assessText, basisText, DIMENSIONS, type AssessmentView } from '@/lib/assessment';

// Pips shows a 1–5 score as five marks, the first score of them filled.
export function Pips({ score }: { score: number }) {
  return (
    <span className="pips" role="img" aria-label={`${score} / 5`}>
      {[1, 2, 3, 4, 5].map((n) => <i key={n} className={n <= score ? 'on' : undefined} />)}
    </span>
  );
}

// DifficultyBadge is a paper's overall difficulty in the library's list.
export function DifficultyBadge({ score }: { score: number }) {
  if (!score) return null;
  return <span className="difficulty-badge" title="AI 难度评估">难度 {score}<Pips score={score} /></span>;
}

// AssessmentPanel is the card's difficulty assessment: overall, each
// dimension with its reason, what it read; and for a paper whose text is
// not shared, the reader's way to assess their own copy.
export function AssessmentPanel({ id, view, onChange, personal, textReady }: {
  id: number; view: AssessmentView; onChange: (v: AssessmentView) => void; personal: boolean; textReady: boolean;
}) {
  const [busy, setBusy] = useState(false);
  const a = view.current;
  const assess = async () => {
    setBusy(true);
    try {
      onChange((await api<{ assessment: AssessmentView }>('POST', `/api/papers/${id}/assessment`)).assessment);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '评估失败');
    } finally {
      setBusy(false);
    }
  };
  return (
    <aside className="pc-side assessment" aria-label="难度评估">
      <h2>难度评估</h2>
      {a ? (
        <>
          <div className="as-overall">
            <span className="as-score">{a.overall}<small>/5</small></span>
            <div>
              <Pips score={a.overall} />
              <p>{a.scores.overall?.reason}</p>
            </div>
          </div>
          <ul className="as-dims">
            {DIMENSIONS.map(([k, label]) => {
              const s = a.scores[k];
              return s ? (
                <li key={k}>
                  <div className="as-dim"><span>{label}</span><Pips score={s.score} /></div>
                  <p>{s.reason}</p>
                </li>
              ) : null;
            })}
          </ul>
          <div className="as-basis">{basisText(a)}{a.stale ? <span className="as-stale">对应旧版本</span> : null}</div>
        </>
      ) : <p className="as-none">暂无难度评估</p>}
      {personal ? (
        <div className="as-assess">
          <Button size="sm" variant="ghost" disabled={busy || !view.estimate} onClick={assess}><Gauge />{busy ? '正在评估…' : assessLabel(a)}</Button>
          <span>{view.estimate ? assessText(view.estimate) : textReady ? '暂时不能评估' : '先获取正文'}</span>
        </div>
      ) : null}
    </aside>
  );
}
