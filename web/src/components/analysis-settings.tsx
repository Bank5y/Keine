import { useState } from 'react';
import { Switch } from 'radix-ui';
import { Brain, Globe } from 'lucide-react';
import { toast } from 'sonner';
import { ApiError } from '@/lib/api';
import { DEFAULT_ANALYSIS_SETTINGS, resolveToggle, type AnalysisSettings } from '@/lib/run-toggles';
import { saveAnalysisSettings, useUser } from '@/lib/session';
import { cn } from '@/lib/utils';

// AnalysisSettingsSection lets each reader configure personal defaults for
// reading-page analysis (and initial inquiry state), constrained by the
// currently active site or own model (#308).
export function AnalysisSettingsSection() {
  const user = useUser();
  const [pending, setPending] = useState<AnalysisSettings | null>(null);
  const busy = pending !== null;
  const saved = user?.analysisSettings ?? DEFAULT_ANALYSIS_SETTINGS;
  const settings = pending ?? saved;
  const cap = user?.aiCapabilities?.analysis;
  const canWeb = cap?.webSearch ?? true;
  const canThink = cap?.thinking ?? true;
  const effectiveWeb = resolveToggle(settings.webSearch, canWeb);
  const effectiveThink = resolveToggle(settings.thinking, canThink);

  async function update(next: AnalysisSettings) {
    if (busy) return;
    setPending(next);
    try {
      await saveAnalysisSettings(next);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '保存分析设置失败');
    } finally {
      setPending(null);
    }
  }

  const sourceLabel = cap?.source === 'own' ? '自带模型' : '站内模型';

  return (
    <section className="me-section analysis-settings" aria-labelledby="as-head">
      <div className="as-head">
        <div className="as-head-top">
          <h2 id="as-head">分析设置</h2>
          {cap?.modelName ? (
            <span className="as-model-chip" title={`${cap.modelName} · ${sourceLabel}`}>
              <span className="as-model-name">{cap.modelName}</span>
              <span className="as-model-src">{sourceLabel}</span>
            </span>
          ) : (
            <span className="as-model-chip is-empty">尚未配置分析模型</span>
          )}
        </div>
        <p>控制阅读页「分析」的默认联网与思考行为；「问询」以此为初始值，并支持单次临时切换。</p>
      </div>

      <div className="as-tiles">
        <label className={cn('as-tile', effectiveWeb && 'on', !canWeb && 'is-disabled')}>
          <div className="as-tile-top">
            <span className="as-tile-icon" aria-hidden="true"><Globe size={17} /></span>
            <Switch.Root
              className="switch"
              aria-label="分析默认联网搜索"
              checked={effectiveWeb}
              disabled={!canWeb || busy}
              onCheckedChange={(v) => void update({ ...saved, webSearch: v })}
            >
              <Switch.Thumb className="switch-thumb" />
            </Switch.Root>
          </div>
          <div className="as-tile-body">
            <h3>联网搜索</h3>
            <p>默认开启。关闭后不挂载搜索与抓取工具，积分预估也不再计入搜索费用。</p>
          </div>
          <div className="as-tile-foot">
            {canWeb ? (
              <span className={cn('st', effectiveWeb ? 'ok' : '')}>
                {effectiveWeb ? '已开启 · 模型支持' : '已关闭 · 模型支持'}
              </span>
            ) : (
              <span className="st warn">{cap?.webSearchReason || '当前生效模型不支持联网搜索'}</span>
            )}
          </div>
        </label>

        <label className={cn('as-tile', effectiveThink && 'on', !canThink && 'is-disabled')}>
          <div className="as-tile-top">
            <span className="as-tile-icon" aria-hidden="true"><Brain size={17} /></span>
            <Switch.Root
              className="switch"
              aria-label="分析默认思考"
              checked={effectiveThink}
              disabled={!canThink || busy}
              onCheckedChange={(v) => void update({ ...saved, thinking: v })}
            >
              <Switch.Thumb className="switch-thumb" />
            </Switch.Root>
          </div>
          <div className="as-tile-body">
            <h3>思考</h3>
            <p>默认关闭。开启后模型会先进行显式推理，解读更深入但耗时和积分消耗更高。</p>
          </div>
          <div className="as-tile-foot">
            {canThink ? (
              <span className={cn('st', effectiveThink ? 'ok' : '')}>
                {effectiveThink ? '已开启 · 模型支持' : '已关闭 · 模型支持'}
              </span>
            ) : (
              <span className="st warn">{cap?.thinkingReason || '当前生效模型不支持思考'}</span>
            )}
          </div>
        </label>
      </div>
    </section>
  );
}
