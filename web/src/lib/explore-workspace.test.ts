import { describe, expect, it } from 'vitest';
import type {
  ExplorationDetail,
  LibraryFileGroup,
  RecentExploration,
  SidebarCourseProject,
  SidebarFreeProject,
  SidebarPaperProject,
} from '@/lib/explorations';
import {
  exploreHref,
  filterCourseProjects,
  filterFreeProjects,
  filterLibraryGroups,
  filterPaperProjects,
  formatStorageBytes,
  originLinkFor,
  parseExploreRoute,
  quotaUsageRatio,
  recentSubtitle,
  removePathFromGroups,
  removeRecent,
  removeSnapshotFromGroups,
  shouldAutoCollapseSidebar,
  toRecentExploration,
  totalTurns,
  upsertRecent,
  validateFreeTitle,
  validateProjectName,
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
    expect(parseExploreRoute('/explore/projects/free/7')).toEqual({ kind: 'project', projectKind: 'free', id: 7 });
    expect(parseExploreRoute('/explore/projects/course/3')).toEqual({ kind: 'project', projectKind: 'course', id: 3 });
    expect(parseExploreRoute('/explore/projects/paper/12')).toEqual({ kind: 'project', projectKind: 'paper', id: 12 });
    expect(parseExploreRoute('/explore/projects/invalid/12')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/library')).toEqual({ kind: 'library' });
    expect(parseExploreRoute('/explore/e/0')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/e/abc')).toEqual({ kind: 'new' });
    expect(parseExploreRoute('/explore/unknown')).toEqual({ kind: 'new' });

    expect(exploreHref({ kind: 'new' })).toBe('/explore');
    expect(exploreHref({ kind: 'library' })).toBe('/explore/library');
    expect(exploreHref({ kind: 'project', projectKind: 'free', id: 7 })).toBe('/explore/projects/free/7');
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

  it('validates custom project names', () => {
    expect(validateProjectName('  系统架构  ')).toEqual({ ok: true, name: '系统架构' });
    expect(validateProjectName('   ').ok).toBe(false);
    expect(validateProjectName('项'.repeat(41)).ok).toBe(false);
    expect(validateProjectName('项'.repeat(40)).ok).toBe(true);
  });
});

describe('sidebar project tree filtering (#310)', () => {
  const freeList: SidebarFreeProject[] = [
    {
      id: 1, name: '默认', isDefault: true, count: 1, createdAt: '', updatedAt: '',
      explorations: [{ id: 10, title: 'KV Cache 显存分析', nodes: 1, activeAt: '', createdAt: '' }],
    },
    {
      id: 2, name: 'GPU 算子', isDefault: false, count: 2, createdAt: '', updatedAt: '',
      explorations: [
        { id: 11, title: 'FlashAttention 推导', nodes: 0, activeAt: '', createdAt: '' },
        { id: 12, title: 'Warp Shuffle 指令', nodes: 0, activeAt: '', createdAt: '' },
      ],
    },
  ];

  const courseList: SidebarCourseProject[] = [
    {
      courseId: 3, title: 'CS336 语言模型', count: 2, activeAt: '',
      lessons: [
        {
          lessonId: 9, lessonKey: 'l1', title: '第 1 讲 分词器',
          explorations: [{ id: 20, title: 'BPE 合并表', nodes: 0, activeAt: '', createdAt: '' }],
        },
        {
          lessonId: 10, lessonKey: 'l2', title: '第 2 讲 架构',
          explorations: [{ id: 21, title: 'RoPE 旋转矩阵', nodes: 1, activeAt: '', createdAt: '' }],
        },
      ],
    },
  ];

  const paperList: SidebarPaperProject[] = [
    {
      paperId: 12, title: 'ReAct Paper', count: 1, activeAt: '',
      explorations: [{ id: 30, title: 'ALFWorld 实验细节', nodes: 0, activeAt: '', createdAt: '' }],
    },
  ];

  it('filters free projects by project name or nested exploration title', () => {
    expect(filterFreeProjects(freeList, 'GPU').map((p) => p.id)).toEqual([2]);
    expect(filterFreeProjects(freeList, 'GPU')[0].explorations).toHaveLength(2);
    const byChild = filterFreeProjects(freeList, 'flashattention');
    expect(byChild).toHaveLength(1);
    expect(byChild[0].explorations.map((e) => e.id)).toEqual([11]);
  });

  it('filters 3-level course tree by course, lesson, or exploration title', () => {
    expect(filterCourseProjects(courseList, 'cs336')[0].lessons).toHaveLength(2);
    const byLesson = filterCourseProjects(courseList, '分词器');
    expect(byLesson[0].lessons.map((l) => l.lessonKey)).toEqual(['l1']);
    const byExp = filterCourseProjects(courseList, 'rope');
    expect(byExp[0].lessons.map((l) => l.lessonKey)).toEqual(['l2']);
    expect(byExp[0].lessons[0].explorations.map((e) => e.id)).toEqual([21]);
  });

  it('filters 2-level paper tree by paper or exploration title', () => {
    expect(filterPaperProjects(paperList, 'react')).toHaveLength(1);
    expect(filterPaperProjects(paperList, 'alfworld')[0].explorations.map((e) => e.id)).toEqual([30]);
    expect(filterPaperProjects(paperList, 'nothing')).toEqual([]);
  });
});

describe('resource library helpers (#311)', () => {
  const mkGroup = (overrides: Partial<LibraryFileGroup> = {}): LibraryFileGroup => ({
    explorationId: 10,
    explorationTitle: 'Attention 可视化',
    source: 'free',
    projectName: '默认',
    path: 'attention.html',
    fileType: 'html',
    latest: {
      id: 2, turnId: 102, nodeId: 100, nodeName: '主节点', path: 'attention.html',
      byteSize: 2048, lines: 50, op: 'update', createdAt: '2026-04-02T10:00:00Z',
    },
    snapshotCount: 2,
    totalBytes: 3072,
    snapshots: [
      {
        id: 2, turnId: 102, nodeId: 100, nodeName: '主节点', path: 'attention.html',
        byteSize: 2048, lines: 50, op: 'update', createdAt: '2026-04-02T10:00:00Z',
      },
      {
        id: 1, turnId: 101, nodeId: 100, nodeName: '主节点', path: 'attention.html',
        byteSize: 1024, lines: 25, op: 'create', createdAt: '2026-04-01T10:00:00Z',
      },
    ],
    ...overrides,
  });

  it('filters library groups by query, file type, and source', () => {
    const list = [
      mkGroup(),
      mkGroup({ explorationId: 20, explorationTitle: '课程架构图', source: 'course', path: 'arch.svg', fileType: 'svg' }),
    ];
    expect(filterLibraryGroups(list, { query: 'arch', fileType: '', source: '' })).toHaveLength(1);
    expect(filterLibraryGroups(list, { query: '', fileType: 'svg', source: '' })).toHaveLength(1);
    expect(filterLibraryGroups(list, { query: '', fileType: '', source: 'free' })).toHaveLength(1);
  });

  it('computes quota ratio levels and formats storage bytes', () => {
    expect(quotaUsageRatio({ usedBytes: 500, quotaBytes: 1000 })).toEqual({ percent: 50, level: 'ok' });
    expect(quotaUsageRatio({ usedBytes: 850, quotaBytes: 1000 })).toEqual({ percent: 85, level: 'warn' });
    expect(quotaUsageRatio({ usedBytes: 980, quotaBytes: 1000 })).toEqual({ percent: 98, level: 'danger' });
    expect(formatStorageBytes(512)).toBe('512 B');
    expect(formatStorageBytes(1536)).toBe('1.5 KB');
    expect(formatStorageBytes(50 * 1024 * 1024)).toBe('50.0 MB');
  });

  it('removes a single snapshot or whole path group cleanly', () => {
    const list = [mkGroup()];
    const afterOne = removeSnapshotFromGroups(list, 10, 2);
    expect(afterOne).toHaveLength(1);
    expect(afterOne[0].latest.id).toBe(1);
    expect(afterOne[0].snapshotCount).toBe(1);
    expect(afterOne[0].totalBytes).toBe(1024);

    expect(removeSnapshotFromGroups(afterOne, 10, 1)).toEqual([]);
    expect(removePathFromGroups(list, 10, 'attention.html')).toEqual([]);
  });
});
