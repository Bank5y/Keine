import { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Code2,
  Copy,
  Download,
  ExternalLink,
  Eye,
  FileCode2,
  FolderOpen,
  HardDrive,
  History,
  Image as ImageIcon,
  Loader2,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { toast } from 'sonner';
import { Confirm } from '@/components/confirm';
import { ExplorationSourceIcon } from '@/components/explore-project-view';
import { FilePreviewPane, triggerFileDownload } from '@/components/file-preview-pane';
import { Button } from '@/components/ui/button';
import { formatStorageBytes } from '@/lib/admin-storage';
import { ApiError } from '@/lib/api';
import {
  deleteFilePath,
  deleteFileSnapshot,
  formatFileSize,
  getExplorationFile,
  getLibraryFiles,
  type ExplorationFile,
  type ExplorationSource,
  type ExplorationStorage,
  type LibraryFileGroup,
  type LibraryFileType,
  type LibrarySnapshot,
  type TurnFile,
} from '@/lib/explorations';
import {
  filterLibraryGroups,
  quotaUsageRatio,
  removePathFromGroups,
  removeSnapshotFromGroups,
} from '@/lib/explore-workspace';
import { isPreviewable } from '@/lib/file-preview';
import { timeAgo } from '@/lib/notifications';
import { navigate } from '@/lib/router';
import { useNarrow } from '@/lib/use-narrow';
import { cn } from '@/lib/utils';

type DeleteTarget =
  | { kind: 'path'; group: LibraryFileGroup }
  | { kind: 'snapshot'; group: LibraryFileGroup; snapshot: LibrarySnapshot };

interface PreviewState {
  expId: number;
  file: TurnFile;
  latest: TurnFile;
}

const TYPE_TABS: Array<{ value: '' | LibraryFileType; label: string }> = [
  { value: '', label: '全部类型' },
  { value: 'html', label: 'HTML' },
  { value: 'svg', label: 'SVG' },
  { value: 'code', label: '代码与文本' },
];

const SOURCE_TABS: Array<{ value: '' | ExplorationSource; label: string }> = [
  { value: '', label: '全部来源' },
  { value: 'free', label: '自由' },
  { value: 'course', label: '课程' },
  { value: 'paper', label: '论文' },
];

function FileTypeIcon({ fileType }: { fileType: LibraryFileType }) {
  if (fileType === 'html') return <FileCode2 aria-hidden />;
  if (fileType === 'svg') return <ImageIcon aria-hidden />;
  return <Code2 aria-hidden />;
}

const SOURCE_LABEL: Record<ExplorationSource, string> = {
  course: '课程',
  paper: '论文',
  free: '自由',
};

function SourceBadge({ source }: { source: ExplorationSource }) {
  return (
    <span className={cn('exp-lib-src', `src-${source}`)}>
      <ExplorationSourceIcon source={source} />
      {SOURCE_LABEL[source]}
    </span>
  );
}

function toTurnFile(s: LibrarySnapshot): TurnFile {
  return {
    id: s.id,
    turnId: s.turnId,
    path: s.path,
    byteSize: s.byteSize,
    lines: s.lines,
    op: s.op,
    createdAt: s.createdAt,
  };
}

// ExploreLibraryView is the personal 「资源库」 view (#311): lists all
// exploration files across free, course, and paper explorations, aggregated by
// (exploration, path) with expandable historical turn snapshots, sandboxed
// FilePreviewPane preview, download, jump-to-exploration, and quota-releasing
// single-snapshot or path-group deletion.
export function ExploreLibraryView({
  onPreviewOpenChange,
}: {
  onPreviewOpenChange?: (open: boolean) => void;
}) {
  const narrow = useNarrow();
  const [storage, setStorage] = useState<ExplorationStorage | null>(null);
  const [groups, setGroups] = useState<LibraryFileGroup[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [query, setQuery] = useState('');
  const [fileType, setFileType] = useState<'' | LibraryFileType>('');
  const [source, setSource] = useState<'' | ExplorationSource>('');
  const [expandedKeys, setExpandedKeys] = useState<Set<string>>(() => new Set());

  const fileCache = useRef<Map<number, ExplorationFile>>(new Map());
  const [preview, setPreview] = useState<PreviewState | null>(null);
  const [previewFull, setPreviewFull] = useState(false);
  const [downloadingId, setDownloadingId] = useState<number | null>(null);
  const [copyingId, setCopyingId] = useState<number | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);

  const previewOpen = preview != null;
  const onPreviewOpenChangeRef = useRef(onPreviewOpenChange);
  onPreviewOpenChangeRef.current = onPreviewOpenChange;
  useEffect(() => {
    onPreviewOpenChangeRef.current?.(previewOpen);
  }, [previewOpen]);

  // Esc closes desktop side/fullscreen preview cleanly.
  useEffect(() => {
    if (narrow || !preview) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        if (previewFull) setPreviewFull(false);
        else setPreview(null);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [narrow, preview, previewFull]);

  const loadLibrary = async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await getLibraryFiles();
      setStorage(res.storage);
      setGroups(res.groups ?? []);
    } catch (ex) {
      setError(ex instanceof ApiError ? ex.message : '资源库加载失败，请稍后再试。');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadLibrary();
  }, []);

  const visibleGroups = useMemo(
    () => filterLibraryGroups(groups, { query, fileType, source }),
    [groups, query, fileType, source],
  );

  const toggleExpand = (key: string) => {
    setExpandedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const openPreview = (group: LibraryFileGroup, snapshot: LibrarySnapshot) => {
    setPreview({
      expId: group.explorationId,
      file: toTurnFile(snapshot),
      latest: toTurnFile(group.latest),
    });
  };

  const loadFileContent = async (expId: number, snapshot: LibrarySnapshot): Promise<ExplorationFile> => {
    const cached = fileCache.current.get(snapshot.id);
    if (cached) return cached;
    const full = await getExplorationFile(expId, snapshot.id);
    fileCache.current.set(snapshot.id, full);
    return full;
  };

  const copySnapshot = async (expId: number, snapshot: LibrarySnapshot) => {
    if (copyingId === snapshot.id) return;
    setCopyingId(snapshot.id);
    try {
      const full = await loadFileContent(expId, snapshot);
      await navigator.clipboard.writeText(full.content);
      toast.success('已复制文件内容');
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '复制失败，请检查剪贴板权限');
    } finally {
      setCopyingId(null);
    }
  };

  const downloadSnapshot = async (expId: number, snapshot: LibrarySnapshot) => {
    if (downloadingId === snapshot.id) return;
    setDownloadingId(snapshot.id);
    try {
      const full = await loadFileContent(expId, snapshot);
      triggerFileDownload(full.path, full.content);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '下载文件失败，请稍后再试');
    } finally {
      setDownloadingId(null);
    }
  };

  const executeDelete = async () => {
    if (!deleteTarget) return;
    try {
      if (deleteTarget.kind === 'path') {
        const { group } = deleteTarget;
        const res = await deleteFilePath(group.explorationId, group.path);
        setStorage(res.storage);
        setGroups((cur) => removePathFromGroups(cur, group.explorationId, group.path));
        for (const s of group.snapshots) fileCache.current.delete(s.id);
        setPreview((cur) => (cur && cur.expId === group.explorationId && cur.file.path === group.path ? null : cur));
        toast.success(`已删除 ${res.deletedFiles} 份快照，释放 ${formatStorageBytes(res.freedBytes)}`);
      } else {
        const { group, snapshot } = deleteTarget;
        const res = await deleteFileSnapshot(group.explorationId, snapshot.id);
        setStorage(res.storage);
        setGroups((cur) => removeSnapshotFromGroups(cur, group.explorationId, snapshot.id));
        fileCache.current.delete(snapshot.id);
        setPreview((cur) => {
          if (!cur || cur.expId !== group.explorationId) return cur;
          if (cur.file.id === snapshot.id) return null;
          if (cur.latest.id === snapshot.id) {
            const nextLatest = group.snapshots.find((s) => s.id !== snapshot.id);
            return nextLatest ? { ...cur, latest: toTurnFile(nextLatest) } : null;
          }
          return cur;
        });
        toast.success(`已删除快照，释放 ${formatStorageBytes(res.freedBytes)}`);
      }
      setDeleteTarget(null);
    } catch (ex) {
      toast.error(ex instanceof ApiError ? ex.message : '删除失败，请稍后再试');
    }
  };

  const ratio = storage ? quotaUsageRatio(storage) : { percent: 0, level: 'ok' as const };
  const hasFilters = query.trim() !== '' || fileType !== '' || source !== '';
  const previewIsHistorical = !!(preview && preview.file.id !== preview.latest.id);

  return (
    <div className="exp-lib-split">
      <div className="exp-lib-main">
        <div className="exp-lib-inner">
          <header className="exp-lib-head">
            <div className="exp-lib-title-row">
              <span className="exp-proj-stamp src-free" aria-hidden><FolderOpen /></span>
              <div>
                <h1>资源库</h1>
                <p className="exp-lib-sub">集中管理探索对话中生成的探索文件，支持历史快照预览、下载与配额清理。</p>
              </div>
            </div>

            {storage ? (
              <div className="exp-lib-quota" aria-label="探索文件存储配额">
                <div className="exp-lib-quota-top">
                  <span className="exp-lib-quota-label">
                    <HardDrive aria-hidden />
                    已用 <b>{formatStorageBytes(storage.usedBytes)}</b> / {formatStorageBytes(storage.quotaBytes)}
                  </span>
                  <span className="exp-lib-quota-meta">
                    {storage.fileCount} 份快照 · {ratio.percent}%
                  </span>
                </div>
                <div className="exp-lib-bar" role="progressbar" aria-valuenow={ratio.percent} aria-valuemin={0} aria-valuemax={100}>
                  <span className={cn('exp-lib-bar-fill', `lvl-${ratio.level}`)} style={{ width: `${ratio.percent}%` }} />
                </div>
              </div>
            ) : null}
          </header>

          <div className="exp-lib-controls">
            <label className="exp-proj-search">
              <Search aria-hidden />
              <input
                type="search"
                value={query}
                placeholder="搜索文件名、路径或所属探索标题…"
                aria-label="搜索资源库文件"
                onChange={(e) => setQuery(e.target.value)}
              />
              {query ? (
                <button type="button" className="exp-search-clear" aria-label="清空搜索" onClick={() => setQuery('')}>
                  <X aria-hidden />
                </button>
              ) : null}
            </label>

            <div className="exp-lib-pills">
              <div className="exp-lib-pill-group" role="group" aria-label="按文件类型筛选">
                {TYPE_TABS.map((t) => (
                  <button
                    key={t.value || 'all'}
                    type="button"
                    className={cn('exp-lib-pill', fileType === t.value && 'on')}
                    onClick={() => setFileType(t.value)}
                  >
                    {t.label}
                  </button>
                ))}
              </div>
              <div className="exp-lib-pill-group" role="group" aria-label="按来源筛选">
                {SOURCE_TABS.map((s) => (
                  <button
                    key={s.value || 'all'}
                    type="button"
                    className={cn('exp-lib-pill', source === s.value && 'on')}
                    onClick={() => setSource(s.value)}
                  >
                    {s.label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          {loading ? (
            <div className="exp-proj-empty">
              <Loader2 className="spin" aria-hidden />
              <span>正在加载资源库…</span>
            </div>
          ) : error ? (
            <div className="exp-proj-empty">
              <p className="exp-canvas-error">{error}</p>
              <Button onClick={() => void loadLibrary()}>重试</Button>
            </div>
          ) : visibleGroups.length === 0 ? (
            <div className="exp-proj-empty">
              <p>
                {hasFilters
                  ? '没有匹配当前筛选条件的探索文件。'
                  : '还没有生成过探索文件。在任意探索对话中让助手生成交互页面、SVG 或代码文件后，会统一归档在这里。'}
              </p>
              {hasFilters ? (
                <Button onClick={() => { setQuery(''); setFileType(''); setSource(''); }}>清空筛选</Button>
              ) : (
                <Button onClick={() => navigate('/explore')}>开始新探索</Button>
              )}
            </div>
          ) : (
            <div className="exp-lib-list">
              {visibleGroups.map((g) => {
                const key = `${g.explorationId}:${g.path}`;
                const expanded = expandedKeys.has(key);
                const latestPreviewable = isPreviewable(g.path);
                const isActive = preview?.expId === g.explorationId && preview.file.path === g.path;
                return (
                  <article key={key} className={cn('exp-lib-row', isActive && 'active')}>
                    <div className="exp-lib-row-main">
                      <span className={cn('exp-lib-type-ico', `ft-${g.fileType}`)}>
                        <FileTypeIcon fileType={g.fileType} />
                      </span>

                      <div className="exp-lib-info">
                        <div className="exp-lib-path-line">
                          <button
                            type="button"
                            className="exp-lib-path-btn"
                            title={`打开 ${g.path}`}
                            onClick={() => openPreview(g, g.latest)}
                          >
                            {g.path}
                          </button>
                          {g.snapshotCount > 1 ? (
                            <button
                              type="button"
                              className={cn('exp-lib-hist-toggle', expanded && 'open')}
                              aria-expanded={expanded}
                              onClick={() => toggleExpand(key)}
                            >
                              {expanded ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
                              <History aria-hidden />
                              <span>{g.snapshotCount} 个版本</span>
                            </button>
                          ) : null}
                        </div>

                        <div className="exp-lib-meta-line">
                          <SourceBadge source={g.source} />
                          <button
                            type="button"
                            className="exp-lib-exp-link"
                            title={`跳转到探索「${g.explorationTitle}」`}
                            onClick={() => navigate(`/explore/e/${g.explorationId}?node=${g.latest.nodeId}`)}
                          >
                            <span>{g.explorationTitle}</span>
                            <ExternalLink aria-hidden />
                          </button>
                          <span className="exp-lib-dot" aria-hidden>·</span>
                          <span>{formatFileSize(g.latest.byteSize)} · {g.latest.lines} 行</span>
                          {g.snapshotCount > 1 ? (
                            <span className="exp-lib-total-bytes">（共占 {formatStorageBytes(g.totalBytes)}）</span>
                          ) : null}
                          <span className="exp-lib-dot" aria-hidden>·</span>
                          <time dateTime={g.latest.createdAt}>{timeAgo(g.latest.createdAt)}</time>
                        </div>
                      </div>

                      <div className="exp-lib-acts">
                        <button
                          type="button"
                          className="exp-lib-act-btn primary"
                          onClick={() => openPreview(g, g.latest)}
                        >
                          {latestPreviewable ? <Eye aria-hidden /> : <Code2 aria-hidden />}
                          <span>{latestPreviewable ? '预览' : '源码'}</span>
                        </button>
                        <button
                          type="button"
                          className="exp-lib-act-btn"
                          aria-label={`复制 ${g.path} 内容`}
                          title="复制最新版本内容"
                          disabled={copyingId === g.latest.id}
                          onClick={() => void copySnapshot(g.explorationId, g.latest)}
                        >
                          {copyingId === g.latest.id ? <Loader2 className="spin" aria-hidden /> : <Copy aria-hidden />}
                        </button>
                        <button
                          type="button"
                          className="exp-lib-act-btn"
                          aria-label={`下载 ${g.path}`}
                          title="下载最新版本"
                          disabled={downloadingId === g.latest.id}
                          onClick={() => void downloadSnapshot(g.explorationId, g.latest)}
                        >
                          {downloadingId === g.latest.id ? <Loader2 className="spin" aria-hidden /> : <Download aria-hidden />}
                        </button>
                        <button
                          type="button"
                          className="exp-lib-act-btn del"
                          aria-label={`删除 ${g.path} 的全部版本`}
                          title={g.snapshotCount > 1 ? '删除该路径全部历史快照' : '删除文件'}
                          onClick={() => setDeleteTarget({ kind: 'path', group: g })}
                        >
                          <Trash2 aria-hidden />
                        </button>
                      </div>
                    </div>

                    {expanded && g.snapshotCount > 1 ? (
                      <ul className="exp-lib-history" aria-label={`${g.path} 历史快照`}>
                        {g.snapshots.map((snap, idx) => {
                          const snapActive = preview?.file.id === snap.id;
                          return (
                            <li key={snap.id} className={cn('exp-lib-snap', snapActive && 'active')}>
                              <span className="exp-lib-snap-ver">v{g.snapshots.length - idx}</span>
                              {idx === 0 ? <span className="exp-lib-snap-tag latest">最新</span> : null}
                              <span className="exp-lib-snap-op">{snap.op === 'update' ? '更新' : '创建'}</span>
                              <span className="exp-lib-snap-node">{snap.nodeName}</span>
                              <span className="exp-lib-snap-meta">
                                {formatFileSize(snap.byteSize)} · {snap.lines} 行 · {timeAgo(snap.createdAt)}
                              </span>
                              <div className="exp-lib-snap-acts">
                                <button
                                  type="button"
                                  className="exp-recent-act"
                                  aria-label={`预览版本 v${g.snapshots.length - idx}`}
                                  title="预览此快照"
                                  onClick={() => openPreview(g, snap)}
                                >
                                  {latestPreviewable ? <Eye aria-hidden /> : <Code2 aria-hidden />}
                                </button>
                                <button
                                  type="button"
                                  className="exp-recent-act"
                                  aria-label={`复制版本 v${g.snapshots.length - idx}`}
                                  title="复制此快照内容"
                                  disabled={copyingId === snap.id}
                                  onClick={() => void copySnapshot(g.explorationId, snap)}
                                >
                                  <Copy aria-hidden />
                                </button>
                                <button
                                  type="button"
                                  className="exp-recent-act"
                                  aria-label={`下载版本 v${g.snapshots.length - idx}`}
                                  title="下载此快照"
                                  disabled={downloadingId === snap.id}
                                  onClick={() => void downloadSnapshot(g.explorationId, snap)}
                                >
                                  <Download aria-hidden />
                                </button>
                                <button
                                  type="button"
                                  className="exp-recent-act del"
                                  aria-label={`删除版本 v${g.snapshots.length - idx}`}
                                  title="删除此快照"
                                  onClick={() => setDeleteTarget({ kind: 'snapshot', group: g, snapshot: snap })}
                                >
                                  <Trash2 aria-hidden />
                                </button>
                              </div>
                            </li>
                          );
                        })}
                      </ul>
                    ) : null}
                  </article>
                );
              })}
            </div>
          )}
        </div>
      </div>

      <FilePreviewPane
        expId={preview?.expId ?? 0}
        file={preview?.file ?? null}
        isHistorical={previewIsHistorical}
        onJumpLatest={preview ? () => setPreview({ ...preview, file: preview.latest }) : undefined}
        mode={narrow ? 'overlay' : 'side'}
        fullscreen={previewFull}
        onFullscreenChange={narrow ? undefined : setPreviewFull}
        onClose={() => { setPreview(null); setPreviewFull(false); }}
        cache={fileCache}
      />

      <Confirm
        open={deleteTarget != null}
        title={
          deleteTarget == null
            ? ''
            : deleteTarget.kind === 'path'
              ? `删除「${deleteTarget.group.path}」？`
              : `删除「${deleteTarget.group.path}」的历史快照？`
        }
        confirm="删除并释放配额"
        onConfirm={executeDelete}
        onClose={() => setDeleteTarget(null)}
      >
        {deleteTarget?.kind === 'path' ? (
          <>
            将删除探索「{deleteTarget.group.explorationTitle}」下路径 <code>{deleteTarget.group.path}</code> 的全部{' '}
            {deleteTarget.group.snapshotCount} 份快照，并释放 {formatStorageBytes(deleteTarget.group.totalBytes)} 个人存储配额。
            删除后原探索对话中对应轮次将无法再预览或读取该探索文件，且无法恢复。
          </>
        ) : deleteTarget?.kind === 'snapshot' ? (
          <>
            将删除探索「{deleteTarget.group.explorationTitle}」中的此轮次快照，并释放{' '}
            {formatStorageBytes(deleteTarget.snapshot.byteSize)} 个人存储配额。
            删除后原探索对话该轮次将无法再预览或读取此探索文件，且无法恢复。
          </>
        ) : null}
      </Confirm>
    </div>
  );
}
