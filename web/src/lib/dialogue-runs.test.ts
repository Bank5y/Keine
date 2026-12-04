import { describe, expect, it } from 'vitest';
import { OPENING } from '@/lib/dialogue';
import {
  initialReconnect,
  layerForRun,
  MAX_RECONNECT_ATTEMPTS,
  reconnectDelayMs,
  stepReconnect,
  type DialogueRunSummary,
} from '@/lib/dialogue-runs';

const sampleTurnRun: DialogueRunSummary = {
  id: 'run-1',
  explorationId: 42,
  explorationTitle: 'Agent',
  courseId: 1,
  lessonId: 2,
  kind: 'turn',
  nodeId: 10,
  question: { text: '详细展开讲讲', attachments: [] },
  status: 'running',
  startedAt: '2026-12-05T00:00:00Z',
};

const sampleNodeRun: DialogueRunSummary = {
  ...sampleTurnRun,
  id: 'run-2',
  kind: 'node',
  nodeId: undefined,
  forkTurnId: 7,
  nodeKind: 'branch',
};

const sampleRetryRun: DialogueRunSummary = {
  ...sampleTurnRun,
  id: 'run-3',
  kind: 'retry',
  nodeId: 10,
  retryTurnId: 15,
};

describe('layerForRun', () => {
  it('maps turn, retry, and node runs to the right dialogue layer', () => {
    expect(layerForRun(sampleTurnRun)).toEqual({ layer: '10' });
    expect(layerForRun(sampleRetryRun)).toEqual({ layer: '10', retry: 15 });
    expect(layerForRun(sampleNodeRun)).toEqual({
      layer: OPENING,
      opening: { kind: 'branch', fork: 7 },
    });
  });
});

describe('reconnectDelayMs', () => {
  it('backs off exponentially and caps at 8000ms', () => {
    expect(reconnectDelayMs(1)).toBe(500);
    expect(reconnectDelayMs(2)).toBe(1000);
    expect(reconnectDelayMs(3)).toBe(2000);
    expect(reconnectDelayMs(4)).toBe(4000);
    expect(reconnectDelayMs(5)).toBe(8000);
    expect(reconnectDelayMs(9)).toBe(8000);
  });
});

describe('stepReconnect', () => {
  it('stays idle when checking finds no active run', () => {
    const s1 = stepReconnect(initialReconnect, { type: 'check' });
    expect(s1.phase).toBe('checking');
    const s2 = stepReconnect(s1, { type: 'no_active_run' });
    expect(s2).toEqual({ phase: 'idle' });
  });

  it('replays and tails an active run found on mount until done', () => {
    let s = stepReconnect(initialReconnect, { type: 'check' });
    s = stepReconnect(s, { type: 'found_active_run', summary: sampleTurnRun });
    expect(s.phase).toBe('streaming');
    if (s.phase !== 'streaming') throw new Error('expected streaming');
    expect(s.layer).toBe('10');
    expect(s.runId).toBe('run-1');
    expect(s.question.text).toBe('详细展开讲讲');

    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '前半段。' } });
    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '后半段。' } });
    if (s.phase !== 'streaming') throw new Error('expected streaming');
    expect(s.run.text).toBe('前半段。后半段。');

    s = stepReconnect(s, { type: 'stream_done', result: { id: 99, reply: '前半段。后半段。' } });
    expect(s).toEqual({
      phase: 'finished',
      layer: '10',
      result: { id: 99, reply: '前半段。后半段。' },
    });
  });

  it('transitions through reconnecting on stream drop and reloads if run finished meanwhile', () => {
    let s = stepReconnect(initialReconnect, {
      type: 'start_local',
      layer: '10',
      question: sampleTurnRun.question,
    });
    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '第一段' } });

    // Network drop enters reconnecting with attempt=1 and preserves displayed text
    s = stepReconnect(s, { type: 'stream_dropped' });
    expect(s.phase).toBe('reconnecting');
    if (s.phase !== 'reconnecting') throw new Error('expected reconnecting');
    expect(s.attempt).toBe(1);
    expect(s.run.text).toBe('第一段');

    // If re-checking finds the run finished while disconnected, request a DB reload
    const reloaded = stepReconnect(s, { type: 'no_active_run' });
    expect(reloaded).toEqual({ phase: 'finished', layer: '10', reload: true });
  });

  it('resets buffered text cleanly when re-attaching to an active run stream to avoid duplicating replay', () => {
    let s = stepReconnect(initialReconnect, {
      type: 'start_local',
      layer: '10',
      question: sampleTurnRun.question,
    });
    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '第一段' } });
    s = stepReconnect(s, { type: 'stream_dropped' });

    // Re-attaching to /run/stream will replay from event 0, so run resets to empty
    s = stepReconnect(s, { type: 'found_active_run', summary: sampleTurnRun });
    expect(s.phase).toBe('streaming');
    if (s.phase !== 'streaming') throw new Error('expected streaming');
    expect(s.run.text).toBe('');

    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '第一段' } });
    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '第二段' } });
    if (s.phase !== 'streaming') throw new Error('expected streaming');
    expect(s.run.text).toBe('第一段第二段');
  });

  it('falls back to reload after exceeding MAX_RECONNECT_ATTEMPTS', () => {
    let s = stepReconnect(initialReconnect, {
      type: 'start_local',
      layer: '10',
      question: sampleTurnRun.question,
    });
    for (let i = 1; i <= MAX_RECONNECT_ATTEMPTS; i++) {
      s = stepReconnect(s, { type: 'stream_dropped' });
      expect(s.phase).toBe('reconnecting');
      if (s.phase === 'reconnecting') expect(s.attempt).toBe(i);
    }
    s = stepReconnect(s, { type: 'stream_dropped' });
    expect(s).toEqual({ phase: 'finished', layer: '10', reload: true });
  });

  it('marks stopping on explicit stop and finishes with kept partial result', () => {
    let s = stepReconnect(initialReconnect, {
      type: 'start_local',
      layer: '10',
      question: sampleTurnRun.question,
    });
    s = stepReconnect(s, { type: 'stream_event', event: { type: 'delta', text: '写到一半' } });
    s = stepReconnect(s, { type: 'stop_requested' });
    expect(s.phase).toBe('streaming');
    if (s.phase !== 'streaming') throw new Error('expected streaming');
    expect(s.stopping).toBe(true);

    s = stepReconnect(s, {
      type: 'stream_error',
      code: 'stopped',
      message: '已停止生成',
      result: { id: 55, reply: '写到一半', meta: { interrupted: 'stopped' } },
    });
    expect(s).toEqual({
      phase: 'finished',
      layer: '10',
      code: 'stopped',
      message: '已停止生成',
      result: { id: 55, reply: '写到一半', meta: { interrupted: 'stopped' } },
    });
  });

  it('transitions to refused when server rejects before starting (no result)', () => {
    let s = stepReconnect(initialReconnect, {
      type: 'start_local',
      layer: '10',
      question: sampleTurnRun.question,
    });
    s = stepReconnect(s, {
      type: 'stream_error',
      code: 'too_many_runs',
      message: '同时进行的后台探索任务已达上限（最多 3 个）',
    });
    expect(s).toEqual({
      phase: 'refused',
      layer: '10',
      code: 'too_many_runs',
      message: '同时进行的后台探索任务已达上限（最多 3 个）',
    });
  });
});
