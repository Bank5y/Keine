import { describe, expect, it } from 'vitest';
import type { DialogueRunSummary } from '@/lib/dialogue-runs';
import {
  explorationRunHref,
  formatRunNotification,
  getNotificationPermission,
  initialBackgroundTasks,
  markAllRunsRead,
  markRunRead,
  parseExplorationTarget,
  parseExploreNodeParam,
  reconcileRuns,
  resolveExplorationDeepLink,
  requestDesktopNotificationPermission,
  sendDesktopNotification,
  shouldSendDesktopNotification,
  summarizeTasks,
  type NotificationEnv,
} from '@/lib/background-tasks';

function makeRun(overrides: Partial<DialogueRunSummary> & { id: string }): DialogueRunSummary {
  return {
    explorationId: 10,
    explorationTitle: 'KV Cache 机制',
    courseId: 1,
    lessonId: 2,
    kind: 'turn',
    nodeId: 3,
    question: { text: '请帮我画一张交互式图解', attachments: [] },
    status: 'running',
    startedAt: '2026-04-01T10:00:00Z',
    ...overrides,
  };
}

describe('background task state aggregation and unread counting', () => {
  it('seeds initial snapshot without marking pre-existing finished runs as newly finished or unread', () => {
    const running = makeRun({ id: 'r1', explorationId: 10, status: 'running', startedAt: '2026-04-01T10:05:00Z' });
    const oldDone = makeRun({
      id: 'r2',
      explorationId: 11,
      status: 'done',
      startedAt: '2026-04-01T10:00:00Z',
      finishedAt: '2026-04-01T10:02:00Z',
    });

    const { state, newlyFinished } = reconcileRuns(initialBackgroundTasks, [oldDone, running]);

    expect(newlyFinished).toEqual([]);
    expect(state.initialized).toBe(true);
    expect(state.runs.map((r) => r.id)).toEqual(['r1', 'r2']);
    expect(summarizeTasks(state)).toEqual({
      running: 1,
      unread: 0,
      finished: 1,
      failed: 0,
      total: 2,
    });
  });

  it('detects running -> done/error/stopped transitions once and counts them as unread until acknowledged', () => {
    const r1 = makeRun({ id: 'r1', explorationId: 10, status: 'running', startedAt: '2026-04-01T10:05:00Z' });
    const r2 = makeRun({ id: 'r2', explorationId: 11, status: 'running', startedAt: '2026-04-01T10:04:00Z' });
    const r3 = makeRun({ id: 'r3', explorationId: 12, status: 'running', startedAt: '2026-04-01T10:03:00Z' });

    const s1 = reconcileRuns(initialBackgroundTasks, [r1, r2, r3]).state;
    expect(summarizeTasks(s1)).toEqual({ running: 3, unread: 0, finished: 0, failed: 0, total: 3 });

    const r1Done = { ...r1, status: 'done' as const, finishedAt: '2026-04-01T10:06:00Z' };
    const r2Err = { ...r2, status: 'error' as const, errorMessage: '积分不足', finishedAt: '2026-04-01T10:06:30Z' };
    const s2 = reconcileRuns(s1, [r1Done, r2Err, r3]);

    expect(s2.newlyFinished.map((r) => r.id)).toEqual(['r2', 'r1']);
    expect(summarizeTasks(s2.state)).toEqual({ running: 1, unread: 2, finished: 1, failed: 1, total: 3 });

    // Polling the same snapshot again does not re-emit notifications.
    const s3 = reconcileRuns(s2.state, [r1Done, r2Err, r3]);
    expect(s3.newlyFinished).toEqual([]);
    expect(summarizeTasks(s3.state).unread).toBe(2);

    // Marking one run read decrements unread count.
    const s4 = markRunRead(s3.state, 'r1');
    expect(summarizeTasks(s4).unread).toBe(1);

    // Transitioning r3 -> stopped adds 1 new notification and increments unread.
    const r3Stopped = { ...r3, status: 'stopped' as const, finishedAt: '2026-04-01T10:07:00Z' };
    const s5 = reconcileRuns(s4, [r1Done, r2Err, r3Stopped]);
    expect(s5.newlyFinished.map((r) => r.id)).toEqual(['r3']);
    expect(summarizeTasks(s5.state)).toEqual({ running: 0, unread: 2, finished: 1, failed: 2, total: 3 });

    // Marking all read clears unread count.
    const s6 = markAllRunsRead(s5.state);
    expect(summarizeTasks(s6).unread).toBe(0);
  });

  it('detects a fast run that starts and finishes between two polls', () => {
    const s1 = reconcileRuns(initialBackgroundTasks, []).state;
    const fast = makeRun({
      id: 'fast-1',
      status: 'done',
      startedAt: '2026-04-01T10:05:00Z',
      finishedAt: '2026-04-01T10:05:02Z',
    });

    const s2 = reconcileRuns(s1, [fast]);
    expect(s2.newlyFinished.map((r) => r.id)).toEqual(['fast-1']);
    expect(summarizeTasks(s2.state).unread).toBe(1);
  });
});

