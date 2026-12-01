import { toast } from 'sonner';
import { api, ApiError } from '@/lib/api';
import type { LookupMode } from '@/lib/lookup';
import { loadUser, useLookupMode } from '@/lib/session';
import { cn } from '@/lib/utils';

const MODES: { id: LookupMode; label: string; note: string }[] = [
  { id: 'ai', label: 'AI 释义', note: '单词和词组由模型结合所在句子解释, 句子和全文由模型翻译; 用站点的模型时按用量扣积分, 打开了自带模型时用自带模型。积分不够或出错时改用本地词典。' },
  { id: 'dict', label: '普通', note: '只查本地词典, 不扣积分。词典里没有的词查不到, 句子不翻译, 也不能翻译全文 (已有的全文译文照常可读)。' },
];

// LookupModeSection is 划词与翻译 on the account page (#276): the path a
// reader's selections and full translations take.
export function LookupModeSection() {
  const mode = useLookupMode();
  async function choose(m: LookupMode) {
    if (m === mode) return;
    try {
      await api('PUT', '/api/me/lookup', { mode: m });
      await loadUser();
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '切换失败');
    }
  }
  return (
    <section className="me-section lookup-mode" aria-labelledby="lm-head">
      <h2 id="lm-head">划词与翻译</h2>
      <p>{MODES.find((m) => m.id === mode)?.note}</p>
      <div className="seg" role="radiogroup" aria-labelledby="lm-head">
        {MODES.map((m) => (
          <button key={m.id} type="button" role="radio" aria-checked={mode === m.id} className={cn(mode === m.id && 'on')} onClick={() => void choose(m.id)}>{m.label}</button>
        ))}
      </div>
    </section>
  );
}
