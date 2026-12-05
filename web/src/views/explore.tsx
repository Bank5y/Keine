import { useEffect, useRef, useState, type FormEvent } from 'react';
import {
  ArrowUp,
  BookOpen,
  FileText,
  FolderOpen,
  Loader2,
  Menu,
  PanelLeftClose,
  PanelLeftOpen,
  Pencil,
  Plus,
  Telescope,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { BackgroundTasksButton } from '@/components/background-tasks-button';
import { Confirm } from '@/components/confirm';
import { DialogueToggles, useDialogueToggles } from '@/components/dialogue-toggles';
import { CreditLine, ExplorationDialogue, Refusal, type Refused } from '@/components/exploration-dialogue';
import { EmbeddedExplorationPage } from '@/components/exploration-page';
import { Button } from '@/components/ui/button';
import { Dialog } from '@/components/ui/dialog';
import { MAX_QUESTION } from '@/lib/analysis';
import { ApiError } from '@/lib/api';
import { parseExploreNodeParam } from '@/lib/background-tasks';
import { notifyBackgroundRunActivity, useBackgroundTasks } from '@/lib/background-tasks-store';
import { startFreeExploration } from '@/lib/dialogue';
import type { DialogueRunSummary } from '@/lib/dialogue-runs';
import {
  dropExploration,
  getExploration,
  getRecentExplorations,
  renameExploration,
  type ExplorationDetail,
  type ExplorationSource,
  type RecentExploration,
} from '@/lib/explorations';
import {
  MAX_FREE_TITLE_LENGTH,
  RECENT_EXPLORATIONS_LIMIT,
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
import { navigate, useSearch } from '@/lib/router';
import { useNarrow } from '@/lib/use-narrow';
import { cn } from '@/lib/utils';

function SourceIcon({ source, className }: { source: ExplorationSource; className?: string }) {
  if (source === 'course') return <BookOpen className={className} aria-hidden />;
  if (source === 'paper') return <FileText className={className} aria-hidden />;
  return <Telescope className={className} aria-hidden />;
}

// ExploreView is the standalone 「探索」 workspace (#309, ADR 0019), styled in
// Scheme C (微轨浮纸): a borderless left sidebar on --bg paper that collapses
// into a 56px icon rail on desktop (or slides in as a drawer on mobile), paired
// with a floating rounded --surface canvas on the right.
export function ExploreView({ path }: { path: string }) {
  const route = parseExploreRoute(path);
  const search = useSearch();
  const nodeParam = route.kind === 'exploration' ? parseExploreNodeParam(search) : undefined;
  const narrow = useNarrow();

  const [recent, setRecent] = useState<RecentExploration[]>([]);
  const [recentLoaded, setRecentLoaded] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);

  const [detail, setDetail] = useState<ExplorationDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  // Hand-off cache when a free exploration is just created on the blank view:
  // avoids a redundant GET fetch and hands the live run directly to useRuns.
  const handoffRef = useRef<{ detail: ExplorationDetail; run: DialogueRunSummary } | null>(null);
  const [activeInitialRun, setActiveInitialRun] = useState<DialogueRunSummary | null>(null);

  // Rename & delete dialog state
  const [renaming, setRenaming] = useState<{ id: number; title: string } | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const [renameError, setRenameError] = useState('');
  const [renameBusy, setRenameBusy] = useState(false);
  const [deleting, setDeleting] = useState<{ id: number; title: string; source: ExplorationSource } | null>(null);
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

  useEffect(() => {
    void refreshRecent();
  }, []);

  // Re-sync 「最近探索」 whenever any background exploration run settles.
  useEffect(() => {
    if (!bgTasks.initialized) return;
    if (prevFinishedRunsKey.current == null) {
      prevFinishedRunsKey.current = finishedRunsKey;
      return;
    }
    if (prevFinishedRunsKey.current !== finishedRunsKey) {
      prevFinishedRunsKey.current = finishedRunsKey;
      void refreshRecent();
    }
  }, [bgTasks.initialized, finishedRunsKey]);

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

  const handleCreatedFree = (created: ExplorationDetail, run: DialogueRunSummary) => {
    handoffRef.current = { detail: created, run };
    setRecent((cur) => upsertRecent(cur, toRecentExploration(created), { bump: true }));
    notifyBackgroundRunActivity();
    navigate(exploreHref({ kind: 'exploration', id: created.id }));
  };

  const handleDetailChange = (next: ExplorationDetail) => {
    setDetail((prev) => {
      const grew = prev != null && prev.id === next.id && totalTurns(next) > totalTurns(prev);
      setRecent((cur) => upsertRecent(cur, toRecentExploration(next), { bump: grew }));
      return next;
    });
  };

  const handlePreviewOpenChange = (open: boolean) => {
    if (open && shouldAutoCollapseSidebar(window.innerWidth)) {
      setSidebarCollapsed(true);
    }
  };

  const openRename = (target: { id: number; title: string }) => {
    setRenaming(target);
    setRenameDraft(target.title);
    setRenameError('');
  };

  const submitRename = async (e: FormEvent) => {
    e.preventDefault();
    if (!renaming || renameBusy) return;
    const check = validateFreeTitle(renameDraft);
    if (!check.ok) {
      setRenameError(check.message);
      return;
    }
    setRenameBusy(true);
    try {
      const updated = await renameExploration(renaming.id, check.title);
      setDetail((cur) => (cur?.id === updated.id ? { ...cur, title: updated.title } : cur));
      setRecent((cur) => upsertRecent(cur, toRecentExploration(updated), { bump: false }));
      setRenaming(null);
      toast.success('已重命名');
    } catch (ex) {
      setRenameError(ex instanceof ApiError ? ex.message : '重命名失败，请稍后再试');
    } finally {
      setRenameBusy(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleting) return;
    const targetId = deleting.id;
    try {
      await dropExploration(targetId);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败，请稍后再试');
      return;
    }
    setDeleting(null);
    setRecent((cur) => removeRecent(cur, targetId));
    if (activeId === targetId) {
      setDetail(null);
      navigate('/explore', { replace: true });
    }
    toast.success('已删除探索');
    void refreshRecent();
  };

  const handleMobileDeleted = (deletedId: number) => {
    setRecent((cur) => removeRecent(cur, deletedId));
    setDetail(null);
    navigate('/explore', { replace: true });
    void refreshRecent();
  };

  const activeDetail = activeId != null && detail != null && detail.id === activeId ? detail : null;
  const mobileTitle = route.kind === 'library'
    ? '资源库'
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
                                onClick={(e) => { e.stopPropagation(); openRename({ id: item.id, title: item.title }); }}
                              >
                                <Pencil aria-hidden />
                              </button>
                              <button
                                type="button"
                                className="exp-recent-act del"
                                aria-label={`删除「${item.title}」`}
                                title="删除"
                                onClick={(e) => { e.stopPropagation(); setDeleting({ id: item.id, title: item.title, source: item.source }); }}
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
            </div>
          </div>
        </aside>

        {/* Right Floating Paper Canvas (Scheme C) */}
        <section className="exp-canvas" aria-label="探索工作区">
          {route.kind === 'new' ? (
            <BlankExploreLanding onCreated={handleCreatedFree} />
          ) : route.kind === 'library' ? (
            <ExploreLibraryPlaceholder />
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
              onRename={() => openRename({ id: activeDetail.id, title: activeDetail.title })}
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
              onRename={() => openRename({ id: activeDetail.id, title: activeDetail.title })}
              onDelete={() => setDeleting({ id: activeDetail.id, title: activeDetail.title, source: activeDetail.source ?? 'free' })}
            />
          )}
        </section>
      </div>

      <Dialog
        open={renaming != null}
        onOpenChange={(open) => { if (!open && !renameBusy) setRenaming(null); }}
        title="重命名自由探索"
      >
        <form className="exp-rename-form" onSubmit={(e) => void submitRename(e)}>
          <label className="exp-rename-label" htmlFor="exp-rename-input">探索标题</label>
          <input
            id="exp-rename-input"
            type="text"
            className="input"
            value={renameDraft}
            maxLength={MAX_FREE_TITLE_LENGTH}
            autoFocus
            onChange={(e) => { setRenameDraft(e.target.value); setRenameError(''); }}
          />
          {renameError ? <p className="exp-rename-err" role="alert">{renameError}</p> : null}
          <div className="head-actions">
            <Button type="button" onClick={() => setRenaming(null)} disabled={renameBusy}>取消</Button>
            <Button type="submit" variant="default" disabled={renameBusy}>保存</Button>
          </div>
        </form>
      </Dialog>

      <Confirm
        open={deleting != null}
        title={deleting ? `删除「${deleting.title}」？` : ''}
        confirm="删除"
        onConfirm={confirmDelete}
        onClose={() => setDeleting(null)}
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
  const [text, setText] = useState('');
  const [starting, setStarting] = useState(false);
  const [refused, setRefused] = useState<Refused | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const abortRef = useRef<AbortController | null>(null);
  const { togglePrefs, updateTogglePrefs, followupCap, effectiveToggles } = useDialogueToggles();

  useEffect(() => () => { abortRef.current?.abort(); }, []);

  // Auto-grow textarea cleanly up to max-height.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 180)}px`;
  }, [text]);

  const trimmed = text.trim();
  const ready = trimmed.length > 0 && !starting;

  const submit = async () => {
    if (!ready) return;
    setStarting(true);
    setRefused(null);
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    const res = await startFreeExploration(
      { text: trimmed, attachments: [] },
      effectiveToggles,
      ac.signal,
    );
    if (ac.signal.aborted) return;
    setStarting(false);
    if (!res.ok) {
      setRefused({ layer: 'new', code: res.code, message: res.message });
      return;
    }
    setText('');
    onCreated(res.exploration, res.run);
  };

  return (
    <div className="exp-blank">
      <div className="exp-blank-inner">
        <div className="exp-blank-stamp" aria-hidden>
          <Telescope />
        </div>
        <h1 className="exp-blank-title">今天想探索什么问题？</h1>
        <div className={cn('exp-blank-composer', starting && 'busy')}>
          <textarea
            ref={textareaRef}
            className="exp-blank-input"
            rows={2}
            value={text}
            maxLength={MAX_QUESTION}
            disabled={starting}
            aria-label="输入探索问题"
            placeholder="输入任何想深入讨论的问题…（Enter 发送，Shift+Enter 换行）"
            onChange={(e) => { setText(e.target.value); if (refused) setRefused(null); }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void submit();
              }
            }}
          />
          <div className="exp-blank-foot">
            <span className="exp-blank-project">归属项目：默认</span>
            <div className="exp-blank-right">
              <DialogueToggles
                prefs={togglePrefs}
                capability={followupCap}
                disabled={starting}
                onChange={updateTogglePrefs}
              />
              <button
                type="button"
                className="dlg-send"
                aria-label={starting ? '正在创建探索' : '开始探索'}
                title={starting ? '正在创建探索' : '开始探索'}
                disabled={!ready}
                onClick={() => void submit()}
              >
                {starting ? <Loader2 className="spin" aria-hidden /> : <ArrowUp aria-hidden />}
              </button>
            </div>
          </div>
        </div>
        {refused ? <div className="exp-blank-refusal"><Refusal refused={refused} /></div> : null}
        <div className="exp-blank-credit">
          <CreditLine searchEnabled={effectiveToggles.webSearch} />
        </div>
      </div>
    </div>
  );
}

function ExploreLibraryPlaceholder() {
  return (
    <div className="exp-blank">
      <div className="exp-blank-inner exp-lib-placeholder">
        <div className="exp-blank-stamp" aria-hidden>
          <FolderOpen />
        </div>
        <h1 className="exp-blank-title">探索资源库</h1>
        <p className="exp-lib-desc">
          这里将集中聚合所有课程、论文与自由探索下的探索文件、探索报告与历史对话检索。
        </p>
        <Button onClick={() => navigate('/explore')}>返回新探索</Button>
      </div>
    </div>
  );
}
