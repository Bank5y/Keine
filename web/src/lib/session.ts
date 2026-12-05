import { useSyncExternalStore } from 'react';
import { api, ApiError, setUnauthorizedHandler } from '@/lib/api';
import type { AIProblem } from '@/lib/ai';
import type { Account } from '@/lib/credits';
import type { LookupMode } from '@/lib/lookup';
import type { OwnModelsState } from '@/lib/own-model';
import type { AICapabilities, AnalysisSettings } from '@/lib/run-toggles';
import type { TranslationAPISummary } from '@/lib/translation-api';

export interface User {
  id: number; username: string; role: 'user' | 'admin'; disabled: boolean; createdAt: string;
  // the assistant has a model for every turn kind (only /api/me says so)
  aiAvailable?: boolean;
  // why not, when it is not
  aiProblem?: AIProblem | null;
  // the reader has read what goes to third-party services (#132), and the
  // services by name: the analysis model, and where its searches go ('' for
  // none)
  aiNoticeRead?: boolean;
  aiProvider?: string;
  aiSearch?: string;
  // the reader's credits today (#130)
  credits?: Account;
  // own models: opened by the deployer, and whether the reader runs on
  // theirs, offline when it reaches no web (ADR 0010)
  ownModels?: OwnModelsState;
  // the reader's selection translation path (#276)
  lookupMode?: LookupMode;
  // the reader's active external translation API summary (#278)
  translationApi?: TranslationAPISummary;
  // personal analysis web/thinking settings & active model capabilities (#308)
  analysisSettings?: AnalysisSettings;
  aiCapabilities?: AICapabilities;
}

// undefined: still checking; null: signed out
let current: User | null | undefined;
const listeners = new Set<() => void>();
const set = (u: User | null) => { current = u; listeners.forEach((l) => l()); };

export function useUser() {
  return useSyncExternalStore((l) => { listeners.add(l); return () => listeners.delete(l); }, () => current);
}

// useLookupMode is the reader's selection translation path (#276); the
// server's default, AI, until /api/me has said.
export function useLookupMode(): LookupMode {
  return useUser()?.lookupMode ?? 'ai';
}

// translationApiState returns a stable string summarizing the reader's
// active external translation API for effect dependencies.
export function translationApiState(user?: User | null): string {
  return `${user?.translationApi?.provider ?? ''}:${user?.translationApi?.configured ?? false}`;
}

export async function loadUser() {
  try {
    set(await api<User>('GET', '/api/me'));
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) set(null);
    else throw e;
  }
}

// readNotice notes that the reader read the notice, on every device.
export async function readNotice() {
  await api('POST', '/api/me/ai-notice');
  if (current) set({ ...current, aiNoticeRead: true });
}

export async function saveAnalysisSettings(next: AnalysisSettings) {
  const saved = await api<AnalysisSettings>('PUT', '/api/me/analysis-settings', next);
  if (current) set({ ...current, analysisSettings: saved });
  return saved;
}

// login signs in, then loads the reader as a page load does: the sign-in's
// answer is the bare account, without what only /api/me says (aiAvailable…).
export async function login(username: string, password: string) {
  await api('POST', '/api/session', { provider: 'password', username, password });
  await loadUser();
}

export async function logout() {
  await api('DELETE', '/api/session');
  set(null);
}

setUnauthorizedHandler(() => { if (current) set(null); });
