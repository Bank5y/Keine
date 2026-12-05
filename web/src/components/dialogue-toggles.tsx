import { useState } from 'react';
import { Brain, Globe } from 'lucide-react';
import { toast } from 'sonner';
import { loadDialogueToggles, resolveToggle, saveDialogueToggles, type AnalysisSettings, type ModelCapability } from '@/lib/run-toggles';
import { useUser } from '@/lib/session';
import { cn } from '@/lib/utils';

// useDialogueToggles shares remembered dialogue toggle state and capability
// clamping between the desktop drawer and mobile exploration page (#308).
export function useDialogueToggles() {
  const user = useUser();
  const followupCap = user?.aiCapabilities?.followup;
  const [togglePrefs, setTogglePrefs] = useState<AnalysisSettings>(() => loadDialogueToggles());
  const updateTogglePrefs = (next: AnalysisSettings) => {
    setTogglePrefs(next);
    saveDialogueToggles(next);
  };
  const effectiveToggles = {
    webSearch: resolveToggle(togglePrefs.webSearch, followupCap?.webSearch ?? true),
    thinking: resolveToggle(togglePrefs.thinking, followupCap?.thinking ?? true),
  };
  return { togglePrefs, updateTogglePrefs, followupCap, effectiveToggles };
}

// DialogueToggles renders compact web-search and thinking icon buttons next to
// the exploration dialogue send button, constrained by the active model's
// declared capabilities (#308).
export function DialogueToggles({
  prefs,
  capability,
  disabled,
  onChange,
}: {
  prefs: AnalysisSettings;
  capability?: ModelCapability;
  disabled?: boolean;
  onChange: (next: AnalysisSettings) => void;
}) {
  const canWeb = capability?.webSearch ?? true;
  const canThink = capability?.thinking ?? true;
  const webOn = resolveToggle(prefs.webSearch, canWeb);
  const thinkOn = resolveToggle(prefs.thinking, canThink);
  const webReason = capability?.webSearchReason || '当前生效模型不支持联网搜索';
  const thinkReason = capability?.thinkingReason || '当前生效模型不支持思考';

  function toggleWeb() {
    if (disabled) return;
    if (!canWeb) {
      toast.info(webReason);
      return;
    }
    onChange({ ...prefs, webSearch: !prefs.webSearch });
  }

  function toggleThink() {
    if (disabled) return;
    if (!canThink) {
      toast.info(thinkReason);
      return;
    }
    onChange({ ...prefs, thinking: !prefs.thinking });
  }

  return (
    <div className="dlg-toggles">
      <div className="dlg-tip-host">
        <button
          type="button"
          className={cn('dlg-toggle-btn', webOn && 'on', !canWeb && 'is-disabled')}
          aria-label="切换联网搜索"
          aria-pressed={webOn}
          aria-disabled={!canWeb || disabled}
          onClick={toggleWeb}
        >
          <Globe />
        </button>
        <span className="dlg-toggle-tip" role="tooltip">
          {!canWeb ? webReason : webOn ? '联网搜索：已开启（点击关闭）' : '联网搜索：已关闭（点击开启）'}
        </span>
      </div>

      <div className="dlg-tip-host">
        <button
          type="button"
          className={cn('dlg-toggle-btn', thinkOn && 'on', !canThink && 'is-disabled')}
          aria-label="切换思考"
          aria-pressed={thinkOn}
          aria-disabled={!canThink || disabled}
          onClick={toggleThink}
        >
          <Brain />
        </button>
        <span className="dlg-toggle-tip" role="tooltip">
          {!canThink ? thinkReason : thinkOn ? '思考：已开启（点击关闭）' : '思考：已关闭（点击开启）'}
        </span>
      </div>
    </div>
  );
}
