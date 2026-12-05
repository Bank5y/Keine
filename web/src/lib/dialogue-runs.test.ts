import { describe, expect, it } from 'vitest';
import { openingLayerKey } from '@/lib/dialogue';
import {
  clearRefusedRuns,
  executeLocalRun,
  initialReconnect,
  layerForRun,
  MAX_RECONNECT_ATTEMPTS,
  reconnectDelayMs,
  stepReconnect,
  stepRunsMap,
  type DialogueRunSummary,
  type ReconnectEvent,
  type ReconnectState,
  type RunsMap,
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
      layer: openingLayerKey('run-2'),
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

describe('executeLocalRun reconnect settlement (#297)', () => {
  const makeDispatcher = () => {
    let state: ReconnectState = initialReconnect;
    const dispatch = (e: ReconnectEvent) => {
      state = stepReconnect(state, e);
      return state;
    };
    return { dispatch, getState: () => state };
  };

  it('returns the result directly on normal completion without calling onSettled', async () => {
    const { dispatch, getState } = makeDispatcher();
    const settled: unknown[] = [];
    const ac = new AbortController();

    const result = await executeLocalRun({
      layer: '10',
      question: sampleTurnRun.question,
      signal: ac.signal,
      dispatch,
      start: async () => ({ ok: true, result: { id: 101 } }),
      getRun: async () => null,
      subscribe: async () => ({ ok: false, code: 'network', message: 'net' }),
      reload: async () => null,
      sleep: async () => {},
      onSettled: (_s, r) => { settled.push(r); },
    });

    expect(result).toEqual({ id: 101 });
    expect(settled).toEqual([]);
    expect(getState()).toEqual({ phase: 'idle' });
  });

  it('applies settled result exactly once via onSettled and returns null after network reconnect', async () => {
    const { dispatch, getState } = makeDispatcher();
    const settled: { summary: DialogueRunSummary; result: unknown }[] = [];
    const attached: DialogueRunSummary[] = [];
    const ac = new AbortController();

    const result = await executeLocalRun({
      layer: openingLayerKey('local-1'),
      opening: { kind: 'branch', fork: 7 },
      question: sampleNodeRun.question,
      signal: ac.signal,
      dispatch,
      start: async () => ({ ok: false, code: 'network', message: '连接中断' }),
      getRun: async () => sampleNodeRun,
      subscribe: async () => ({ ok: true, result: { id: 202, kind: 'branch' } }),
      reload: async () => null,
      sleep: async () => {},
      onAttach: (s) => { attached.push(s); },
      onSettled: (summary, r) => { settled.push({ summary, result: r }); },
    });

    // Critical (#297): return value MUST be null because onSettled already applied the result;
    // returning the result again would cause send()/submit() to apply onDetail twice!
    expect(result).toBeNull();
    expect(attached).toEqual([sampleNodeRun]);
    expect(settled).toEqual([{ summary: sampleNodeRun, result: { id: 202, kind: 'branch' } }]);
    expect(getState()).toEqual({ phase: 'idle' });
  });

  it('applies partial error result exactly once via onSettled and returns null after network reconnect', async () => {
    const { dispatch, getState } = makeDispatcher();
    const settled: unknown[] = [];
    const ac = new AbortController();

    const result = await executeLocalRun({
      layer: '10',
      question: sampleTurnRun.question,
      signal: ac.signal,
      dispatch,
      start: async () => ({ ok: false, code: 'network', message: '连接中断' }),
      getRun: async () => sampleTurnRun,
      subscribe: async () => ({ ok: false, code: 'stopped', message: '已停止', result: { id: 303 } }),
      reload: async () => null,
      sleep: async () => {},
      onSettled: (_s, r) => { settled.push(r); },
    });

    expect(result).toBeNull();
    expect(settled).toEqual([{ id: 303 }]);
    expect(getState()).toEqual({ phase: 'idle' });
  });

  it('captures X-Run-Id via run event and invokes onRunId', async () => {
    const { dispatch, getState } = makeDispatcher();
    const capturedIds: string[] = [];
    const seenRunIdsDuringStream: Array<string | undefined> = [];
    const ac = new AbortController();

    const result = await executeLocalRun({
      layer: '10',
      question: sampleTurnRun.question,
      signal: ac.signal,
      dispatch,
      start: async (on) => {
        on({ type: 'run', runId: 'srv-run-42' });
        seenRunIdsDuringStream.push(
          getState().phase === 'streaming' ? (getState() as Extract<ReconnectState, { phase: 'streaming' }>).runId : undefined,
        );
        on({ type: 'delta', text: '正文' });
        return { ok: true, result: { id: 404 } };
      },
      getRun: async () => null,
      subscribe: async () => ({ ok: false, code: 'network', message: 'net' }),
      reload: async () => null,
      sleep: async () => {},
      onRunId: (id) => { capturedIds.push(id); },
    });

    expect(result).toEqual({ id: 404 });
    expect(capturedIds).toEqual(['srv-run-42']);
    expect(seenRunIdsDuringStream).toEqual(['srv-run-42']);
  });
});

describe('multi-node concurrent RunsMap isolation', () => {
  it('runs multiple nodes concurrently and stopping one never stops or affects another', () => {
    let map: RunsMap = {};
    map = stepRunsMap(map, '10', { type: 'start_local', layer: '10', question: { text: '节点10问题', attachments: [] } });
    map = stepRunsMap(map, '10', { type: 'run_id', runId: 'r10' });
    map = stepRunsMap(map, '11', { type: 'start_local', layer: '11', question: { text: '节点11问题', attachments: [] } });
    map = stepRunsMap(map, '11', { type: 'run_id', runId: 'r11' });

    map = stepRunsMap(map, '10', { type: 'stream_event', event: { type: 'delta', text: '节点10输出' } });
    map = stepRunsMap(map, '11', { type: 'stream_event', event: { type: 'delta', text: '节点11输出' } });

    // Request stop on node 10 only.
    map = stepRunsMap(map, '10', { type: 'stop_requested' });

    const s10 = map['10'];
    const s11 = map['11'];
    expect(s10?.phase).toBe('streaming');
    expect(s11?.phase).toBe('streaming');
    if (s10?.phase !== 'streaming' || s11?.phase !== 'streaming') throw new Error('expected streaming');
    expect(s10.stopping).toBe(true);
    expect(s11.stopping).toBeUndefined();
    expect(s10.run.text).toBe('节点10输出');
    expect(s11.run.text).toBe('节点11输出');

    // Node 10 finishes as stopped while node 11 continues streaming cleanly.
    map = stepRunsMap(map, '10', { type: 'stream_error', code: 'stopped', message: '已停止', result: { id: 1 } });
    map = stepRunsMap(map, '10', { type: 'reset' });
    map = stepRunsMap(map, '11', { type: 'stream_event', event: { type: 'delta', text: '续写' } });

    expect(map['10']).toBeUndefined();
    const s11After = map['11'];
    if (s11After?.phase !== 'streaming') throw new Error('expected node 11 still streaming');
    expect(s11After.run.text).toBe('节点11输出续写');
    expect(s11After.stopping).toBeUndefined();
  });

  it('keeps refusal on one node isolated and clearRefusedRuns leaves running nodes untouched', () => {
    let map: RunsMap = {};
    map = stepRunsMap(map, '10', { type: 'start_local', layer: '10', question: { text: '节点10问题', attachments: [] } });
    map = stepRunsMap(map, '11', { type: 'start_local', layer: '11', question: { text: '节点11问题', attachments: [] } });
    map = stepRunsMap(map, '11', { type: 'stream_error', code: 'node_run_in_progress', message: '这个节点正在生成回答' });

    expect(map['10']?.phase).toBe('streaming');
    expect(map['11']?.phase).toBe('refused');

    // Switching nodes clears refused banners without interrupting running node 10.
    const cleared = clearRefusedRuns(map);
    expect(cleared['10']?.phase).toBe('streaming');
    expect(cleared['11']).toBeUndefined();
  });

  it('tracks multiple opening branches concurrently under distinct opening keys', () => {
    let map: RunsMap = {};
    const k1 = openingLayerKey('local-1');
    const k2 = openingLayerKey('local-2');

    map = stepRunsMap(map, k1, {
      type: 'start_local',
      layer: k1,
      opening: { kind: 'child', fork: 1 },
      question: { text: '分支1', attachments: [] },
    });
    map = stepRunsMap(map, k2, {
      type: 'start_local',
      layer: k2,
      opening: { kind: 'branch', fork: 1 },
      question: { text: '分支2', attachments: [] },
    });

    expect(map[k1]?.phase).toBe('streaming');
    expect(map[k2]?.phase).toBe('streaming');

    map = stepRunsMap(map, k1, { type: 'stream_done', result: { id: 100 } });
    map = stepRunsMap(map, k1, { type: 'reset' });
    expect(map[k1]).toBeUndefined();
    expect(map[k2]?.phase).toBe('streaming');
  });
});
