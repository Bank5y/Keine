// Personal analysis settings, model capability constraints, and dialogue
// web/thinking preference helpers (#308).

export interface AnalysisSettings {
  webSearch: boolean;
  thinking: boolean;
}

export const DEFAULT_ANALYSIS_SETTINGS: AnalysisSettings = {
  webSearch: true,
  thinking: false,
};

export interface ModelCapability {
  webSearch: boolean;
  webSearchReason?: string;
  thinking: boolean;
  thinkingReason?: string;
  modelName?: string;
  source?: 'site' | 'own';
}

export interface AICapabilities {
  analysis: ModelCapability;
  followup: ModelCapability;
}

export interface RunToggleOverrides {
  webSearch?: boolean;
  thinking?: boolean;
}

export function runToggleFields(opts?: RunToggleOverrides): RunToggleOverrides {
  return {
    ...(opts?.webSearch !== undefined ? { webSearch: opts.webSearch } : {}),
    ...(opts?.thinking !== undefined ? { thinking: opts.thinking } : {}),
  };
}

export interface ResolvedAskToggles {
  webSearch: boolean;
  thinking: boolean;
  canWeb: boolean;
  canThink: boolean;
  webReason: string;
  thinkReason: string;
  webOverridden: boolean;
  thinkOverridden: boolean;
}

export function resolveToggle(desired: boolean, supported: boolean): boolean {
  return supported && desired;
}

export function resolveAskToggles(
  personal: AnalysisSettings | undefined,
  override: RunToggleOverrides,
  cap: ModelCapability | undefined,
): ResolvedAskToggles {
  const base = personal ?? DEFAULT_ANALYSIS_SETTINGS;
  const canWeb = cap?.webSearch ?? true;
  const canThink = cap?.thinking ?? true;
  const desiredWeb = override.webSearch ?? base.webSearch;
  const desiredThink = override.thinking ?? base.thinking;
  return {
    webSearch: resolveToggle(desiredWeb, canWeb),
    thinking: resolveToggle(desiredThink, canThink),
    canWeb,
    canThink,
    webReason: canWeb ? '' : cap?.webSearchReason || '当前生效模型不支持联网搜索',
    thinkReason: canThink ? '' : cap?.thinkingReason || '当前生效模型不支持思考',
    webOverridden: canWeb && override.webSearch !== undefined && override.webSearch !== base.webSearch,
    thinkOverridden: canThink && override.thinking !== undefined && override.thinking !== base.thinking,
  };
}

const DIALOGUE_TOGGLES_KEY = 'keine.dialogue-toggles';

interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function defaultStorage(): StorageLike | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage : null;
  } catch {
    return null;
  }
}

export function loadDialogueToggles(storage: StorageLike | null = defaultStorage()): AnalysisSettings {
  if (!storage) return { ...DEFAULT_ANALYSIS_SETTINGS };
  try {
    const raw = storage.getItem(DIALOGUE_TOGGLES_KEY);
    if (!raw) return { ...DEFAULT_ANALYSIS_SETTINGS };
    const parsed = JSON.parse(raw) as Partial<AnalysisSettings>;
    return {
      webSearch: typeof parsed.webSearch === 'boolean' ? parsed.webSearch : true,
      thinking: typeof parsed.thinking === 'boolean' ? parsed.thinking : false,
    };
  } catch {
    return { ...DEFAULT_ANALYSIS_SETTINGS };
  }
}

export function saveDialogueToggles(next: AnalysisSettings, storage: StorageLike | null = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(DIALOGUE_TOGGLES_KEY, JSON.stringify({ webSearch: next.webSearch, thinking: next.thinking }));
  } catch {
    // ignore quota / restricted storage errors
  }
}
