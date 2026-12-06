import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import {
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  FileText,
  Folder,
  FolderInput,
  FolderOpen,
  FolderPlus,
  Loader2,
  Menu,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  Search,
  Telescope,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { BackgroundTasksButton } from '@/components/background-tasks-button';
import { Confirm } from '@/components/confirm';
import { ExplorationDialogue } from '@/components/exploration-dialogue';
import { EmbeddedExplorationPage } from '@/components/exploration-page';
import { ExploreLibraryView } from '@/components/explore-library-view';
import { ExploreProjectView, FreeExploreComposer } from '@/components/explore-project-view';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { ApiError } from '@/lib/api';
import { parseExploreNodeParam } from '@/lib/background-tasks';
import { notifyBackgroundRunActivity, useBackgroundTasks } from '@/lib/background-tasks-store';
import type { DialogueRunSummary } from '@/lib/dialogue-runs';
import {
  createExplorationProject,
  deleteExplorationProject,
  dropExploration,
  getExploration,
  getExplorationSidebar,
  getRecentExplorations,
  moveExploration,
  renameExploration,
  renameExplorationProject,
  type ExplorationDetail,
  type ExplorationSource,
  type RecentExploration,
  type SidebarProjects,
} from '@/lib/explorations';
import {
  MAX_FREE_TITLE_LENGTH,
  MAX_PROJECT_NAME_LENGTH,
  RECENT_EXPLORATIONS_LIMIT,
  exploreHref,
  filterCourseProjects,
  filterFreeProjects,
  filterPaperProjects,
  originLinkFor,
  parseExploreRoute,
  recentSubtitle,
  removeRecent,
  shouldAutoCollapseSidebar,
  toRecentExploration,
  totalTurns,
  upsertRecent,
  validateFreeTitle,
  validateProjectName,
} from '@/lib/explore-workspace';
import { navigate, useSearch } from '@/lib/router';
import { useNarrow } from '@/lib/use-narrow';
import { cn } from '@/lib/utils';

const EMPTY_SIDEBAR: SidebarProjects = { free: [], courses: [], papers: [] };

const PROJECT_TABS: Array<{ key: ExplorationSource; label: string }> = [
  { key: 'course', label: '课程' },
  { key: 'paper', label: '论文' },
  { key: 'free', label: '自由' },
];

function SourceIcon({ source, className }: { source: ExplorationSource; className?: string }) {
  if (source === 'course') return <BookOpen className={className} aria-hidden />;
  if (source === 'paper') return <FileText className={className} aria-hidden />;
  return <Telescope className={className} aria-hidden />;
}

// ExploreView is the standalone 「探索」 workspace (#309, #310, #311, ADR 0019),
// styled in Scheme C (微轨浮纸): borderless left sidebar on --bg paper that
// collapses into a 56px icon rail on desktop (or slides in as a drawer on
// mobile), paired with a floating rounded --surface canvas on the right.
export function ExploreView({ path }: { path: string }) {
  const route = parseExploreRoute(path);
  const search = useSearch();
  const nodeParam = route.kind === 'exploration' ? parseExploreNodeParam(search) : undefined;
  const narrow = useNarrow();

  const [recent, setRecent] = useState<RecentExploration[]>([]);
  const [recentLoaded, setRecentLoaded] = useState(false);
  const [sidebar, setSidebar] = useState<SidebarProjects>(EMPTY_SIDEBAR);
  const [sidebarLoaded, setSidebarLoaded] = useState(false);

  const [projectTab, setProjectTab] = useState<ExplorationSource>('free');
  const [sidebarQuery, setSidebarQuery] = useState('');
  const [expandedNodes, setExpandedNodes] = useState<Set<string>>(() => new Set());
  const [projectRefreshTick, setProjectRefreshTick] = useState(0);

  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);

  const [detail, setDetail] = useState<ExplorationDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  // Hand-off cache when a free exploration is just created: avoids a redundant
  // GET fetch and hands the live run directly to useRuns.
  const handoffRef = useRef<{ detail: ExplorationDetail; run: DialogueRunSummary } | null>(null);
  const [activeInitialRun, setActiveInitialRun] = useState<DialogueRunSummary | null>(null);

  // Exploration rename / move / delete dialogs
  const [renamingExp, setRenamingExp] = useState<{ id: number; title: string } | null>(null);
  const [renameExpDraft, setRenameExpDraft] = useState('');
  const [renameExpError, setRenameExpError] = useState('');
  const [renameExpBusy, setRenameExpBusy] = useState(false);
  const [movingExp, setMovingExp] = useState<{ id: number; title: string; projectId: number } | null>(null);
  const [moveBusy, setMoveBusy] = useState(false);
  const [deletingExp, setDeletingExp] = useState<{ id: number; title: string; source: ExplorationSource } | null>(null);

  // Free project create / rename / delete dialogs (#310)
  const [projectModal, setProjectModal] = useState<{ mode: 'create' } | { mode: 'rename'; id: number; name: string } | null>(null);
  const [projectDraft, setProjectDraft] = useState('');
  const [projectError, setProjectError] = useState('');
  const [projectBusy, setProjectBusy] = useState(false);
  const [deletingProject, setDeletingProject] = useState<{ id: number; name: string; count: number } | null>(null);

  const bgTasks = useBackgroundTasks();
  const finishedRunsKey = bgTasks.runs
    .filter((r) => r.status !== 'running')
    .map((r) => `${r.id}:${r.status}`)
    .join('|');
  const prevFinishedRunsKey = useRef<string | null>(null);

  const refreshRecent = async () => {
    try {
      const items = await getRecentExplorations();
      setRecent(items);
    } catch {
      // keep existing sidebar state on transient error
    } finally {
      setRecentLoaded(true);
    }
  };

  const refreshSidebar = async () => {
    try {
      const tree = await getExplorationSidebar();
      setSidebar(tree);
    } catch {
      // keep existing sidebar tree on transient error
    } finally {
      setSidebarLoaded(true);
    }
  };

  const refreshAllLists = () => {
    void refreshRecent();
    void refreshSidebar();
    setProjectRefreshTick((n) => n + 1);
  };

  useEffect(() => {
    void refreshRecent();
    void refreshSidebar();
  }, []);

  // Re-sync 「最近探索」 and project trees whenever any background run settles.
  useEffect(() => {
    if (!bgTasks.initialized) return;
    if (prevFinishedRunsKey.current == null) {
      prevFinishedRunsKey.current = finishedRunsKey;
      return;
    }
    if (prevFinishedRunsKey.current !== finishedRunsKey) {
      prevFinishedRunsKey.current = finishedRunsKey;
      void refreshRecent();
      void refreshSidebar();
    }
  }, [bgTasks.initialized, finishedRunsKey]);

  // Sync sidebar project tab when opening a project homepage directly.
  const routeProjectKind = route.kind === 'project' ? route.projectKind : null;
  useEffect(() => {
    if (routeProjectKind) setProjectTab(routeProjectKind);
  }, [routeProjectKind]);

  // Close mobile drawer on route change or Escape.
  useEffect(() => {
    setDrawerOpen(false);
  }, [path]);

  useEffect(() => {
    if (!drawerOpen) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setDrawerOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [drawerOpen]);

  // Load selected exploration when route is /explore/e/:id.
  const activeId = route.kind === 'exploration' ? route.id : null;
  useEffect(() => {
    if (activeId == null) {
      setDetail(null);
      setDetailError(null);
      setDetailLoading(false);
      setActiveInitialRun(null);
      return undefined;
    }
    if (handoffRef.current && handoffRef.current.detail.id === activeId) {
      const { detail: seeded, run } = handoffRef.current;
      handoffRef.current = null;
      setDetail(seeded);
      setActiveInitialRun(run);
      setDetailError(null);
      setDetailLoading(false);
      return undefined;
    }
    let alive = true;
    setDetail(null);
    setActiveInitialRun(null);
    setDetailError(null);
    setDetailLoading(true);
    getExploration(activeId)
      .then((d) => {
        if (!alive) return;
        setDetail(d);
        setDetailLoading(false);
      })
      .catch((ex: unknown) => {
        if (!alive) return;
        setDetail(null);
        setDetailLoading(false);
        setDetailError(ex instanceof ApiError ? ex.message : '探索加载失败，请稍后再试。');
      });
    return () => { alive = false; };
  }, [activeId]);

  const toggleNode = (key: string) => {
    setExpandedNodes((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const handleCreatedFree = (created: ExplorationDetail, run: DialogueRunSummary) => {
    handoffRef.current = { detail: created, run };
    setRecent((cur) => upsertRecent(cur, toRecentExploration(created), { bump: true }));
    void refreshSidebar();
    notifyBackgroundRunActivity();
    navigate(exploreHref({ kind: 'exploration', id: created.id }));
  };

  const handleDetailChange = (next: ExplorationDetail) => {
    setDetail((prev) => {
      const grew = prev != null && prev.id === next.id && totalTurns(next) > totalTurns(prev);
      setRecent((cur) => upsertRecent(cur, toRecentExploration(next), { bump: grew }));
      if (grew) void refreshSidebar();
      return next;
    });
  };

  const handlePreviewOpenChange = (open: boolean) => {
    if (open && shouldAutoCollapseSidebar(window.innerWidth)) {
      setSidebarCollapsed(true);
    }
  };

  // ---- Exploration rename / move / delete ----

  const openRenameExp = (target: { id: number; title: string }) => {
    setRenamingExp(target);
    setRenameExpDraft(target.title);
    setRenameExpError('');
  };

  const submitRenameExp = async (e: FormEvent) => {
    e.preventDefault();
    if (!renamingExp || renameExpBusy) return;
    const check = validateFreeTitle(renameExpDraft);
    if (!check.ok) {
      setRenameExpError(check.message);
      return;
    }
    setRenameExpBusy(true);
    try {
      const updated = await renameExploration(renamingExp.id, check.title);
      setDetail((cur) => (cur?.id === updated.id ? { ...cur, title: updated.title } : cur));
      setRecent((cur) => upsertRecent(cur, toRecentExploration(updated), { bump: false }));
      setRenamingExp(null);
      refreshAllLists();
      toast.success('已重命名');
    } catch (ex) {
      setRenameExpError(ex instanceof ApiError ? ex.message : '重命名失败，请稍后再试');
    } finally {
      setRenameExpBusy(false);
    }
  };

  const submitMoveExp = async (targetProjectId: number) => {
    if (!movingExp || moveBusy) return;
    if (movingExp.projectId === targetProjectId) {
      setMovingExp(null);
      return;
    }
    setMoveBusy(true);
    try {
      const updated = await moveExploration(movingExp.id, targetProjectId);
      setDetail((cur) => (cur?.id === updated.id ? { ...cur, projectId: updated.projectId, projectName: updated.projectName } : cur));
      setRecent((cur) => upsertRecent(cur, toRecentExploration(updated), { bump: false }));
      setMovingExp(null);
      refreshAllLists();
      toast.success(`已移至「${updated.projectName || '默认'}」`);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '移动失败，请稍后再试');
    } finally {
      setMoveBusy(false);
    }
  };

  const confirmDeleteExp = async () => {
    if (!deletingExp) return;
    const targetId = deletingExp.id;
    try {
      await dropExploration(targetId);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败，请稍后再试');
      return;
    }
    setDeletingExp(null);
    setRecent((cur) => removeRecent(cur, targetId));
    if (activeId === targetId) {
      setDetail(null);
      navigate('/explore', { replace: true });
    }
    toast.success('已删除探索');
    refreshAllLists();
  };

  const handleMobileDeleted = (deletedId: number) => {
    setRecent((cur) => removeRecent(cur, deletedId));
    setDetail(null);
    navigate('/explore', { replace: true });
    refreshAllLists();
  };

  // ---- Free project create / rename / delete (#310) ----

  const openCreateProject = () => {
    setProjectTab('free');
    setProjectModal({ mode: 'create' });
    setProjectDraft('');
    setProjectError('');
  };

  const openRenameProject = (project: { id: number; name: string }) => {
    setProjectModal({ mode: 'rename', id: project.id, name: project.name });
    setProjectDraft(project.name);
    setProjectError('');
  };

  const submitProjectModal = async (e: FormEvent) => {
    e.preventDefault();
    if (!projectModal || projectBusy) return;
    const check = validateProjectName(projectDraft);
    if (!check.ok) {
      setProjectError(check.message);
      return;
    }
    setProjectBusy(true);
    try {
      if (projectModal.mode === 'create') {
        const created = await createExplorationProject(check.name);
        setProjectModal(null);
        refreshAllLists();
        toast.success(`已创建项目「${created.name}」`);
        navigate(exploreHref({ kind: 'project', projectKind: 'free', id: created.id }));
      } else {
        const updated = await renameExplorationProject(projectModal.id, check.name);
        setDetail((cur) => (cur && cur.projectId === updated.id ? { ...cur, projectName: updated.name } : cur));
        setProjectModal(null);
        refreshAllLists();
        toast.success('已重命名项目');
      }
    } catch (ex) {
      setProjectError(ex instanceof ApiError ? ex.message : '保存失败，请稍后再试');
    } finally {
      setProjectBusy(false);
    }
  };

  const confirmDeleteProject = async () => {
    if (!deletingProject) return;
    const target = deletingProject;
    try {
      const res = await deleteExplorationProject(target.id);
      setDeletingProject(null);
      setDetail((cur) => (cur && cur.projectId === target.id ? { ...cur, projectId: res.defaultProjectId, projectName: '默认' } : cur));
      if (route.kind === 'project' && route.projectKind === 'free' && route.id === target.id) {
        navigate(exploreHref({ kind: 'project', projectKind: 'free', id: res.defaultProjectId }), { replace: true });
      }
      refreshAllLists();
      toast.success(
        res.moved > 0
          ? `已删除项目「${target.name}」，${res.moved} 条自由探索已移回「默认」`
          : `已删除项目「${target.name}」`,
      );
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除项目失败，请稍后再试');
    }
  };

  // Filtered project trees for Level-1 「搜索项目」 box
  const searchingSidebar = sidebarQuery.trim().length > 0;
  const filteredFree = useMemo(() => filterFreeProjects(sidebar.free, sidebarQuery), [sidebar.free, sidebarQuery]);
  const filteredCourses = useMemo(() => filterCourseProjects(sidebar.courses, sidebarQuery), [sidebar.courses, sidebarQuery]);
  const filteredPapers = useMemo(() => filterPaperProjects(sidebar.papers, sidebarQuery), [sidebar.papers, sidebarQuery]);

  const activeDetail = activeId != null && detail != null && detail.id === activeId ? detail : null;
  const activeProjectTitle = useMemo(() => {
    if (route.kind !== 'project') return '';
    if (route.projectKind === 'free') return sidebar.free.find((p) => p.id === route.id)?.name || '项目';
    if (route.projectKind === 'course') return sidebar.courses.find((c) => c.courseId === route.id)?.title || '课程探索';
    return sidebar.papers.find((p) => p.paperId === route.id)?.title || '论文探索';
  }, [route, sidebar]);

  const mobileTitle = route.kind === 'library'
    ? '资源库'
    : route.kind === 'project'
      ? activeProjectTitle
      : route.kind === 'exploration'
        ? activeDetail?.title || '探索'
        : '新探索';

  const originLink = activeDetail ? originLinkFor(activeDetail) : null;

  return (
    <div className={cn('exp-ws', !narrow && sidebarCollapsed && 'side-collapsed', narrow && drawerOpen && 'mobile-drawer-open')}>
      {narrow ? (
        <header className="exp-mobile-head">
          <button
            type="button"
            className="exp-mobile-btn"
            aria-label="打开探索侧栏"
            aria-expanded={drawerOpen}
            onClick={() => setDrawerOpen(true)}
          >
            <Menu aria-hidden />
          </button>
          <span className="exp-mobile-title">{mobileTitle}</span>
          <BackgroundTasksButton path={path} />
          <button
            type="button"
            className="exp-mobile-btn"
            aria-label="新探索"
            title="新探索"
            onClick={() => navigate('/explore')}
          >
            <Plus aria-hidden />
          </button>
        </header>
      ) : null}

      <div className="exp-ws-body">
        {narrow ? (
          <div className="exp-side-backdrop" onClick={() => setDrawerOpen(false)} aria-hidden />
        ) : null}

        <aside className="exp-side" aria-label="探索导航">
          {/* Desktop collapsed 56px Icon Rail (Scheme C) */}
          <div className="exp-rail" aria-hidden={!sidebarCollapsed || narrow}>
            <button
              type="button"
              className="exp-rail-btn"
              aria-label="展开侧栏"
              title="展开侧栏"
              onClick={() => setSidebarCollapsed(false)}
            >
              <PanelLeftOpen aria-hidden />
            </button>
            <button
              type="button"
              className={cn('exp-rail-btn primary', route.kind === 'new' && 'on')}
              aria-label="新探索"
              title="新探索"
              onClick={() => navigate('/explore')}
            >
              <Plus aria-hidden />
            </button>
            <button
              type="button"
              className={cn('exp-rail-btn', route.kind === 'library' && 'on')}
              aria-label="资源库"
              title="资源库"
              onClick={() => navigate('/explore/library')}
            >
              <FolderOpen aria-hidden />
            </button>
            {recent.length > 0 ? <div className="exp-rail-divider" /> : null}
            {recent.map((item) => (
              <button
                key={item.id}
                type="button"
                className={cn('exp-rail-dot', `src-${item.source}`, activeId === item.id && 'active')}
                aria-label={item.title}
                title={item.title}
                onClick={() => navigate(exploreHref({ kind: 'exploration', id: item.id }))}
              >
                <SourceIcon source={item.source} />
              </button>
            ))}
          </div>

          {/* Expanded sidebar (Desktop 262px on --bg paper / Mobile drawer) */}
          <div className="exp-side-expanded">
            <div className="exp-side-top">
              <div className="exp-side-top-row">
                <button
                  type="button"
                  className={cn('exp-side-new', route.kind === 'new' && 'active')}
                  onClick={() => navigate('/explore')}
                >
                  <Plus aria-hidden />
                  <span>新探索</span>
                </button>
                <button
                  type="button"
                  className="exp-side-collapse"
                  aria-label={narrow ? '关闭侧栏' : '收起侧栏'}
                  title={narrow ? '关闭侧栏' : '收起侧栏'}
                  onClick={() => (narrow ? setDrawerOpen(false) : setSidebarCollapsed(true))}
                >
                  {narrow ? <X aria-hidden /> : <PanelLeftClose aria-hidden />}
                </button>
              </div>
              <button
                type="button"
                className={cn('exp-side-nav', route.kind === 'library' && 'active')}
                onClick={() => navigate('/explore/library')}
              >
                <FolderOpen aria-hidden />
                <span>资源库</span>
              </button>
            </div>

            <div className="exp-side-scroll">
              {/* Fixed Top-5 Recent Explorations (#309) */}
              <section aria-label="最近探索">
                <div className="exp-side-sec-head">
                  <span>最近探索</span>
                  <span className="exp-side-sec-count">{recent.length}/{RECENT_EXPLORATIONS_LIMIT}</span>
                </div>
                {recent.length > 0 ? (
                  <div className="exp-recent-list">
                    {recent.map((item) => {
                      const isCurrent = activeId === item.id;
                      const subtitle = recentSubtitle(item);
                      return (
                        <div
                          key={item.id}
                          className={cn('exp-recent-item', `src-${item.source}`, isCurrent && 'active')}
                        >
                          <button
                            type="button"
                            className="exp-recent-main"
                            aria-current={isCurrent ? 'page' : undefined}
                            onClick={() => navigate(exploreHref({ kind: 'exploration', id: item.id }))}
                          >
                            <SourceIcon source={item.source} className="exp-recent-ico" />
                            <span className="exp-recent-text">
                              <span className="exp-recent-title" title={item.title}>{item.title}</span>
                              <span className="exp-recent-sub">{subtitle}</span>
                            </span>
                          </button>
                          {item.source === 'free' ? (
                            <span className="exp-recent-actions">
                              <button
                                type="button"
                                className="exp-recent-act"
                                aria-label={`重命名「${item.title}」`}
                                title="重命名"
                                onClick={(e) => { e.stopPropagation(); openRenameExp({ id: item.id, title: item.title }); }}
                              >
                                <Pencil aria-hidden />
                              </button>
                              <button
                                type="button"
                                className="exp-recent-act"
                                aria-label={`移动「${item.title}」`}
                                title="移动到项目"
                                onClick={(e) => { e.stopPropagation(); setMovingExp({ id: item.id, title: item.title, projectId: item.projectId ?? 0 }); }}
                              >
                                <FolderInput aria-hidden />
                              </button>
                              <button
                                type="button"
                                className="exp-recent-act del"
                                aria-label={`删除「${item.title}」`}
                                title="删除"
                                onClick={(e) => { e.stopPropagation(); setDeletingExp({ id: item.id, title: item.title, source: item.source }); }}
                              >
                                <Trash2 aria-hidden />
                              </button>
                            </span>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                ) : recentLoaded ? (
                  <p className="exp-recent-empty">还没有探索记录，从右侧提问开始吧。</p>
                ) : null}
              </section>

              {/* Projects Section: 课程 / 论文 / 自由 + Level-1 Search (#310) */}
              <section className="exp-proj-sec" aria-label="探索项目">
                <div className="exp-side-sec-head">
                  <span>项目</span>
                  <button
                    type="button"
                    className="exp-side-add-proj"
                    aria-label="新建探索项目"
                    title="新建自由探索项目"
                    onClick={openCreateProject}
                  >
                    <FolderPlus aria-hidden />
                    <span>新建</span>
                  </button>
                </div>

                <label className="exp-side-search">
                  <Search aria-hidden />
                  <input
                    type="search"
                    value={sidebarQuery}
                    placeholder="搜索项目…"
                    aria-label="搜索项目"
                    onChange={(e) => setSidebarQuery(e.target.value)}
                  />
                  {sidebarQuery ? (
                    <button type="button" className="exp-search-clear" aria-label="清空项目搜索" onClick={() => setSidebarQuery('')}>
                      <X aria-hidden />
                    </button>
                  ) : null}
                </label>

                <div className="exp-proj-tabs" role="tablist" aria-label="项目分类">
                  {PROJECT_TABS.map((t) => (
                    <button
                      key={t.key}
                      type="button"
                      role="tab"
                      aria-selected={projectTab === t.key}
                      className={cn('exp-proj-tab', projectTab === t.key && 'on')}
                      onClick={() => setProjectTab(t.key)}
                    >
                      {t.label}
                    </button>
                  ))}
                </div>

                <div className="exp-proj-tree">
                  {projectTab === 'free' ? (
                    filteredFree.length > 0 ? (
                      filteredFree.map((proj) => {
                        const key = `free:${proj.id}`;
                        const expanded = searchingSidebar || expandedNodes.has(key);
                        const isProjActive = route.kind === 'project' && route.projectKind === 'free' && route.id === proj.id;
                        return (
                          <div key={proj.id} className="exp-ptree-group">
                            <div className={cn('exp-ptree-row', isProjActive && 'active')}>
                              <button
                                type="button"
                                className="exp-ptree-chev"
                                aria-label={expanded ? `收起「${proj.name}」` : `展开「${proj.name}」`}
                                aria-expanded={expanded}
                                onClick={() => toggleNode(key)}
                              >
                                {expanded ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
                              </button>
                              <button
                                type="button"
                                className="exp-ptree-label"
                                aria-current={isProjActive ? 'page' : undefined}
                                onClick={() => navigate(exploreHref({ kind: 'project', projectKind: 'free', id: proj.id }))}
                              >
                                <Folder className="exp-ptree-ico src-free" aria-hidden />
                                <span className="exp-ptree-name" title={proj.name}>{proj.name}</span>
                                <span className="exp-ptree-count">{proj.count}</span>
                              </button>
                              {!proj.isDefault ? (
                                <span className="exp-ptree-acts">
                                  <button
                                    type="button"
                                    className="exp-recent-act"
                                    aria-label={`重命名项目「${proj.name}」`}
                                    title="重命名项目"
                                    onClick={() => openRenameProject({ id: proj.id, name: proj.name })}
                                  >
                                    <Pencil aria-hidden />
                                  </button>
                                  <button
                                    type="button"
                                    className="exp-recent-act del"
                                    aria-label={`删除项目「${proj.name}」`}
                                    title="删除项目"
                                    onClick={() => setDeletingProject({ id: proj.id, name: proj.name, count: proj.count })}
                                  >
                                    <Trash2 aria-hidden />
                                  </button>
                                </span>
                              ) : null}
                            </div>
                            {expanded ? (
                              <div className="exp-ptree-children">
                                {proj.explorations.length > 0 ? (
                                  proj.explorations.map((exp) => (
                                    <div key={exp.id} className={cn('exp-ptree-leaf', activeId === exp.id && 'active')}>
                                      <button
                                        type="button"
                                        className="exp-ptree-leaf-btn"
                                        title={exp.title}
                                        onClick={() => navigate(exploreHref({ kind: 'exploration', id: exp.id }))}
                                      >
                                        <Telescope className="exp-ptree-leaf-ico src-free" aria-hidden />
                                        <span>{exp.title}</span>
                                      </button>
                                      <span className="exp-ptree-acts">
                                        <button
                                          type="button"
                                          className="exp-recent-act"
                                          aria-label={`重命名「${exp.title}」`}
                                          title="重命名"
                                          onClick={() => openRenameExp({ id: exp.id, title: exp.title })}
                                        >
                                          <Pencil aria-hidden />
                                        </button>
                                        <button
                                          type="button"
                                          className="exp-recent-act"
                                          aria-label={`移动「${exp.title}」`}
                                          title="移动到项目"
                                          onClick={() => setMovingExp({ id: exp.id, title: exp.title, projectId: proj.id })}
                                        >
                                          <FolderInput aria-hidden />
                                        </button>
                                        <button
                                          type="button"
                                          className="exp-recent-act del"
                                          aria-label={`删除「${exp.title}」`}
                                          title="删除"
                                          onClick={() => setDeletingExp({ id: exp.id, title: exp.title, source: 'free' })}
                                        >
                                          <Trash2 aria-hidden />
                                        </button>
                                      </span>
                                    </div>
                                  ))
                                ) : (
                                  <p className="exp-ptree-empty">暂无探索</p>
                                )}
                              </div>
                            ) : null}
                          </div>
                        );
                      })
                    ) : sidebarLoaded ? (
                      <p className="exp-recent-empty">{searchingSidebar ? '没有匹配的自由项目。' : '还没有自由项目。'}</p>
                    ) : null
                  ) : projectTab === 'course' ? (
                    filteredCourses.length > 0 ? (
                      filteredCourses.map((c) => {
                        const cKey = `course:${c.courseId}`;
                        const cExpanded = searchingSidebar || expandedNodes.has(cKey);
                        const isCourseActive = route.kind === 'project' && route.projectKind === 'course' && route.id === c.courseId;
                        return (
                          <div key={c.courseId} className="exp-ptree-group">
                            <div className={cn('exp-ptree-row', isCourseActive && 'active')}>
                              <button
                                type="button"
                                className="exp-ptree-chev"
                                aria-label={cExpanded ? `收起「${c.title}」` : `展开「${c.title}」`}
                                aria-expanded={cExpanded}
                                onClick={() => toggleNode(cKey)}
                              >
                                {cExpanded ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
                              </button>
                              <button
                                type="button"
                                className="exp-ptree-label"
                                aria-current={isCourseActive ? 'page' : undefined}
                                onClick={() => navigate(exploreHref({ kind: 'project', projectKind: 'course', id: c.courseId }))}
                              >
                                <BookOpen className="exp-ptree-ico src-course" aria-hidden />
                                <span className="exp-ptree-name" title={c.title}>{c.title}</span>
                                <span className="exp-ptree-count">{c.count}</span>
                              </button>
                            </div>
                            {cExpanded ? (
                              <div className="exp-ptree-children">
                                {c.lessons.map((l) => {
                                  const lKey = `lesson:${c.courseId}:${l.lessonKey}`;
                                  const lExpanded = searchingSidebar || expandedNodes.has(lKey);
                                  return (
                                    <div key={lKey} className="exp-ptree-lesson">
                                      <button
                                        type="button"
                                        className="exp-ptree-lesson-btn"
                                        aria-expanded={lExpanded}
                                        onClick={() => toggleNode(lKey)}
                                      >
                                        {lExpanded ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
                                        <span className="exp-ptree-name" title={l.title}>{l.title}</span>
                                        <span className="exp-ptree-count">{l.explorations.length}</span>
                                      </button>
                                      {lExpanded ? (
                                        <div className="exp-ptree-children nested">
                                          {l.explorations.map((exp) => (
                                            <div key={exp.id} className={cn('exp-ptree-leaf', activeId === exp.id && 'active')}>
                                              <button
                                                type="button"
                                                className="exp-ptree-leaf-btn"
                                                title={exp.title}
                                                onClick={() => navigate(exploreHref({ kind: 'exploration', id: exp.id }))}
                                              >
                                                <Telescope className="exp-ptree-leaf-ico src-course" aria-hidden />
                                                <span>{exp.title}</span>
                                              </button>
                                            </div>
                                          ))}
                                        </div>
                                      ) : null}
                                    </div>
                                  );
                                })}
                              </div>
                            ) : null}
                          </div>
                        );
                      })
                    ) : sidebarLoaded ? (
                      <p className="exp-recent-empty">{searchingSidebar ? '没有匹配的课程探索。' : '还没有课程探索，可在课程阅读页划词固定。'}</p>
                    ) : null
                  ) : filteredPapers.length > 0 ? (
                    filteredPapers.map((p) => {
                      const pKey = `paper:${p.paperId}`;
                      const pExpanded = searchingSidebar || expandedNodes.has(pKey);
                      const isPaperActive = route.kind === 'project' && route.projectKind === 'paper' && route.id === p.paperId;
                      return (
                        <div key={p.paperId} className="exp-ptree-group">
                          <div className={cn('exp-ptree-row', isPaperActive && 'active')}>
                            <button
                              type="button"
                              className="exp-ptree-chev"
                              aria-label={pExpanded ? `收起「${p.title}」` : `展开「${p.title}」`}
                              aria-expanded={pExpanded}
                              onClick={() => toggleNode(pKey)}
                            >
                              {pExpanded ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
                            </button>
                            <button
                              type="button"
                              className="exp-ptree-label"
                              aria-current={isPaperActive ? 'page' : undefined}
                              onClick={() => navigate(exploreHref({ kind: 'project', projectKind: 'paper', id: p.paperId }))}
                            >
                              <FileText className="exp-ptree-ico src-paper" aria-hidden />
                              <span className="exp-ptree-name" title={p.title}>{p.title}</span>
                              <span className="exp-ptree-count">{p.count}</span>
                            </button>
                          </div>
                          {pExpanded ? (
                            <div className="exp-ptree-children">
                              {p.explorations.map((exp) => (
                                <div key={exp.id} className={cn('exp-ptree-leaf', activeId === exp.id && 'active')}>
                                  <button
                                    type="button"
                                    className="exp-ptree-leaf-btn"
                                    title={exp.title}
                                    onClick={() => navigate(exploreHref({ kind: 'exploration', id: exp.id }))}
                                  >
                                    <Telescope className="exp-ptree-leaf-ico src-paper" aria-hidden />
                                    <span>{exp.title}</span>
                                  </button>
                                </div>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      );
                    })
                  ) : sidebarLoaded ? (
                    <p className="exp-recent-empty">{searchingSidebar ? '没有匹配的论文探索。' : '还没有论文探索，可在论文阅读页划词固定。'}</p>
                  ) : null}
                </div>
              </section>
            </div>
          </div>
        </aside>

        {/* Right Floating Paper Canvas (Scheme C) */}
        <section className="exp-canvas" aria-label="探索工作区">
          {route.kind === 'new' ? (
            <BlankExploreLanding onCreated={handleCreatedFree} />
          ) : route.kind === 'library' ? (
            <ExploreLibraryView onPreviewOpenChange={handlePreviewOpenChange} />
          ) : route.kind === 'project' ? (
            <ExploreProjectView
              kind={route.projectKind}
              projectId={route.id}
              refreshTick={projectRefreshTick}
              onCreated={handleCreatedFree}
              onRenameProject={openRenameProject}
              onDeleteProject={setDeletingProject}
              onRenameExploration={openRenameExp}
              onMoveExploration={setMovingExp}
              onDeleteExploration={setDeletingExp}
            />
          ) : detailError ? (
            <div className="exp-canvas-state">
              <p className="exp-canvas-error">{detailError}</p>
              <Button onClick={() => navigate('/explore')}>开始新探索</Button>
            </div>
          ) : detailLoading || !activeDetail ? (
            <div className="exp-canvas-state">
              <Loader2 className="spin" aria-hidden />
              <span>正在加载探索…</span>
            </div>
          ) : narrow ? (
            <EmbeddedExplorationPage
              detail={activeDetail}
              initialNodeId={nodeParam}
              initialRun={activeInitialRun}
              originLink={originLink}
              onDetail={handleDetailChange}
              onRename={() => openRenameExp({ id: activeDetail.id, title: activeDetail.title })}
              onMove={() => setMovingExp({ id: activeDetail.id, title: activeDetail.title, projectId: activeDetail.projectId ?? 0 })}
              onDeleted={handleMobileDeleted}
            />
          ) : (
            <ExplorationDialogue
              detail={activeDetail}
              initialNodeId={nodeParam}
              initialRun={activeInitialRun}
              embedded
              originLink={originLink}
              onDetail={handleDetailChange}
              onPreviewOpenChange={handlePreviewOpenChange}
              onRename={() => openRenameExp({ id: activeDetail.id, title: activeDetail.title })}
              onMove={() => setMovingExp({ id: activeDetail.id, title: activeDetail.title, projectId: activeDetail.projectId ?? 0 })}
              onDelete={() => setDeletingExp({ id: activeDetail.id, title: activeDetail.title, source: activeDetail.source ?? 'free' })}
            />
          )}
        </section>
      </div>

      {/* Rename Free Exploration Dialog */}
      <Dialog
        open={renamingExp != null}
        onOpenChange={(open) => { if (!open && !renameExpBusy) setRenamingExp(null); }}
        title="重命名自由探索"
      >
        <form className="exp-rename-form" onSubmit={(e) => void submitRenameExp(e)}>
          <label className="exp-rename-label" htmlFor="exp-rename-input">探索标题</label>
          <input
            id="exp-rename-input"
            type="text"
            className="input"
            value={renameExpDraft}
            maxLength={MAX_FREE_TITLE_LENGTH}
            autoFocus
            onChange={(e) => { setRenameExpDraft(e.target.value); setRenameExpError(''); }}
          />
          {renameExpError ? <p className="exp-rename-err" role="alert">{renameExpError}</p> : null}
          <div className="head-actions">
            <Button type="button" onClick={() => setRenamingExp(null)} disabled={renameExpBusy}>取消</Button>
            <Button type="submit" variant="default" disabled={renameExpBusy}>保存</Button>
          </div>
        </form>
      </Dialog>

      {/* Move Free Exploration Dialog (#310) */}
      <Dialog
        open={movingExp != null}
        onOpenChange={(open) => { if (!open && !moveBusy) setMovingExp(null); }}
        title="移动到自由探索项目"
      >
        {movingExp ? (
          <div className="exp-move-body">
            <p className="exp-move-sub">选择「{movingExp.title}」的目标探索项目：</p>
            <div className="exp-move-list">
              {sidebar.free.map((p) => {
                const current = p.id === movingExp.projectId;
                return (
                  <button
                    key={p.id}
                    type="button"
                    className={cn('exp-move-item', current && 'current')}
                    disabled={moveBusy}
                    onClick={() => void submitMoveExp(p.id)}
                  >
                    <Folder aria-hidden />
                    <span>{p.name}</span>
                    {p.isDefault ? <small>内置默认</small> : null}
                    {current ? <Check className="exp-move-check" aria-hidden /> : null}
                  </button>
                );
              })}
            </div>
            <div className="head-actions">
              <Button type="button" onClick={() => setMovingExp(null)} disabled={moveBusy}>取消</Button>
            </div>
          </div>
        ) : null}
      </Dialog>

      {/* Create / Rename Free Project Dialog (#310) */}
      <Dialog
        open={projectModal != null}
        onOpenChange={(open) => { if (!open && !projectBusy) setProjectModal(null); }}
        title={projectModal?.mode === 'rename' ? '重命名探索项目' : '新建自由探索项目'}
      >
        <form className="exp-rename-form" onSubmit={(e) => void submitProjectModal(e)}>
          <label className="exp-rename-label" htmlFor="exp-project-input">项目名称</label>
          <input
            id="exp-project-input"
            type="text"
            className="input"
            placeholder="例如：系统架构调研、论文灵感"
            value={projectDraft}
            maxLength={MAX_PROJECT_NAME_LENGTH}
            autoFocus
            onChange={(e) => { setProjectDraft(e.target.value); setProjectError(''); }}
          />
          {projectError ? <p className="exp-rename-err" role="alert">{projectError}</p> : null}
          <div className="head-actions">
            <Button type="button" onClick={() => setProjectModal(null)} disabled={projectBusy}>取消</Button>
            <Button type="submit" variant="default" disabled={projectBusy}>
              {projectModal?.mode === 'rename' ? '保存' : '创建'}
            </Button>
          </div>
        </form>
      </Dialog>

      {/* Delete Custom Project Confirm (#310) */}
      <Confirm
        open={deletingProject != null}
        title={deletingProject ? `删除探索项目「${deletingProject.name}」？` : ''}
        confirm="删除项目"
        onConfirm={confirmDeleteProject}
        onClose={() => setDeletingProject(null)}
      >
        {deletingProject && deletingProject.count > 0
          ? `该项目下的 ${deletingProject.count} 条自由探索将自动移回「默认」项目，不会删除任何探索对话。`
          : '删除后不可恢复（不会影响其他探索项目）。'}
      </Confirm>

      {/* Delete Exploration Confirm */}
      <Confirm
        open={deletingExp != null}
        title={deletingExp ? `删除「${deletingExp.title}」？` : ''}
        confirm="删除"
        onConfirm={confirmDeleteExp}
        onClose={() => setDeletingExp(null)}
      >
        整个探索对话、探索文件和探索报告都会一起删除，无法恢复。
      </Confirm>
    </div>
  );
}

function BlankExploreLanding({
  onCreated,
}: {
  onCreated: (detail: ExplorationDetail, run: DialogueRunSummary) => void;
}) {
  return (
    <div className="exp-blank">
      <div className="exp-blank-inner">
        <div className="exp-blank-stamp" aria-hidden>
          <Telescope />
        </div>
        <h1 className="exp-blank-title">今天想探索什么问题？</h1>
        <FreeExploreComposer onCreated={onCreated} />
      </div>
    </div>
  );
}
