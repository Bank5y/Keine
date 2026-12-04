// Background exploration dialogue runs (#297): active run queries, explicit
// stop, SSE reconnect subscription, and pure reconnect state machine.

import { getStream, type StreamEvent } from '@/lib/analysis';
import { api } from '@/lib/api';
import { OPENING, stepRun, type Ended, type NewKind, type Opening, type Run } from '@/lib/dialogue';
import type { Question } from '@/lib/explorations';

export type DialogueRunStatus = 'running' | 'done' | 'stopped' | 'error';
export type DialogueRunKind = 'turn' | 'node' | 'retry';

export interface DialogueRunSummary {
  id: string;
  explorationId: number;
  explorationTitle: string;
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

const emptyRun = (): Run => ({ text: '', activities: [], thinking: false });

export function layerForRun(summary: DialogueRunSummary): { layer: string; retry?: number; opening?: Opening } {
  if (summary.kind === 'node') {
    return {
      layer: OPENING,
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
  | { phase: 'reconnecting'; runId?: string; layer: string; question: Question; run: Run; retry?: number; opening?: Opening; attempt: number }
  | { phase: 'finished'; layer: string; result?: unknown; code?: string; message?: string; reload?: boolean }
  | { phase: 'refused'; layer: string; code: string; message: string };

export type ReconnectEvent =
  | { type: 'check' }
  | { type: 'no_active_run' }
  | { type: 'found_active_run'; summary: DialogueRunSummary }
  | { type: 'start_local'; layer: string; question: Question; retry?: number; opening?: Opening }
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
      if (s.phase === 'streaming') return { ...s, stopping: true };
      return s;
  }
}

// ---- HTTP API helpers ----

export async function listDialogueRuns(): Promise<DialogueRunSummary[]> {
  const res = await api<{ runs: DialogueRunSummary[] }>('GET', '/api/explorations/runs');
  return res.runs ?? [];
}

export async function getExplorationRun(exp: number): Promise<DialogueRunSummary | null> {
  const res = await api<{ run: DialogueRunSummary | null }>('GET', `/api/explorations/${exp}/run`);
  return res.run ?? null;
}

export async function stopExplorationRun(exp: number): Promise<void> {
  await api('POST', `/api/explorations/${exp}/run/stop`);
}

export async function subscribeExplorationRun(exp: number, on: (e: StreamEvent) => void, signal: AbortSignal): Promise<Ended> {
  let end: Ended = { ok: false, code: 'network', message: '连接中断了，请重试。' };
  await getStream(`/api/explorations/${exp}/run/stream`, (e) => {
    if (e.type === 'done') end = { ok: true, result: e.result };
    else if (e.type === 'error') end = { ok: false, code: e.code, message: e.message || '这一轮没有完成，请重试。', result: e.result };
    else on(e);
  }, signal);
  return end;
}
