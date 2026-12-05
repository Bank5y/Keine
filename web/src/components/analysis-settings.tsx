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
  const [busy, setBusy] = useState(false);
  const settings = user?.analysisSettings ?? DEFAULT_ANALYSIS_SETTINGS;
  const cap = user?.aiCapabilities?.analysis;
  const canWeb = cap?.webSearch ?? true;
  const canThink = cap?.thinking ?? true;
  const effectiveWeb = resolveToggle(settings.webSearch, canWeb);
  const effectiveThink = resolveToggle(settings.thinking, canThink);

  async function update(next: AnalysisSettings) {
    if (busy) return;
    setBusy(true);
    try {
      await saveAnalysisSettings(next);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '保存分析设置失败');
    } finally {
      setBusy(false);
    }
  }

  const sourceLabel = cap?.source === 'own' ? '自带模型' : '站内模型';
  const modelText = cap?.modelName ? `${cap.modelName} · ${sourceLabel}` : '尚未配置分析模型';

  return (
    <section className="me-section analysis-settings" aria-labelledby="as-head">
      <div className="as-head">
        <div>
          <h2 id="as-head">分析设置</h2>
          <p>控制阅读页「分析」的默认联网与思考行为；「问询」会以此为初始默认值并支持单次临时切换。</p>
        </div>
        <span className="as-model-chip" title={modelText}>{modelText}</span>
      </div>

      <div className="as-tiles">
        <div className={cn('as-tile', effectiveWeb && 'on', !canWeb && 'is-disabled')}>
          <div className="as-tile-top">
            <span className="as-tile-icon" aria-hidden="true"><Globe size={17} /></span>
            <Switch.Root
              className="switch"
              aria-label="分析默认联网搜索"
              checked={effectiveWeb}
              disabled={!canWeb || busy}
              onCheckedChange={(v) => void update({ ...settings, webSearch: v })}
            >
              <Switch.Thumb className="switch-thumb" />
            </Switch.Root>
          </div>
          <h3>联网搜索</h3>
          <p>默认开启。关闭时，不挂载搜索/抓取工具，积分预估也不再计入搜索费用。</p>
          <div className="as-tile-foot">
            {canWeb
              ? <span className="st ok">模型支持 · 当前{effectiveWeb ? '开启' : '关闭'}</span>
              : <span className="st warn">{cap?.webSearchReason || '当前生效模型不支持联网搜索'}</span>}
          </div>
        </div>

        <div className={cn('as-tile', effectiveThink && 'on', !canThink && 'is-disabled')}>
          <div className="as-tile-top">
            <span className="as-tile-icon" aria-hidden="true"><Brain size={17} /></span>
            <Switch.Root
              className="switch"
              aria-label="分析默认思考"
              checked={effectiveThink}
              disabled={!canThink || busy}
              onCheckedChange={(v) => void update({ ...settings, thinking: v })}
            >
              <Switch.Thumb className="switch-thumb" />
            </Switch.Root>
          </div>
          <h3>思考</h3>
          <p>默认关闭。开启后模型会先进行显式推理，分析更深入但耗时和积分消耗更高。</p>
          <div className="as-tile-foot">
            {canThink
              ? <span className="st ok">模型支持 · 当前{effectiveThink ? '开启' : '关闭'}</span>
              : <span className="st warn">{cap?.thinkingReason || '当前生效模型不支持思考'}</span>}
          </div>
        </div>
      </div>
    </section>
  );
}
