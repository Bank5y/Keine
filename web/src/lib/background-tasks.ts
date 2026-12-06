// Background exploration task state aggregation, deep-link helpers, and
// browser Notification API degradation (#298).

import type { DialogueRunSummary } from '@/lib/dialogue-runs';

export interface BackgroundTaskState {
  runs: DialogueRunSummary[];
  notifiedIds: ReadonlySet<string>;
  readIds: ReadonlySet<string>;
  initialized: boolean;
}

export interface TaskCounts {
  running: number;
  unread: number;
  finished: number;
  failed: number;
  total: number;
}

export const initialBackgroundTasks: BackgroundTaskState = {
  runs: [],
  notifiedIds: new Set(),
  readIds: new Set(),
  initialized: false,
};

function sortRuns(runs: DialogueRunSummary[]): DialogueRunSummary[] {
  return [...runs].sort((a, b) => {
    const aRunning = a.status === 'running' ? 0 : 1;
    const bRunning = b.status === 'running' ? 0 : 1;
    if (aRunning !== bRunning) return aRunning - bRunning;
    const aTime = Date.parse(a.finishedAt ?? a.startedAt) || 0;
    const bTime = Date.parse(b.finishedAt ?? b.startedAt) || 0;
    return bTime - aTime;
  });
}

export function reconcileRuns(
  prev: BackgroundTaskState,
  incoming: DialogueRunSummary[],
): { state: BackgroundTaskState; newlyFinished: DialogueRunSummary[] } {
  const runs = sortRuns(incoming);
  const currentIds = new Set(runs.map((r) => r.id));

  if (!prev.initialized) {
    const terminal = runs.filter((r) => r.status !== 'running').map((r) => r.id);
    return {
      state: {
        runs,
        notifiedIds: new Set(terminal),
        readIds: new Set(terminal),
        initialized: true,
      },
      newlyFinished: [],
    };
  }

  const notifiedIds = new Set([...prev.notifiedIds].filter((id) => currentIds.has(id)));
  const readIds = new Set([...prev.readIds].filter((id) => currentIds.has(id)));
  const newlyFinished: DialogueRunSummary[] = [];

  for (const r of runs) {
    if (r.status !== 'running' && !notifiedIds.has(r.id)) {
      notifiedIds.add(r.id);
      newlyFinished.push(r);
    }
  }

  return {
    state: { runs, notifiedIds, readIds, initialized: true },
    newlyFinished,
  };
}

export function markRunRead(state: BackgroundTaskState, runId: string): BackgroundTaskState {
  if (state.readIds.has(runId)) return state;
  const readIds = new Set(state.readIds);
  readIds.add(runId);
  return { ...state, readIds };
}

export function markAllRunsRead(state: BackgroundTaskState): BackgroundTaskState {
  const readIds = new Set(state.readIds);
  let changed = false;
  for (const r of state.runs) {
    if (r.status !== 'running' && !readIds.has(r.id)) {
      readIds.add(r.id);
      changed = true;
    }
  }
  return changed ? { ...state, readIds } : state;
}

export function isRunUnread(state: BackgroundTaskState, run: DialogueRunSummary): boolean {
  return run.status !== 'running' && !state.readIds.has(run.id);
}

export function summarizeTasks(state: BackgroundTaskState): TaskCounts {
  let running = 0;
  let unread = 0;
  let finished = 0;
  let failed = 0;
  for (const r of state.runs) {
    if (r.status === 'running') {
      running++;
    } else {
      if (r.status === 'done') finished++;
      else failed++;
      if (!state.readIds.has(r.id)) unread++;
    }
  }
  return { running, unread, finished, failed, total: state.runs.length };
}

export interface ExplorationTarget {
  explorationId: number;
  nodeId?: number;
}

export function explorationRunHref(
  run: Pick<DialogueRunSummary, 'explorationId' | 'source' | 'courseId' | 'lessonId' | 'paperId' | 'nodeId'>,
): string | null {
  if (!run.explorationId || run.explorationId <= 0) return null;
  if (run.source === 'free') {
    const base = `/explore/e/${run.explorationId}`;
    return run.nodeId && run.nodeId > 0 ? `${base}?node=${run.nodeId}` : base;
  }
  let base: string;
  if (run.paperId && run.paperId > 0) {
    base = `/papers/${run.paperId}/read`;
  } else if (run.courseId && run.courseId > 0 && run.lessonId && run.lessonId > 0) {
    base = `/courses/${run.courseId}/lessons/${run.lessonId}`;
  } else {
    return null;
  }
  const params = new URLSearchParams({ exploration: String(run.explorationId) });
  if (run.nodeId && run.nodeId > 0) params.set('node', String(run.nodeId));
  return `${base}?${params.toString()}`;
}

export function parseExploreNodeParam(search: string): number | undefined {
  if (!search) return undefined;
  const params = new URLSearchParams(search);
  return parsePositiveInt(params.get('node')) ?? undefined;
}

function parsePositiveInt(raw: string | null): number | null {
  if (!raw || !/^\d+$/.test(raw)) return null;
  const n = Number(raw);
  return Number.isSafeInteger(n) && n > 0 ? n : null;
}

