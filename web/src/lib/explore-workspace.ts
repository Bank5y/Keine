// Pure state & routing helpers for the standalone 「探索」 workspace (#309, ADR 0019).

import {
  isFreeExploration,
  type ExplorationDetail,
  type ExplorationSource,
  type ExplorationStorage,
  type LibraryFileGroup,
  type LibraryFileType,
  type RecentExploration,
  type SidebarCourseProject,
  type SidebarFreeProject,
  type SidebarPaperProject,
} from '@/lib/explorations';

export const RECENT_EXPLORATIONS_LIMIT = 5;
export const MAX_FREE_TITLE_LENGTH = 80;
export const MAX_PROJECT_NAME_LENGTH = 40;
// Below this desktop width, opening the right-side FilePreviewPane automatically
// collapses the left sidebar into Scheme C's 56px icon rail so the dialogue and
// file preview both stay comfortable (#309).
export const AUTO_COLLAPSE_SIDEBAR_MAX_WIDTH = 1480;
export const DESKTOP_MIN_WIDTH = 761;

export type ExploreRoute =
  | { kind: 'new' }
  | { kind: 'exploration'; id: number }
  | { kind: 'project'; projectKind: ExplorationSource; id: number }
  | { kind: 'library' };

export function parseExploreRoute(path: string): ExploreRoute {
  const clean = path.replace(/\/+$/, '') || '/explore';
  if (clean === '/explore/library') return { kind: 'library' };
  const pm = /^\/explore\/projects\/(free|course|paper)\/(\d+)$/.exec(clean);
  if (pm) {
    const id = Number(pm[2]);
    if (Number.isSafeInteger(id) && id > 0) {
      return { kind: 'project', projectKind: pm[1] as ExplorationSource, id };
    }
  }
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
    case 'project':
      return `/explore/projects/${route.projectKind}/${route.id}`;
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

// ---- Sidebar Level-1 project tree filtering (#310) ----

export function validateProjectName(raw: string): { ok: true; name: string } | { ok: false; message: string } {
  const name = raw.trim().replace(/\s+/g, ' ');
  if (!name) return { ok: false, message: '项目名称不能为空' };
  if ([...name].length > MAX_PROJECT_NAME_LENGTH) {
    return { ok: false, message: `项目名称不能超过 ${MAX_PROJECT_NAME_LENGTH} 个字符` };
  }
  return { ok: true, name };
}

const includesCI = (text: string, q: string) => text.toLowerCase().includes(q);

export function filterFreeProjects(projects: SidebarFreeProject[], query: string): SidebarFreeProject[] {
  const q = query.trim().toLowerCase();
  if (!q) return projects;
  const out: SidebarFreeProject[] = [];
  for (const p of projects) {
    if (includesCI(p.name, q)) {
      out.push(p);
      continue;
    }
    const exps = p.explorations.filter((e) => includesCI(e.title, q));
    if (exps.length > 0) {
      out.push({ ...p, explorations: exps });
    }
  }
  return out;
}

export function filterCourseProjects(courses: SidebarCourseProject[], query: string): SidebarCourseProject[] {
  const q = query.trim().toLowerCase();
  if (!q) return courses;
  const out: SidebarCourseProject[] = [];
  for (const c of courses) {
    if (includesCI(c.title, q)) {
      out.push(c);
      continue;
    }
    const lessons = [];
    for (const l of c.lessons) {
      if (includesCI(l.title, q)) {
        lessons.push(l);
        continue;
      }
      const exps = l.explorations.filter((e) => includesCI(e.title, q));
      if (exps.length > 0) {
        lessons.push({ ...l, explorations: exps });
      }
    }
    if (lessons.length > 0) {
      out.push({ ...c, lessons });
    }
  }
  return out;
}

export function filterPaperProjects(papers: SidebarPaperProject[], query: string): SidebarPaperProject[] {
  const q = query.trim().toLowerCase();
  if (!q) return papers;
  const out: SidebarPaperProject[] = [];
  for (const p of papers) {
    if (includesCI(p.title, q)) {
      out.push(p);
      continue;
    }
    const exps = p.explorations.filter((e) => includesCI(e.title, q));
    if (exps.length > 0) {
      out.push({ ...p, explorations: exps });
    }
  }
  return out;
}

// ---- Resource Library filtering, quota formatting & optimistic updates (#311) ----

export function filterLibraryGroups(
  groups: LibraryFileGroup[],
  filter: { query: string; fileType: '' | LibraryFileType; source: '' | ExplorationSource },
): LibraryFileGroup[] {
  const q = filter.query.trim().toLowerCase();
  return groups.filter((g) => {
    if (filter.fileType && g.fileType !== filter.fileType) return false;
    if (filter.source && g.source !== filter.source) return false;
    if (q && !includesCI(g.path, q) && !includesCI(g.explorationTitle, q)) return false;
    return true;
  });
}

export function quotaUsageRatio(storage: Pick<ExplorationStorage, 'usedBytes' | 'quotaBytes'>): {
  percent: number;
  level: 'ok' | 'warn' | 'danger';
} {
  if (storage.quotaBytes <= 0) {
    return { percent: storage.usedBytes > 0 ? 100 : 0, level: storage.usedBytes > 0 ? 'danger' : 'ok' };
  }
  const raw = Math.round((storage.usedBytes / storage.quotaBytes) * 1000) / 10;
  const percent = Math.min(100, Math.max(0, raw));
  const level = percent >= 95 ? 'danger' : percent >= 80 ? 'warn' : 'ok';
  return { percent, level };
}

export function formatStorageBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  if (kb < 1024) return `${kb >= 100 ? Math.round(kb) : kb.toFixed(1)} KB`;
  const mb = kb / 1024;
  if (mb < 1024) return `${mb >= 100 ? Math.round(mb) : mb.toFixed(1)} MB`;
  const gb = mb / 1024;
  return `${gb.toFixed(2)} GB`;
}

export function removeSnapshotFromGroups(
  groups: LibraryFileGroup[],
  explorationId: number,
  fileId: number,
): LibraryFileGroup[] {
  const next: LibraryFileGroup[] = [];
  for (const g of groups) {
    if (g.explorationId !== explorationId) {
      next.push(g);
      continue;
    }
    const snapshots = g.snapshots.filter((s) => s.id !== fileId);
    if (snapshots.length === 0) continue;
    if (snapshots.length === g.snapshots.length) {
      next.push(g);
      continue;
    }
    const totalBytes = snapshots.reduce((sum, s) => sum + s.byteSize, 0);
    next.push({
      ...g,
      latest: snapshots[0],
      snapshotCount: snapshots.length,
      totalBytes,
      snapshots,
    });
  }
  return next;
}

export function removePathFromGroups(
  groups: LibraryFileGroup[],
  explorationId: number,
  path: string,
): LibraryFileGroup[] {
  return groups.filter((g) => !(g.explorationId === explorationId && g.path === path));
}
