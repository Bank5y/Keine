import { useEffect, useRef, useState, type MouseEvent } from 'react';
import {
  ArrowUp,
  BookOpen,
  ExternalLink,
  FileText,
  Folder,
  FolderInput,
  GitBranch,
  Loader2,
  Pencil,
  Search,
  Telescope,
  Trash2,
  X,
} from 'lucide-react';
import { DialogueToggles, useDialogueToggles } from '@/components/dialogue-toggles';
import { CreditLine, Refusal, type Refused } from '@/components/exploration-dialogue';
import { Button } from '@/components/ui/button';
import { MAX_QUESTION } from '@/lib/analysis';
import { ApiError } from '@/lib/api';
import { startFreeExploration } from '@/lib/dialogue';
import type { DialogueRunSummary } from '@/lib/dialogue-runs';
import {
  getProjectOverview,
  type ExplorationDetail,
  type ExplorationSource,
  type ProjectExplorationItem,
  type ProjectOverview,
} from '@/lib/explorations';
import { exploreHref } from '@/lib/explore-workspace';
import { timeAgo } from '@/lib/notifications';
import { Link, navigate } from '@/lib/router';
import { cn } from '@/lib/utils';

// ExplorationSourceIcon maps an exploration's source category to its shared
// Lucide icon across the sidebar, project pages, and resource library.
export function ExplorationSourceIcon({
  source,
  project = false,
  className,
}: {
  source: ExplorationSource;
  project?: boolean;
  className?: string;
}) {
  if (source === 'course') return <BookOpen className={className} aria-hidden />;
  if (source === 'paper') return <FileText className={className} aria-hidden />;
  return project ? <Folder className={className} aria-hidden /> : <Telescope className={className} aria-hidden />;
}

// FreeExplorationActions renders the inline rename / move / delete button group
// shared by the recent list, free project tree, and free project homepage.
export function FreeExplorationActions({
  title,
  className,
  stopPropagation = false,
  onRename,
  onMove,
  onDelete,
}: {
  title: string;
  className: string;
  stopPropagation?: boolean;
  onRename: () => void;
  onMove: () => void;
  onDelete: () => void;
}) {
  const wrap = (fn: () => void) => (e: MouseEvent<HTMLButtonElement>) => {
    if (stopPropagation) e.stopPropagation();
    fn();
  };
  return (
    <span className={className}>
      <button
        type="button"
        className="exp-recent-act"
        aria-label={`重命名「${title}」`}
        title="重命名"
        onClick={wrap(onRename)}
      >
        <Pencil aria-hidden />
      </button>
      <button
        type="button"
        className="exp-recent-act"
        aria-label={`移动「${title}」`}
        title="移动到项目"
        onClick={wrap(onMove)}
      >
        <FolderInput aria-hidden />
      </button>
      <button
        type="button"
        className="exp-recent-act del"
        aria-label={`删除「${title}」`}
        title="删除"
        onClick={wrap(onDelete)}
      >
        <Trash2 aria-hidden />
      </button>
    </span>
  );
}

// FreeExploreComposer is the Scheme C rounded-18px composer dock shared by the
// centered 「新探索」 landing view and every free project homepage (#309, #310).
export function FreeExploreComposer({
  projectId,
  projectName = '默认',
  placeholder = '输入任何想深入讨论的问题…（Enter 发送，Shift+Enter 换行）',
  compact = false,
  onCreated,
}: {
  projectId?: number;
  projectName?: string;
  placeholder?: string;
  compact?: boolean;
  onCreated: (detail: ExplorationDetail, run: DialogueRunSummary) => void;
}) {
  const [text, setText] = useState('');
  const [starting, setStarting] = useState(false);
  const [refused, setRefused] = useState<Refused | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const abortRef = useRef<AbortController | null>(null);
  const { togglePrefs, updateTogglePrefs, followupCap, effectiveToggles } = useDialogueToggles();

  useEffect(() => () => { abortRef.current?.abort(); }, []);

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
      { ...effectiveToggles, ...(projectId ? { projectId } : {}) },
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
    <div className={cn('exp-composer-wrap', compact && 'compact')}>
      <div className={cn('exp-blank-composer', starting && 'busy')}>
        <textarea
          ref={textareaRef}
          className="exp-blank-input"
          rows={2}
          value={text}
          maxLength={MAX_QUESTION}
          disabled={starting}
          aria-label="输入探索问题"
          placeholder={placeholder}
          onChange={(e) => { setText(e.target.value); if (refused) setRefused(null); }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void submit();
            }
          }}
        />
        <div className="exp-blank-foot">
          <span className="exp-blank-project">归属项目：{projectName}</span>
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
  );
}