export function parseExplorationTarget(search: string): ExplorationTarget | null {
  if (!search) return null;
  const params = new URLSearchParams(search);
  const explorationId = parsePositiveInt(params.get('exploration'));
  if (explorationId == null) return null;
  const nodeId = parsePositiveInt(params.get('node'));
  return nodeId != null ? { explorationId, nodeId } : { explorationId };
}

export interface ExplorationDeepLinkOptions<T> {
  search: string;
  wide: boolean;
  clearParams: () => void;
  openNarrow: (target: ExplorationTarget) => void;
  fetchDetail: (explorationId: number) => Promise<T>;
  openDesktop: (detail: T, nodeId?: number) => void;
  onError: (err: unknown) => void;
}

// resolveExplorationDeepLink opens a deep-linked exploration from URL query
// params (?exploration=&node=). On desktop, params are cleared ONLY after the
// detail fetch settles so synchronous search-param re-renders do not trigger
// effect cleanup and cancel the in-flight fetch (#298).
export function resolveExplorationDeepLink<T>(opts: ExplorationDeepLinkOptions<T>): (() => void) | undefined {
  const target = parseExplorationTarget(opts.search);
  if (!target) return undefined;
  if (!opts.wide) {
    opts.clearParams();
    opts.openNarrow(target);
    return undefined;
  }
  let alive = true;
  opts.fetchDetail(target.explorationId).then((detail) => {
    if (!alive) return;
    opts.clearParams();
    opts.openDesktop(detail, target.nodeId);
  }).catch((err: unknown) => {
    if (!alive) return;
    opts.clearParams();
    opts.onError(err);
  });
  return () => { alive = false; };
}

export type DesktopNotificationPermission = 'unsupported' | 'default' | 'granted' | 'denied';

export interface NotificationCtor {
  permission: NotificationPermission;
  requestPermission?: () => Promise<NotificationPermission>;
  new (title: string, options?: NotificationOptions): {
    onclick: ((this: unknown, ev: Event) => unknown) | null;
    close?: () => void;
  };
}

export interface NotificationEnv {
  Notification?: NotificationCtor;
  documentHidden?: boolean;
  focusWindow?: () => void;
}

function browserNotificationEnv(): NotificationEnv {
  return {
    Notification: typeof Notification !== 'undefined' ? (Notification as unknown as NotificationCtor) : undefined,
    documentHidden: typeof document !== 'undefined' ? document.hidden : false,
    focusWindow: typeof window !== 'undefined' ? () => window.focus() : undefined,
  };
}

export function getNotificationPermission(env?: NotificationEnv): DesktopNotificationPermission {
  const resolved = env ?? browserNotificationEnv();
  if (!resolved.Notification) return 'unsupported';
  return resolved.Notification.permission;
}

export async function requestDesktopNotificationPermission(env?: NotificationEnv): Promise<DesktopNotificationPermission> {
  const resolved = env ?? browserNotificationEnv();
  if (!resolved.Notification?.requestPermission) return getNotificationPermission(resolved);
  try {
    return await resolved.Notification.requestPermission();
  } catch {
    return getNotificationPermission(resolved);
  }
}

export function shouldSendDesktopNotification(env?: NotificationEnv): boolean {
  const resolved = env ?? browserNotificationEnv();
  return Boolean(resolved.documentHidden) && getNotificationPermission(resolved) === 'granted';
}

export interface RunNotificationCopy {
  title: string;
  body: string;
  variant: 'success' | 'stopped' | 'error';
}

function clipText(text: string, max = 48): string {
  const clean = text.replace(/\s+/g, ' ').trim();
  if (clean.length <= max) return clean;
  return `${clean.slice(0, max)}…`;
}

export function formatRunNotification(run: DialogueRunSummary): RunNotificationCopy {
  const name = run.explorationTitle?.trim();
  const suffix = name ? `：${name}` : '';
  const question = clipText(run.question?.text ?? '');

  if (run.status === 'done') {
    return {
      variant: 'success',
      title: `探索已完成${suffix}`,
      body: question ? `「${question}」已生成完成，点击查看。` : '回复已生成完成，点击查看。',
    };
  }
  if (run.status === 'stopped') {
    return {
      variant: 'stopped',
      title: `探索已停止${suffix}`,
      body: '生成已手动停止，已保留部分内容，点击查看。',
    };
  }
  return {
    variant: 'error',
    title: `探索生成未完成${suffix}`,
    body: run.errorMessage?.trim() || '生成过程中出现异常，点击查看详情。',
  };
}

export function sendDesktopNotification(
  run: DialogueRunSummary,
  onClick?: () => void,
  env?: NotificationEnv,
): boolean {
  const resolved = env ?? browserNotificationEnv();
  if (!shouldSendDesktopNotification(resolved) || !resolved.Notification) return false;
  const copy = formatRunNotification(run);
  try {
    const n = new resolved.Notification(copy.title, {
      body: copy.body,
      tag: `keine-run-${run.id}`,
    });
    n.onclick = () => {
      resolved.focusWindow?.();
      onClick?.();
      n.close?.();
    };
    return true;
  } catch {
    return false;
  }
}
