// Background exploration dialogue runs (#297): active run queries, explicit
// stop, SSE reconnect subscription, and pure reconnect state machine.

import { getStream, type StreamEvent } from '@/lib/analysis';
import { api } from '@/lib/api';
import { openingLayerKey, stepRun, type Ended, type NewKind, type Opening, type Run } from '@/lib/dialogue';
import type { ExplorationSource, Question } from '@/lib/explorations';

export type DialogueRunStatus = 'running' | 'done' | 'stopped' | 'error';
export type DialogueRunKind = 'turn' | 'node' | 'retry';

export interface DialogueRunSummary {
  id: string;
  explorationId: number;
  explorationTitle: string;
  source?: ExplorationSource;
  courseId?: number;
  lessonId?: number;
  paperId?: number;
  kind: DialogueRunKind;
  nodeId?: number;
  forkTurnId?: number;
  nodeKind?: NewKind;
  retryTurnId?: number;
  question: Question;
  status: DialogueRunStatus;
  errorCode?: string;
  errorMessage?: string;
  startedAt: string;
  finishedAt?: string;
}

export const MAX_RECONNECT_ATTEMPTS = 5;

const emptyRun = (): Run => ({ text: '', activities: [], files: [], thinking: false });

export function layerForRun(summary: DialogueRunSummary): { layer: string; retry?: number; opening?: Opening } {
  if (summary.kind === 'node') {
    return {
      layer: openingLayerKey(summary.id),
      opening: { kind: summary.nodeKind ?? 'child', fork: summary.forkTurnId ?? 0 },
    };
  }
  if (summary.kind === 'retry') {
    return { layer: String(summary.nodeId ?? ''), retry: summary.retryTurnId };
  }
  return { layer: String(summary.nodeId ?? '') };
}

export function reconnectDelayMs(attempt: number): number {
  const step = Math.max(1, attempt);
  return Math.min(500 * 2 ** (step - 1), 8000);
}

export type ReconnectState =
  | { phase: 'idle' }
  | { phase: 'checking' }
  | { phase: 'streaming'; runId?: string; layer: string; question: Question; run: Run; retry?: number; opening?: Opening; stopping?: boolean }
  | { phase: 'reconnecting'; runId?: string; layer: string; question: Question; run: Run; retry?: number; opening?: Opening; stopping?: boolean; attempt: number }
  | { phase: 'finished'; layer: string; result?: unknown; code?: string; message?: string; reload?: boolean }
  | { phase: 'refused'; layer: string; code: string; message: string };

export type ReconnectEvent =
  | { type: 'check' }
  | { type: 'no_active_run' }
  | { type: 'found_active_run'; summary: DialogueRunSummary }
  | { type: 'start_local'; layer: string; question: Question; retry?: number; opening?: Opening }
  | { type: 'run_id'; runId: string }
  | { type: 'stream_event'; event: StreamEvent }
  | { type: 'stream_done'; result: unknown }
  | { type: 'stream_error'; code: string; message: string; result?: unknown }
  | { type: 'stream_dropped' }
  | { type: 'stop_requested' }
  | { type: 'reset' };

export const initialReconnect: ReconnectState = { phase: 'idle' };