describe('exploration deep-link construction and parsing', () => {
  it('builds lesson and paper URLs with exploration and optional node query params', () => {
    expect(explorationRunHref({ explorationId: 42, courseId: 3, lessonId: 9, nodeId: 7 }))
      .toBe('/courses/3/lessons/9?exploration=42&node=7');
    expect(explorationRunHref({ explorationId: 42, courseId: 3, lessonId: 9 }))
      .toBe('/courses/3/lessons/9?exploration=42');
    expect(explorationRunHref({ explorationId: 55, paperId: 12, nodeId: 8 }))
      .toBe('/papers/12/read?exploration=55&node=8');
    expect(explorationRunHref({ explorationId: 55, paperId: 12 }))
      .toBe('/papers/12/read?exploration=55');
    expect(explorationRunHref({ explorationId: 88, source: 'free', nodeId: 12 }))
      .toBe('/explore/e/88?node=12');
    expect(explorationRunHref({ explorationId: 88, source: 'free' }))
      .toBe('/explore/e/88');
    expect(explorationRunHref({ explorationId: 55 })).toBeNull();
  });

  it('parses standalone explore node query param', () => {
    expect(parseExploreNodeParam('?node=12')).toBe(12);
    expect(parseExploreNodeParam('?node=0')).toBeUndefined();
    expect(parseExploreNodeParam('?node=abc')).toBeUndefined();
    expect(parseExploreNodeParam('')).toBeUndefined();
  });

  it('parses valid exploration deep-link query params and ignores invalid values', () => {
    expect(parseExplorationTarget('?exploration=42&node=7')).toEqual({ explorationId: 42, nodeId: 7 });
    expect(parseExplorationTarget('?exploration=42')).toEqual({ explorationId: 42 });
    expect(parseExplorationTarget('?exploration=42&node=0')).toEqual({ explorationId: 42 });
    expect(parseExplorationTarget('?exploration=42&node=bad')).toEqual({ explorationId: 42 });
    expect(parseExplorationTarget('?exploration=0')).toBeNull();
    expect(parseExplorationTarget('?exploration=abc')).toBeNull();
    expect(parseExplorationTarget('')).toBeNull();
  });
});

describe('browser Notification API permission degradation and dispatch', () => {
  it('formats distinct titles and variants for done, stopped, and error runs', () => {
    const done = formatRunNotification(makeRun({ id: 'r1', status: 'done', explorationTitle: 'FlashAttention' }));
    expect(done.variant).toBe('success');
    expect(done.title).toContain('FlashAttention');

    const stopped = formatRunNotification(makeRun({ id: 'r2', status: 'stopped', explorationTitle: 'FlashAttention' }));
    expect(stopped.variant).toBe('stopped');
    expect(stopped.title).toContain('已停止');

    const err = formatRunNotification(makeRun({ id: 'r3', status: 'error', explorationTitle: 'FlashAttention', errorMessage: '额度已用完' }));
    expect(err.variant).toBe('error');
    expect(err.body).toContain('额度已用完');
  });

  it('degrades gracefully when Notification API is unsupported or denied', async () => {
    const unsupportedEnv: NotificationEnv = { Notification: undefined, documentHidden: true };
    expect(getNotificationPermission(unsupportedEnv)).toBe('unsupported');
    expect(shouldSendDesktopNotification(unsupportedEnv)).toBe(false);
    expect(await requestDesktopNotificationPermission(unsupportedEnv)).toBe('unsupported');
    expect(sendDesktopNotification(makeRun({ id: 'r1', status: 'done' }), undefined, unsupportedEnv)).toBe(false);

    class DeniedNotification {
      static permission: NotificationPermission = 'denied';
      static async requestPermission(): Promise<NotificationPermission> {
        return 'denied';
      }
      onclick: (() => void) | null = null;
    }
    const deniedEnv: NotificationEnv = { Notification: DeniedNotification, documentHidden: true };
    expect(getNotificationPermission(deniedEnv)).toBe('denied');
    expect(shouldSendDesktopNotification(deniedEnv)).toBe(false);
    expect(await requestDesktopNotificationPermission(deniedEnv)).toBe('denied');
    expect(sendDesktopNotification(makeRun({ id: 'r1', status: 'done' }), undefined, deniedEnv)).toBe(false);
  });

  it('sends desktop notification only when hidden and granted, and focuses + navigates on click', () => {
    const created: { title: string; body?: string; tag?: string; instance: FakeNotification }[] = [];
    let focused = false;
    let clicked = false;
    let closed = false;

    class FakeNotification {
      static permission: NotificationPermission = 'granted';
      onclick: (() => void) | null = null;
      constructor(title: string, options?: NotificationOptions) {
        created.push({ title, body: options?.body, tag: options?.tag, instance: this });
      }
      close() {
        closed = true;
      }
    }

    const visibleEnv: NotificationEnv = { Notification: FakeNotification, documentHidden: false };
    expect(shouldSendDesktopNotification(visibleEnv)).toBe(false);
    expect(sendDesktopNotification(makeRun({ id: 'r1', status: 'done' }), () => { clicked = true; }, visibleEnv)).toBe(false);
    expect(created).toHaveLength(0);

    const hiddenEnv: NotificationEnv = {
      Notification: FakeNotification,
      documentHidden: true,
      focusWindow: () => { focused = true; },
    };
    expect(shouldSendDesktopNotification(hiddenEnv)).toBe(true);
    expect(sendDesktopNotification(makeRun({ id: 'r1', status: 'done', explorationTitle: 'RoPE 位置编码' }), () => { clicked = true; }, hiddenEnv)).toBe(true);
    expect(created).toHaveLength(1);
    expect(created[0].title).toContain('RoPE 位置编码');
    expect(created[0].tag).toBe('keine-run-r1');

    created[0].instance.onclick?.();
    expect(focused).toBe(true);
    expect(clicked).toBe(true);
    expect(closed).toBe(true);
  });

  it('does not throw if Notification constructor throws at runtime', () => {
    class ThrowingNotification {
      static permission: NotificationPermission = 'granted';
      onclick: (() => void) | null = null;
      constructor() {
        throw new TypeError('Illegal constructor');
      }
    }
    const env: NotificationEnv = { Notification: ThrowingNotification, documentHidden: true };
    expect(sendDesktopNotification(makeRun({ id: 'r1', status: 'done' }), undefined, env)).toBe(false);
  });
});

