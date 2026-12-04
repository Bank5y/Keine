// App-level background exploration task monitor (#298): polls
// GET /api/explorations/runs, updates the global topbar indicator, emits
// clickable in-app Toasts, and dispatches browser desktop notifications when
// the tab is hidden and permission is granted.

import { useSyncExternalStore } from 'react';
import { toast } from 'sonner';
import {
  explorationRunHref,
  formatRunNotification,
  initialBackgroundTasks,
  markAllRunsRead,
  markRunRead,
  reconcileRuns,
  sendDesktopNotification,
  summarizeTasks,
  type BackgroundTaskState,
} from '@/lib/background-tasks';
import { listDialogueRuns, type DialogueRunSummary } from '@/lib/dialogue-runs';
import { navigate } from '@/lib/router';

const FAST_POLL_MS = 2_500;
const IDLE_POLL_MS = 20_000;

let state: BackgroundTaskState = initialBackgroundTasks;
let viewingExplorationId: number | null = null;
let running = false;
let inFlight = false;
let timer: number | null = null;

const listeners = new Set<() => void>();
const emit = () => { listeners.forEach((l) => l()); };

function setState(next: BackgroundTaskState) {
  if (next === state) return;
  state = next;
  emit();
}

function clearTimer() {
  if (timer != null) {
    window.clearTimeout(timer);
    timer = null;
  }
}

function scheduleNext() {
  clearTimer();
  if (!running) return;
  const delay = summarizeTasks(state).running > 0 ? FAST_POLL_MS : IDLE_POLL_MS;
  timer = window.setTimeout(() => { void refreshBackgroundRuns(); }, delay);
}

function showRunToast(run: DialogueRunSummary) {
  const copy = formatRunNotification(run);
  const href = explorationRunHref(run);
  const opts = {
    id: `bg-run-${run.id}`,
    description: copy.body,
    duration: copy.variant === 'error' ? 10_000 : 8_000,
    ...(href ? {
      action: {
        label: '查看',
        onClick: () => openBackgroundRun(run),
      },
    } : {}),
  };
  if (copy.variant === 'success') toast.success(copy.title, opts);
  else if (copy.variant === 'error') toast.error(copy.title, opts);
  else toast(copy.title, opts);
}

export function useBackgroundTasks(): BackgroundTaskState {
  return useSyncExternalStore(
    (l) => { listeners.add(l); return () => { listeners.delete(l); }; },
    () => state,
  );
}

export function openBackgroundRun(run: DialogueRunSummary) {
  acknowledgeRun(run.id);
  const href = explorationRunHref(run);
  if (href) navigate(href);
}

export function acknowledgeRun(runId: string) {
  setState(markRunRead(state, runId));
}

export function acknowledgeAllRuns() {
  setState(markAllRunsRead(state));
}

export function setViewingExploration(id: number | null) {
  viewingExplorationId = id;
  if (id == null) return;
  let next = state;
  for (const r of state.runs) {
    if (r.explorationId === id && r.status !== 'running') {
      next = markRunRead(next, r.id);
    }
  }
  setState(next);
}

export async function refreshBackgroundRuns(): Promise<void> {
  if (!running || inFlight) return;
  inFlight = true;
  try {
    const runs = await listDialogueRuns();
    if (!running) return;
    const { state: reconciled, newlyFinished } = reconcileRuns(state, runs);
    let next = reconciled;
    for (const run of newlyFinished) {
      const hidden = typeof document !== 'undefined' && document.hidden;
      if (!hidden && viewingExplorationId === run.explorationId) {
        next = markRunRead(next, run.id);
        continue;
      }
      showRunToast(run);
      sendDesktopNotification(run, () => openBackgroundRun(run));
    }
    setState(next);
  } catch {
    // Keep last known state on transient network failure.
  } finally {
    inFlight = false;
    scheduleNext();
  }
}

export function notifyBackgroundRunActivity() {
  if (!running) return;
  clearTimer();
  void refreshBackgroundRuns();
}

const onVisibilityChange = () => {
  if (running && !document.hidden) void refreshBackgroundRuns();
};

export function startBackgroundTasksMonitor() {
  if (running) return;
  running = true;
  document.addEventListener('visibilitychange', onVisibilityChange);
  void refreshBackgroundRuns();
}

export function stopBackgroundTasksMonitor() {
  if (!running) return;
  running = false;
  clearTimer();
  document.removeEventListener('visibilitychange', onVisibilityChange);
  viewingExplorationId = null;
  setState(initialBackgroundTasks);
}