export function stepReconnect(s: ReconnectState, e: ReconnectEvent): ReconnectState {
  switch (e.type) {
    case 'reset':
      return initialReconnect;
    case 'check':
      if (s.phase === 'streaming' || s.phase === 'reconnecting') return s;
      return { phase: 'checking' };
    case 'no_active_run':
      if (s.phase === 'reconnecting' || s.phase === 'streaming') {
        return { phase: 'finished', layer: s.layer, reload: true };
      }
      return initialReconnect;
    case 'found_active_run': {
      const target = layerForRun(e.summary);
      return {
        phase: 'streaming',
        runId: e.summary.id,
        layer: target.layer,
        question: e.summary.question,
        run: emptyRun(),
        ...(target.retry != null ? { retry: target.retry } : {}),
        ...(target.opening ? { opening: target.opening } : {}),
      };
    }
    case 'start_local':
      return {
        phase: 'streaming',
        layer: e.layer,
        question: e.question,
        run: emptyRun(),
        ...(e.retry != null ? { retry: e.retry } : {}),
        ...(e.opening ? { opening: e.opening } : {}),
      };
    case 'run_id':
      if (s.phase === 'streaming' || s.phase === 'reconnecting') {
        return { ...s, runId: e.runId };
      }
      return s;
    case 'stream_event':
      if (s.phase === 'streaming') {
        return { ...s, run: stepRun(s.run, e.event) };
      }
      if (s.phase === 'reconnecting') {
        return {
          phase: 'streaming',
          runId: s.runId,
          layer: s.layer,
          question: s.question,
          run: stepRun(s.run, e.event),
          ...(s.retry != null ? { retry: s.retry } : {}),
          ...(s.opening ? { opening: s.opening } : {}),
          ...(s.stopping ? { stopping: true } : {}),
        };
      }
      return s;
    case 'stream_done':
      if (s.phase !== 'streaming' && s.phase !== 'reconnecting') return s;
      return { phase: 'finished', layer: s.layer, result: e.result };
    case 'stream_error':
      if (s.phase !== 'streaming' && s.phase !== 'reconnecting') return s;
      if (e.result !== undefined) {
        return { phase: 'finished', layer: s.layer, result: e.result, code: e.code, message: e.message };
      }
      return { phase: 'refused', layer: s.layer, code: e.code, message: e.message };
    case 'stream_dropped': {
      if (s.phase === 'streaming') {
        return {
          phase: 'reconnecting',
          runId: s.runId,
          layer: s.layer,
          question: s.question,
          run: s.run,
          ...(s.retry != null ? { retry: s.retry } : {}),
          ...(s.opening ? { opening: s.opening } : {}),
          ...(s.stopping ? { stopping: true } : {}),
          attempt: 1,
        };
      }
      if (s.phase === 'reconnecting') {
        const next = s.attempt + 1;
        if (next > MAX_RECONNECT_ATTEMPTS) {
          return { phase: 'finished', layer: s.layer, reload: true };
        }
        return { ...s, attempt: next };
      }
      return s;
    }
    case 'stop_requested':
      if (s.phase === 'streaming' || s.phase === 'reconnecting') return { ...s, stopping: true };
      return s;
  }
}

// RunsMap holds independent per-layer run state within one exploration, so
// multiple nodes can generate, reconnect, fail, or stop independently.
export type RunsMap = Record<string, ReconnectState>;

export function stepRunsMap(map: RunsMap, layer: string, event: ReconnectEvent): RunsMap {
  const cur = map[layer] ?? initialReconnect;
  const next = stepReconnect(cur, event);
  if (next.phase === 'idle') {
    if (!(layer in map)) return map;
    const copy = { ...map };
    delete copy[layer];
    return copy;
  }
  if (next === cur) return map;
  return { ...map, [layer]: next };
}

export function clearRefusedRuns(map: RunsMap, layer?: string): RunsMap {
  if (layer != null) {
    if (map[layer]?.phase !== 'refused') return map;
    const copy = { ...map };
    delete copy[layer];
    return copy;
  }
  let changed = false;
  const copy: RunsMap = {};
  for (const [k, v] of Object.entries(map)) {
    if (v.phase === 'refused') {
      changed = true;
      continue;
    }
    copy[k] = v;
  }
  return changed ? copy : map;
}

// ---- HTTP API helpers ----

export async function listDialogueRuns(): Promise<DialogueRunSummary[]> {
  const res = await api<{ runs: DialogueRunSummary[] }>('GET', '/api/explorations/runs');
  return res.runs ?? [];
}