describe('resolveExplorationDeepLink (#298)', () => {
  it('clears URL params only after desktop fetch resolves so synchronous search re-render does not cancel the fetch', async () => {
    let cleanup: (() => void) | undefined;
    let cleared = 0;
    const opened: { detail: string; nodeId?: number }[] = [];
    let resolveFetch!: (v: string) => void;

    cleanup = resolveExplorationDeepLink<string>({
      search: '?exploration=42&node=7',
      wide: true,
      clearParams: () => {
        cleared++;
        // Simulates setParam() -> useSearch() synchronous re-render -> React effect cleanup
        cleanup?.();
      },
      openNarrow: () => { throw new Error('should not open narrow on desktop'); },
      fetchDetail: () => new Promise<string>((r) => { resolveFetch = r; }),
      openDesktop: (detail, nodeId) => { opened.push({ detail, nodeId }); },
      onError: () => { throw new Error('unexpected error'); },
    });

    // Params must NOT be cleared before fetch resolves
    expect(cleared).toBe(0);
    expect(opened).toEqual([]);

    resolveFetch('exp-42-detail');
    await Promise.resolve();
    await Promise.resolve();

    expect(cleared).toBe(1);
    expect(opened).toEqual([{ detail: 'exp-42-detail', nodeId: 7 }]);
  });

  it('aborts desktop open if cleaned up before fetch resolves', async () => {
    let cleared = 0;
    const opened: { detail: string; nodeId?: number }[] = [];
    let resolveFetch!: (v: string) => void;

    const cleanup = resolveExplorationDeepLink<string>({
      search: '?exploration=42&node=7',
      wide: true,
      clearParams: () => { cleared++; },
      openNarrow: () => {},
      fetchDetail: () => new Promise<string>((r) => { resolveFetch = r; }),
      openDesktop: (detail, nodeId) => { opened.push({ detail, nodeId }); },
      onError: () => {},
    });

    cleanup?.();
    resolveFetch('exp-42-detail');
    await Promise.resolve();
    await Promise.resolve();

    expect(cleared).toBe(0);
    expect(opened).toEqual([]);
  });

  it('clears params and opens narrow sheet immediately when not wide', () => {
    let cleared = 0;
    const narrow: { explorationId: number; nodeId?: number }[] = [];

    resolveExplorationDeepLink<string>({
      search: '?exploration=42&node=7',
      wide: false,
      clearParams: () => { cleared++; },
      openNarrow: (target) => { narrow.push(target); },
      fetchDetail: () => { throw new Error('should not fetch on narrow'); },
      openDesktop: () => {},
      onError: () => {},
    });

    expect(cleared).toBe(1);
    expect(narrow).toEqual([{ explorationId: 42, nodeId: 7 }]);
  });
});
