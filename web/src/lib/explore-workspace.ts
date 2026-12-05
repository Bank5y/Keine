// Pure state & routing helpers for the standalone 「探索」 workspace (#309, ADR 0019).

import { isFreeExploration, type ExplorationDetail, type ExplorationSource, type RecentExploration } from '@/lib/explorations';

export const RECENT_EXPLORATIONS_LIMIT = 5;
export const MAX_FREE_TITLE_LENGTH = 80;
// Below this desktop width, opening the right-side FilePreviewPane automatically
// collapses the left sidebar into Scheme C's 56px icon rail so the dialogue and
// file preview both stay comfortable (#309).
export const AUTO_COLLAPSE_SIDEBAR_MAX_WIDTH = 1480;
export const DESKTOP_MIN_WIDTH = 761;

export type ExploreRoute =
  | { kind: 'new' }
  | { kind: 'exploration'; id: number }
  | { kind: 'library' };

export function parseExploreRoute(path: string): ExploreRoute {
  const clean = path.replace(/\/+$/, '') || '/explore';
  if (clean === '/explore/library') return { kind: 'library' };
  const m = /^\/explore\/e\/(\d+)$/.exec(clean);
  if (m) {
    const id = Number(m[1]);
    if (Number.isSafeInteger(id) && id > 0) {
      return { kind: 'exploration', id };
    }
  }
  return { kind: 'new' };
}

export function exploreHref(route: ExploreRoute): string {
  switch (route.kind) {
    case 'new':
      return '/explore';
    case 'library':
      return '/explore/library';
    case 'exploration':
      return `/explore/e/${route.id}`;
  }
}

export function sourceOfDetail(d: Pick<ExplorationDetail, 'source' | 'projectId' | 'courseId' | 'paperId'>): ExplorationSource {
  if (d.source) return d.source;
  if (isFreeExploration(d)) return 'free';
  if (d.paperId && d.paperId > 0) return 'paper';
  return 'course';
}

export function toRecentExploration(d: ExplorationDetail): RecentExploration {
  const source = sourceOfDetail(d);
  return {
    id: d.id,
    source,
    title: d.title,
    ...(d.courseId ? { courseId: d.courseId } : {}),
    ...(d.courseTitle ? { courseTitle: d.courseTitle } : {}),
    ...(d.lessonId ? { lessonId: d.lessonId } : {}),
    ...(d.lessonTitle ? { lessonTitle: d.lessonTitle } : {}),
    ...(d.paperId ? { paperId: d.paperId } : {}),
    ...(d.paperTitle ? { paperTitle: d.paperTitle } : {}),
    ...(d.projectId ? { projectId: d.projectId } : {}),
    ...(d.projectName ? { projectName: d.projectName } : {}),
    nodes: Math.max(0, d.nodes.length - 1),
    activeAt: d.activeAt ?? d.createdAt,
    createdAt: d.createdAt,
  };
}

// upsertRecent maintains the fixed top-5 recent list on creation/new turn
// (bump = true) or in-place updates like manual rename (bump = false).
export function upsertRecent(
  list: RecentExploration[],
  item: RecentExploration,
  opts: { bump?: boolean; limit?: number } = {},
): RecentExploration[] {
  const limit = opts.limit ?? RECENT_EXPLORATIONS_LIMIT;
  const idx = list.findIndex((x) => x.id === item.id);
  if (opts.bump) {
    const rest = idx >= 0 ? list.filter((x) => x.id !== item.id) : list;
    return [item, ...rest].slice(0, limit);
  }
  if (idx < 0) return list;
  const next = [...list];
  next[idx] = { ...list[idx], ...item };
  return next;
}

export function removeRecent(list: RecentExploration[], id: number): RecentExploration[] {
  const next = list.filter((x) => x.id !== id);
  return next.length === list.length ? list : next;
}

export interface OriginLink {
  href: string;
  label: string;
  context: string;
}

export function originLinkFor(d: ExplorationDetail): OriginLink | null {
  const src = sourceOfDetail(d);
  if (src === 'free') return null;
  if (src === 'paper' && d.paperId && d.paperId > 0) {
    return {
      href: `/papers/${d.paperId}/read?exploration=${d.id}`,
      label: '回到原文',
      context: d.paperTitle || '论文原文',
    };
  }
  if (src === 'course' && d.courseId > 0) {
    const context = [d.courseTitle, d.lessonTitle].filter(Boolean).join(' · ') || '课程原文';
    if (d.lessonId && d.lessonId > 0) {
      return {
        href: `/courses/${d.courseId}/lessons/${d.lessonId}?exploration=${d.id}`,
        label: '回到原文',
        context,
      };
    }
    return {
      href: `/courses/${d.courseId}`,
      label: '查看课程',
      context,
    };
  }
  return null;
}

export function recentSubtitle(item: RecentExploration): string {
  if (item.source === 'free') return item.projectName || '默认';
  if (item.source === 'paper') return item.paperTitle || '论文';
  return item.courseTitle || item.lessonTitle || '课程';
}

export function shouldAutoCollapseSidebar(viewportWidth: number): boolean {
  return viewportWidth >= DESKTOP_MIN_WIDTH && viewportWidth <= AUTO_COLLAPSE_SIDEBAR_MAX_WIDTH;
}

export function validateFreeTitle(raw: string): { ok: true; title: string } | { ok: false; message: string } {
  const title = raw.trim().replace(/\s+/g, ' ');
  if (!title) return { ok: false, message: '标题不能为空' };
  if ([...title].length > MAX_FREE_TITLE_LENGTH) {
    return { ok: false, message: `标题不能超过 ${MAX_FREE_TITLE_LENGTH} 个字符` };
  }
  return { ok: true, title };
}

export function totalTurns(d: ExplorationDetail): number {
  return d.nodes.reduce((sum, n) => sum + n.turns.length, 0);
}