export async function getExplorationRuns(exp: number): Promise<DialogueRunSummary[]> {
  const res = await api<{ run: DialogueRunSummary | null; runs?: DialogueRunSummary[] }>('GET', `/api/explorations/${exp}/run`);
  if (Array.isArray(res.runs)) return res.runs;
  return res.run ? [res.run] : [];
}

export async function getExplorationRun(exp: number): Promise<DialogueRunSummary | null> {
  const runs = await getExplorationRuns(exp);
  return runs[0] ?? null;
}

export async function stopExplorationRun(exp: number, runId?: string): Promise<void> {
  const path = runId ? `/api/explorations/${exp}/runs/${encodeURIComponent(runId)}/stop` : `/api/explorations/${exp}/run/stop`;
  await api('POST', path);
}

export async function subscribeExplorationRun(exp: number, on: (e: StreamEvent) => void, signal: AbortSignal, runId?: string): Promise<Ended> {
  let end: Ended = { ok: false, code: 'network', message: '连接中断了，请重试。' };
  const path = runId ? `/api/explorations/${exp}/runs/${encodeURIComponent(runId)}/stream` : `/api/explorations/${exp}/run/stream`;
  await getStream(path, (e) => {
    if (e.type === 'done') end = { ok: true, result: e.result };
    else if (e.type === 'error') end = { ok: false, code: e.code, message: e.message || '这一轮没有完成，请重试。', result: e.result };
    else on(e);
  }, signal);
  return end;
}

// ---- Shared stream settlement & reconnect runners (#297) ----

type StreamEndOutcome =
  | { kind: 'settled'; result: unknown }
  | { kind: 'network' }
  | { kind: 'error' };

function settleStreamEnd(end: Ended, dispatch: (e: ReconnectEvent) => ReconnectState): StreamEndOutcome {
  if (end.ok) {
    dispatch({ type: 'stream_done', result: end.result });
    dispatch({ type: 'reset' });
    return { kind: 'settled', result: end.result };
  }
  if (end.result !== undefined) {
    dispatch({ type: 'stream_error', code: end.code, message: end.message, result: end.result });
    dispatch({ type: 'reset' });
    return { kind: 'settled', result: end.result };
  }
  if (end.code === 'network') {
    return { kind: 'network' };
  }
  dispatch({ type: 'stream_error', code: end.code, message: end.message });
  return { kind: 'error' };
}

export interface RunReconnectDeps<TDetail = unknown> {
  signal: AbortSignal;
  dispatch: (e: ReconnectEvent) => ReconnectState;
  getRun: () => Promise<DialogueRunSummary | null>;
  subscribe: (on: (e: StreamEvent) => void, signal: AbortSignal) => Promise<Ended>;
  reload: () => Promise<TDetail | null>;
  sleep?: (ms: number) => Promise<void>;
  onAttach?: (summary: DialogueRunSummary) => void;
  onSettled?: (summary: DialogueRunSummary, result: unknown) => void;
  onReload?: (fresh: TDetail) => void;
}

const defaultSleep = (ms: number) => new Promise<void>((r) => { window.setTimeout(r, ms); });

// recoverActiveRun retries attaching to an active background run after a
// network drop, applying the terminal state via onSettled/onReload exactly once.
export async function recoverActiveRun<TDetail = unknown>(deps: RunReconnectDeps<TDetail>): Promise<void> {
  const sleep = deps.sleep ?? defaultSleep;
  let cur = deps.dispatch({ type: 'stream_dropped' });
  while (cur.phase === 'reconnecting') {
    await sleep(reconnectDelayMs(cur.attempt));
    if (deps.signal.aborted) return;
    let active: DialogueRunSummary | null = null;
    try {
      active = await deps.getRun();
    } catch {
      cur = deps.dispatch({ type: 'stream_dropped' });
      continue;
    }
    if (deps.signal.aborted) return;
    if (!active || active.status !== 'running') {
      deps.dispatch({ type: 'no_active_run' });
      const fresh = await deps.reload().catch(() => null);
      if (!deps.signal.aborted && fresh) deps.onReload?.(fresh);
      deps.dispatch({ type: 'reset' });
      return;
    }
    deps.dispatch({ type: 'found_active_run', summary: active });
    deps.onAttach?.(active);
    const end = await deps.subscribe((e) => deps.dispatch({ type: 'stream_event', event: e }), deps.signal);
    if (deps.signal.aborted) return;
    const outcome = settleStreamEnd(end, deps.dispatch);
    if (outcome.kind === 'settled') {
      deps.onSettled?.(active, outcome.result);
      return;
    }
    if (outcome.kind === 'network') {
      cur = deps.dispatch({ type: 'stream_dropped' });
      continue;
    }
    return;
  }
  if (cur.phase === 'finished' && cur.reload) {
    const fresh = await deps.reload().catch(() => null);
    if (!deps.signal.aborted && fresh) deps.onReload?.(fresh);
    deps.dispatch({ type: 'reset' });
  }
}

