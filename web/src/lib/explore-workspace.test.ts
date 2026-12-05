import { describe, expect, it } from 'vitest';
import type { ExplorationDetail, RecentExploration } from '@/lib/explorations';
import {
  exploreHref,
  originLinkFor,
  parseExploreRoute,
  recentSubtitle,
  removeRecent,
  shouldAutoCollapseSidebar,
  toRecentExploration,
  totalTurns,
  upsertRecent,
  validateFreeTitle,
} from '@/lib/explore-workspace';

function recentItem(id: number, overrides: Partial<RecentExploration> = {}): RecentExploration {
  return {
    id,
    source: 'free',
    title: `探索 ${id}`,
    projectId: 1,
    projectName: '默认',
    nodes: 0,
    activeAt: `2026-04-01T10:0${id}:00Z`,
    createdAt: `2026-04-01T10:0${id}:00Z`,
    ...overrides,
  };
}

function detailItem(overrides: Partial<ExplorationDetail> = {}): ExplorationDetail {
  return {
    id: 10,
    source: 'free',
    courseId: 0,
    projectId: 1,
    projectName: '默认',
    quote: '',
    state: 'attached',
    lessonTitle: '',
    title: 'Pre-LN 梯度流',
    concept: '',
    explanation: '',
    firstQuestion: '为什么用 Pre-LN？',
    nodes: [
      { id: 100, kind: 'main', name: 'Pre-LN 梯度流', parentId: null, forkTurnId: null, turns: [], createdAt: '2026-04-01T10:00:00Z' },
    ],
    createdAt: '2026-04-01T10:00:00Z',
    activeAt: '2026-04-01T10:00:00Z',
    ...overrides,
  };
}

describe('parseExploreRoute & exploreHref', () => {
  it('parses new, exploration detail, and library routes', () => {
    expect(parseExploreRoute('/explore')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/e/42')).toEqual({ kind: 'exploration', id: 42 });
    expect(parseExploreRoute('/explore/library')).toEqual({ kind: 'library' });
    expect(parseExploreRoute('/explore/e/0')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/e/abc')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/unknown')).toEqual({ kind: 'new' });

    expect(exploreHref({ kind: 'new' })).toBe('/explore');
    expect(exploreHref({ kind: 'library' })).toBe('/explore/library');
    expect(exploreHref({ kind: 'exploration', id: 42 })).toBe('/explore/e/42');
  });
});

describe('upsertRecent & removeRecent', () => {
  it('prepends and caps at 5 items when bump=true', () => {
    const initial = [5, 4, 3, 2, 1].map((id) => recentItem(id));
    const added = upsertRecent(initial, recentItem(6), { bump: true });
    expect(added.map((x) => x.id)).toEqual([6, 5, 4, 3, 2]);

    const bumped = upsertRecent(added, recentItem(3, { title: '更新后 3' }), { bump: true });
    expect(bumped.map((x) => x.id)).toEqual([3, 6, 5, 4, 2]);
    expect(bumped[0].title).toBe('更新后 3');
  });

  it('updates in place without reordering when bump=false (rename)', () => {
    const initial = [5, 4, 3].map((id) => recentItem(id));
    const renamed = upsertRecent(initial, recentItem(4, { title: '新标题' }), { bump: false });
    expect(renamed.map((x) => x.id)).toEqual([5, 4, 3]);
    expect(renamed[1].title).toBe('新标题');

    // Non-member is not inserted when bump=false.
    expect(upsertRecent(initial, recentItem(99), { bump: false }).map((x) => x.id)).toEqual([5, 4, 3]);
  });

  it('removes an item by id', () => {
    const initial = [5, 4, 3].map((id) => recentItem(id));
    expect(removeRecent(initial, 4).map((x) => x.id)).toEqual([5, 3]);
    expect(removeRecent(initial, 99)).toBe(initial);
  });
});

describe('originLinkFor & recentSubtitle', () => {
  it('returns null for free explorations and deep links for course/paper explorations', () => {
    expect(originLinkFor(detailItem())).toBeNull();

    expect(originLinkFor(detailItem({
      id: 20, source: 'course', projectId: undefined, projectName: undefined,
      courseId: 3, courseTitle: 'CS336', lessonId: 9, lessonTitle: '第 2 讲',
    }))).toEqual({
      href: '/courses/3/lessons/9?exploration=20',
      label: '回到原文',
      context: 'CS336 · 第 2 讲',
    });

    expect(originLinkFor(detailItem({
      id: 21, source: 'course', projectId: undefined, projectName: undefined,
      courseId: 3, courseTitle: 'CS336', lessonId: 0, lessonTitle: '',
    }))).toEqual({
      href: '/courses/3',
      label: '查看课程',
      context: 'CS336',
    });

    expect(originLinkFor(detailItem({
      id: 30, source: 'paper', projectId: undefined, projectName: undefined,
      courseId: 0, paperId: 12, paperTitle: 'ReAct Paper',
    }))).toEqual({
      href: '/papers/12/read?exploration=30',
      label: '回到原文',
      context: 'ReAct Paper',
    });
  });

  it('formats subtitles by source', () => {
    expect(recentSubtitle(recentItem(1, { source: 'free', projectName: '默认' }))).toBe('默认');
    expect(recentSubtitle(recentItem(2, { source: 'course', courseTitle: '深度学习', lessonTitle: '第 1 讲' }))).toBe('深度学习');
    expect(recentSubtitle(recentItem(3, { source: 'paper', paperTitle: 'FlashAttention' }))).toBe('FlashAttention');
  });
});

describe('shouldAutoCollapseSidebar', () => {
  it('auto-collapses only on narrow-to-medium desktop widths when file preview opens', () => {
    expect(shouldAutoCollapseSidebar(390)).toBe(false);
    expect(shouldAutoCollapseSidebar(760)).toBe(false);
    expect(shouldAutoCollapseSidebar(1024)).toBe(true);
    expect(shouldAutoCollapseSidebar(1280)).toBe(true);
    expect(shouldAutoCollapseSidebar(1440)).toBe(true);
    expect(shouldAutoCollapseSidebar(1600)).toBe(false);
  });
});

describe('validateFreeTitle & detail helpers', () => {
  it('normalizes whitespace and rejects blank or overlong titles', () => {
    expect(validateFreeTitle('  Transformer   架构  ')).toEqual({ ok: true, title: 'Transformer 架构' });
    expect(validateFreeTitle('   ').ok).toBe(false);
    expect(validateFreeTitle('字'.repeat(81)).ok).toBe(false);
    expect(validateFreeTitle('字'.repeat(80)).ok).toBe(true);
  });

  it('maps ExplorationDetail to RecentExploration and counts turns', () => {
    const d = detailItem();
    const rec = toRecentExploration(d);
    expect(rec).toMatchObject({ id: 10, source: 'free', title: 'Pre-LN 梯度流', projectName: '默认', nodes: 0 });
    expect(totalTurns(d)).toBe(0);
  });
});