// ExploreProjectView renders the right-pane homepage for a free project
// (with direct new-exploration composer & management actions) or a read-only
// course/paper project overview (with origin link & lesson filter), both
// supporting full in-project search across title, quote, and dialogue body (#310).
export function ExploreProjectView({
  kind,
  projectId,
  refreshTick,
  onCreated,
  onRenameProject,
  onDeleteProject,
  onRenameExploration,
  onMoveExploration,
  onDeleteExploration,
}: {
  kind: ExplorationSource;
  projectId: number;
  refreshTick: number;
  onCreated: (detail: ExplorationDetail, run: DialogueRunSummary) => void;
  onRenameProject: (project: { id: number; name: string }) => void;
  onDeleteProject: (project: { id: number; name: string; count: number }) => void;
  onRenameExploration: (target: { id: number; title: string }) => void;
  onMoveExploration: (target: { id: number; title: string; projectId: number }) => void;
  onDeleteExploration: (target: { id: number; title: string; source: ExplorationSource }) => void;
}) {
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [lessonKey, setLessonKey] = useState('');
  const [data, setData] = useState<ProjectOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Reset search & lesson filter whenever switching to a different project.
  useEffect(() => {
    setQuery('');
    setDebouncedQuery('');
    setLessonKey('');
    setData(null);
    setError(null);
    setLoading(true);
  }, [kind, projectId]);

  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(query.trim()), 200);
    return () => window.clearTimeout(t);
  }, [query]);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    setError(null);
    getProjectOverview(kind, projectId, { q: debouncedQuery, lessonKey })
      .then((res) => {
        if (!alive) return;
        setData(res);
        setLoading(false);
      })
      .catch((ex: unknown) => {
        if (!alive) return;
        setLoading(false);
        setError(ex instanceof ApiError ? ex.message : '加载项目失败，请稍后再试。');
      });
    return () => { alive = false; };
  }, [kind, projectId, debouncedQuery, lessonKey, refreshTick]);

  const readyData = data && data.kind === kind && data.id === projectId ? data : null;

  if (error && !readyData) {
    return (
      <div className="exp-canvas-state">
        <p className="exp-canvas-error">{error}</p>
        <Button onClick={() => navigate('/explore')}>返回新探索</Button>
      </div>
    );
  }

  if (!readyData) {
    return (
      <div className="exp-canvas-state">
        <Loader2 className="spin" aria-hidden />
        <span>正在加载项目…</span>
      </div>
    );
  }

  const isFree = readyData.kind === 'free';
  const isCourse = readyData.kind === 'course';
  const originLabel = isCourse ? '前往课程' : '阅读论文';
  const hasFilters = debouncedQuery !== '' || lessonKey !== '';

  return (
    <div className="exp-proj-page">
      <div className="exp-proj-inner">
        <header className="exp-proj-head">
          <div className="exp-proj-title-wrap">
            <span className={cn('exp-proj-stamp', `src-${readyData.kind}`)} aria-hidden>
              <ExplorationSourceIcon source={readyData.kind} project />
            </span>
            <div className="exp-proj-title-col">
              <div className="exp-proj-title-row">
                <h1>{readyData.title}</h1>
                {isFree && readyData.isDefault ? <span className="exp-ws-badge free">内置默认</span> : null}
                {!isFree ? <span className="exp-ws-badge">{isCourse ? '课程探索 · 只读' : '论文探索 · 只读'}</span> : null}
              </div>
              <p className="exp-proj-meta">
                共 {readyData.totalCount} 条探索
                {hasFilters ? ` · 筛选命中 ${readyData.explorations.length} 条` : ''}
              </p>
            </div>
          </div>

          <div className="exp-proj-head-acts">
            {readyData.originHref ? (
              <Link href={readyData.originHref} className="dlg-head-origin">
                <ExternalLink aria-hidden />
                <span>{originLabel}</span>
              </Link>
            ) : null}
            {isFree && !readyData.isDefault ? (
              <>
                <button
                  type="button"
                  className="dlg-head-icon"
                  aria-label="重命名项目"
                  title="重命名项目"
                  onClick={() => onRenameProject({ id: readyData.id, name: readyData.title })}
                >
                  <Pencil aria-hidden />
                </button>
                <button
                  type="button"
                  className="dlg-head-icon del"
                  aria-label="删除项目"
                  title="删除项目"
                  onClick={() => onDeleteProject({ id: readyData.id, name: readyData.title, count: readyData.totalCount })}
                >
                  <Trash2 aria-hidden />
                </button>
              </>
            ) : null}
          </div>
        </header>

        {isFree ? (
          <section className="exp-proj-composer-sec" aria-label="在项目内新建自由探索">
            <FreeExploreComposer
              projectId={readyData.id}
              projectName={readyData.title}
              placeholder={`在「${readyData.title}」中发起新的自由探索…（Enter 发送，Shift+Enter 换行）`}
              compact
              onCreated={onCreated}
            />
          </section>
        ) : null}

        <div className="exp-proj-toolbar">
          <label className="exp-proj-search">
            <Search aria-hidden />
            <input
              type="search"
              value={query}
              placeholder={isFree ? `在「${readyData.title}」内搜索标题或对话正文…` : '按标题、选中原文或对话正文搜索…'}
              aria-label="项目内搜索"
              onChange={(e) => setQuery(e.target.value)}
            />
            {query ? (
              <button type="button" className="exp-search-clear" aria-label="清空搜索" onClick={() => setQuery('')}>
                <X aria-hidden />
              </button>
            ) : null}
          </label>

          {isCourse && readyData.lessons && readyData.lessons.length > 0 ? (
            <select
              className="exp-proj-select"
              aria-label="按讲筛选"
              value={lessonKey}
              onChange={(e) => setLessonKey(e.target.value)}
            >
              <option value="">全部讲（{readyData.totalCount}）</option>
              {readyData.lessons.map((l) => (
                <option key={l.lessonKey} value={l.lessonKey}>
                  {l.title}（{l.count}）
                </option>
              ))}
            </select>
          ) : null}
        </div>

        <div className="exp-proj-list-wrap">
          {loading && readyData.explorations.length === 0 ? (
            <div className="exp-proj-empty">
              <Loader2 className="spin" aria-hidden />
              <span>正在检索…</span>
            </div>
          ) : readyData.explorations.length === 0 ? (
            <div className="exp-proj-empty">
              <p>
                {hasFilters
                  ? '没有找到匹配的探索，换个关键词或清空筛选试试。'
                  : isFree
                    ? '这个项目还没有自由探索，在上方输入框提问即可创建。'
                    : '暂无探索记录。'}
              </p>
              {hasFilters ? (
                <Button onClick={() => { setQuery(''); setLessonKey(''); }}>清空筛选</Button>
              ) : null}
            </div>
          ) : (
            <div className={cn('exp-proj-list', loading && 'loading')}>
              {readyData.explorations.map((item) => (
                <ProjectExplorationCard
                  key={item.id}
                  item={item}
                  isFree={isFree}
                  onRename={() => onRenameExploration({ id: item.id, title: item.title })}
                  onMove={() => onMoveExploration({ id: item.id, title: item.title, projectId: item.projectId ?? readyData.id })}
                  onDelete={() => onDeleteExploration({ id: item.id, title: item.title, source: item.source })}
                />
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function ProjectExplorationCard({
  item,
  isFree,
  onRename,
  onMove,
  onDelete,
}: {
  item: ProjectExplorationItem;
  isFree: boolean;
  onRename: () => void;
  onMove: () => void;
  onDelete: () => void;
}) {
  const excerpt = item.matchExcerpt || item.summary;
  return (
    <article className="exp-proj-card">
      <button
        type="button"
        className="exp-proj-card-main"
        onClick={() => navigate(exploreHref({ kind: 'exploration', id: item.id }))}
      >
        <div className="exp-proj-card-top">
          <span className={cn('exp-proj-card-ico', `src-${item.source}`)} aria-hidden>
            <ExplorationSourceIcon source={item.source} />
          </span>
          <h3 className="exp-proj-card-title">{item.title}</h3>
          {item.lessonTitle ? <span className="exp-proj-card-lesson">{item.lessonTitle}</span> : null}
        </div>
        {excerpt ? (
          <p className={cn('exp-proj-card-summary', item.matchExcerpt && 'is-hit')}>
            {excerpt}
          </p>
        ) : null}
        <div className="exp-proj-card-foot">
          <span title="节点数（不含主节点）"><GitBranch aria-hidden />节点 {item.nodes} · {item.turns} 轮</span>
          <time dateTime={item.activeAt}>{timeAgo(item.activeAt)}</time>
        </div>
      </button>
      {isFree ? (
        <FreeExplorationActions
          title={item.title}
          className="exp-proj-card-acts"
          onRename={onRename}
          onMove={onMove}
          onDelete={onDelete}
        />
      ) : null}
    </article>
  );
}