// attachSpecificRun attaches to a known running background task and replays/tails
// its stream (recovering on network drops).
export async function attachSpecificRun<TDetail = unknown>(
  active: DialogueRunSummary,
  deps: RunReconnectDeps<TDetail>,
): Promise<void> {
  deps.dispatch({ type: 'found_active_run', summary: active });
  deps.onAttach?.(active);
  const end = await deps.subscribe((e) => deps.dispatch({ type: 'stream_event', event: e }), deps.signal);
  if (deps.signal.aborted) return;
  const outcome = settleStreamEnd(end, deps.dispatch);
  if (outcome.kind === 'settled') {
    deps.onSettled?.(active, outcome.result);
    return;
  }
  if (outcome.kind === 'network') {
    await recoverActiveRun(deps);
  }
}

// attachActiveRun checks on mount whether an exploration has a running
// background task and replays/tails its stream (recovering on network drops).
export async function attachActiveRun<TDetail = unknown>(deps: RunReconnectDeps<TDetail>): Promise<void> {
  deps.dispatch({ type: 'check' });
  let active: DialogueRunSummary | null = null;
  try {
    active = await deps.getRun();
  } catch {
    if (!deps.signal.aborted) deps.dispatch({ type: 'no_active_run' });
    return;
  }
  if (deps.signal.aborted) return;
  if (!active || active.status !== 'running') {
    deps.dispatch({ type: 'no_active_run' });
    return;
  }
  await attachSpecificRun(active, deps);
}

export interface LocalRunOptions<TDetail = unknown> extends RunReconnectDeps<TDetail> {
  layer: string;
  question: Question;
  retry?: number;
  opening?: Opening;
  start: (on: (e: StreamEvent) => void, signal: AbortSignal) => Promise<Ended>;
  onActivity?: () => void;
  onRunId?: (runId: string) => void;
}

// executeLocalRun runs a locally initiated turn/node/retry stream. On normal
// completion it returns the settled result for the caller to apply. If a
// network drop occurs and recovery succeeds, recoverActiveRun applies the
// result via onSettled/onReload and executeLocalRun returns null so callers
// never double-apply the result (#297).
export async function executeLocalRun<TDetail = unknown>(opts: LocalRunOptions<TDetail>): Promise<unknown> {
  opts.dispatch({ type: 'start_local', layer: opts.layer, question: opts.question, retry: opts.retry, opening: opts.opening });
  opts.onActivity?.();
  const end = await opts.start((e) => {
    if (e.type === 'run' && typeof e.runId === 'string') {
      opts.dispatch({ type: 'run_id', runId: e.runId });
      opts.onRunId?.(e.runId);
      return;
    }
    opts.dispatch({ type: 'stream_event', event: e });
  }, opts.signal);
  if (opts.signal.aborted) return null;
  opts.onActivity?.();
  const outcome = settleStreamEnd(end, opts.dispatch);
  if (outcome.kind === 'settled') return outcome.result;
  if (outcome.kind === 'network') {
    await recoverActiveRun(opts);
    return null;
  }
  return null;
}
