import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MutableRefObject } from 'react';
import { createPortal } from 'react-dom';
import { AlertCircle, Code2, Copy, Download, Eye, History, Loader2, Maximize2, Minimize2, X } from 'lucide-react';
import { toast } from 'sonner';
import { liveFileActionLabel, liveFileMetaText } from '@/components/turn-files';
import { ApiError } from '@/lib/api';
import { atEnd } from '@/lib/dialogue';
import { fileBaseName, formatFileSize, getExplorationFile, type ExplorationFile, type TurnFile } from '@/lib/explorations';
import { buildPreviewDocument, computeFlipTransform, iframeSandboxAttr, isPreviewable, previewKind, type RectLike } from '@/lib/file-preview';
import type { LiveFile } from '@/lib/live-files';
import { cn, reducedMotion } from '@/lib/utils';

type ViewMode = 'preview' | 'source';
type Phase = 'closed' | 'enter' | 'open' | 'leave';

const LEAVE_MS = 240;
const FLIP_MS = 280;
const FLIP_EASE = 'cubic-bezier(.2,.8,.2,1)';

function downloadMime(path: string): string {
  const kind = previewKind(path);
  if (kind === 'html') return 'text/html;charset=utf-8';
  if (kind === 'svg') return 'image/svg+xml;charset=utf-8';
  return 'text/plain;charset=utf-8';
}

export function triggerFileDownload(path: string, content: string): void {
  const blob = new Blob([content], { type: downloadMime(path) });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = fileBaseName(path);
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

// FilePreviewPane renders an exploration workspace file in a desktop side pane
// or a full-screen overlay (#296), with enter/leave transitions, FLIP
// expand/shrink animations, and live Canvas streaming when `liveFile` is active:
// - while write_file streams, Source shows real-time code with auto-follow and
//   Preview shows a shimmer skeleton until complete (auto-switching to Preview
//   once done if the user did not explicitly pin Source);
// - while edit_file streams on an existing file, Preview keeps the previous
//   snapshot beneath a shimmer overlay and Source streams the incoming edit
//   patch, refreshing immediately once committed.
export function FilePreviewPane({
  expId,
  file,
  liveFile = null,
  isHistorical = false,
  onJumpLatest,
  mode,
  fullscreen = false,
  onFullscreenChange,
  onClose,
  cache: externalCache,
}: {
  expId: number;
  file: TurnFile | null;
  liveFile?: LiveFile | null;
  isHistorical?: boolean;
  onJumpLatest?: () => void;
  mode: 'side' | 'overlay';
  fullscreen?: boolean;
  onFullscreenChange?: (full: boolean) => void;
  onClose: () => void;
  cache?: MutableRefObject<Map<number, ExplorationFile>>;
}) {
  const ownCache = useRef<Map<number, ExplorationFile>>(new Map());
  const cache = externalCache ?? ownCache;

  const hasTarget = !!(file || liveFile);
  const [shownFile, setShownFile] = useState<TurnFile | null>(file);
  const [shownLive, setShownLive] = useState<LiveFile | null>(liveFile);
  const [shownFull, setShownFull] = useState<boolean>(fullscreen);
  const [phase, setPhase] = useState<Phase>(() => (hasTarget ? (reducedMotion() ? 'open' : 'enter') : 'closed'));

  if (hasTarget) {
    if (file !== shownFile) setShownFile(file);
    if (liveFile !== shownLive) setShownLive(liveFile);
    if (fullscreen !== shownFull) setShownFull(fullscreen);
    if (phase === 'closed' || phase === 'leave') setPhase(reducedMotion() ? 'open' : 'enter');
  } else if (phase === 'enter' || phase === 'open') {
    if (reducedMotion()) {
      setPhase('closed');
      setShownFile(null);
      setShownLive(null);
    } else {
      setPhase('leave');
    }
  }

  useEffect(() => {
    if (phase === 'enter') {
      let raf2 = 0;
      const raf1 = requestAnimationFrame(() => {
        raf2 = requestAnimationFrame(() => setPhase('open'));
      });
      return () => { cancelAnimationFrame(raf1); cancelAnimationFrame(raf2); };
    }
    if (phase === 'leave') {
      const t = window.setTimeout(() => {
        setPhase('closed');
        setShownFile(null);
        setShownLive(null);
      }, LEAVE_MS);
      return () => window.clearTimeout(t);
    }
    return undefined;
  }, [phase]);

  const activeFile = hasTarget ? file : shownFile;
  const activeLive = hasTarget ? liveFile : shownLive;
  const activePath = activeLive?.path || activeFile?.path || '';
  const activeId = activeFile?.id ?? 0;
  // Stable identity across live -> saved handoff of the same path so the user's
  // selected view tab and scroll state never jump when a turn finishes.
  const identityKey = activePath || activeLive?.key || (activeId ? `saved:${activeId}` : '');

  const isLiveRunning = activeLive?.status === 'running';
  const isLiveDone = activeLive?.status === 'done';
  const isLiveFailed = activeLive?.status === 'failed';

  const [loaded, setLoaded] = useState<ExplorationFile | null>(() => (activeId ? cache.current.get(activeId) ?? null : null));
  const [loading, setLoading] = useState(() => !!(activeId && !cache.current.has(activeId)));
  const [error, setError] = useState<string | null>(null);
  const cachedFile = activeId ? cache.current.get(activeId) ?? null : null;
  const effectiveLoaded = cachedFile ?? (loaded?.id === activeId ? loaded : null);

  useEffect(() => {
    if (!activeFile || !activeId) {
      setLoaded(null);
      setLoading(false);
      setError(null);
      return undefined;
    }
    const cached = cache.current.get(activeId);
    if (cached) {
      setLoaded(cached);
      setLoading(false);
      setError(null);
      return undefined;
    }
    let alive = true;
    setLoading(true);
    setError(null);
    getExplorationFile(expId, activeId)
      .then((full) => {
        cache.current.set(activeId, full);
        if (!alive) return;
        setLoaded(full);
        setLoading(false);
      })
      .catch((ex: unknown) => {
        if (!alive) return;
        setLoading(false);
        const msg = ex instanceof ApiError ? ex.message : '读取文件内容失败';
        setError(msg);
        toast.error(msg);
      });
    return () => { alive = false; };
  }, [expId, activeFile, activeId, cache]);

  // Complete renderable snapshot safe for sandboxed iframe Preview.
  // Never pass half-streamed HTML into srcDoc; while write_file(append:true)
  // streams, only the prior committed baseContent / loaded snapshot is renderable.
  const snapshotContent = useMemo<string | null>(() => {
    if (activeLive) {
      if (activeLive.status === 'done' && activeLive.hasSnapshot) return activeLive.content;
      if (activeLive.hasSnapshot && activeLive.baseContent) return activeLive.baseContent;
    }
    return effectiveLoaded?.content ?? null;
  }, [activeLive, effectiveLoaded]);

  const canPreview = isPreviewable(activePath);
  const [view, setView] = useState<ViewMode>(() => (
    canPreview && !(isLiveRunning && snapshotContent == null) ? 'preview' : 'source'
  ));
  const userPinnedView = useRef(false);
  const prevIdentity = useRef(identityKey);
  const prevLiveStatus = useRef<LiveFile['status'] | null>(activeLive?.status ?? null);

  useEffect(() => {
    if (!identityKey) return;
    if (prevIdentity.current !== identityKey) {
      prevIdentity.current = identityKey;
      userPinnedView.current = false;
      prevLiveStatus.current = activeLive?.status ?? null;
      if (isLiveRunning && snapshotContent == null) {
        setView('source');
      } else {
        setView(isPreviewable(activePath) ? 'preview' : 'source');
      }
      return;
    }

    // When a brand-new write_file finishes streaming, automatically promote to
    // Preview for HTML/SVG files unless the reader explicitly pinned Source.
    const wasStatus = prevLiveStatus.current;
    const curStatus = activeLive?.status ?? null;
    prevLiveStatus.current = curStatus;
    if (wasStatus === 'running' && curStatus === 'done' && canPreview && !userPinnedView.current) {
      setView('preview');
      return;
    }
    if (!canPreview && view === 'preview') {
      setView('source');
    }
  }, [identityKey, activePath, activeLive?.status, isLiveRunning, snapshotContent, canPreview, view]);

  // Auto-follow streaming source and edit patch buffers unless the reader scrolls up.
  const sourceRef = useRef<HTMLPreElement>(null);
  const followSource = useRef(true);
  const patchRef = useRef<HTMLPreElement>(null);
  const followPatch = useRef(true);

  useEffect(() => {
    if (isLiveRunning) {
      followSource.current = true;
      followPatch.current = true;
    }
  }, [isLiveRunning, identityKey]);

  // Source text shown in the Source tab.
  const sourceContent = useMemo<string | null>(() => {
    if (activeLive) {
      if (isLiveRunning && activeLive.tool === 'write_file') {
        if (activeLive.append && !activeLive.baseContent && effectiveLoaded?.content) {
          return effectiveLoaded.content + activeLive.streamText;
        }
        return activeLive.content;
      }
      if (isLiveDone && activeLive.hasSnapshot) return activeLive.content;
      if (activeLive.hasSnapshot && activeLive.baseContent) return activeLive.baseContent;
    }
    return effectiveLoaded?.content ?? null;
  }, [activeLive, isLiveRunning, isLiveDone, effectiveLoaded]);

  useLayoutEffect(() => {
    const el = sourceRef.current;
    if (el && isLiveRunning && activeLive?.tool === 'write_file' && followSource.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [isLiveRunning, activeLive?.tool, sourceContent]);

  useLayoutEffect(() => {
    const el = patchRef.current;
    if (el && isLiveRunning && activeLive?.tool === 'edit_file' && followPatch.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [isLiveRunning, activeLive?.tool, activeLive?.patchText]);

  // Esc closes standalone overlay (desktop side/fullscreen Esc is coordinated by ExplorationDialogue).
  useEffect(() => {
    if (mode !== 'overlay' || !hasTarget) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [mode, hasTarget, onClose]);

  const asideRef = useRef<HTMLElement>(null);
  const flipFromRef = useRef<RectLike | null>(null);
  const prevFullRef = useRef(fullscreen);

  useLayoutEffect(() => {
    const wasFull = prevFullRef.current;
    prevFullRef.current = fullscreen;
    if (wasFull === fullscreen || phase !== 'open' || mode !== 'side' || reducedMotion()) {
      flipFromRef.current = null;
      return undefined;
    }
    const el = asideRef.current;
    if (!el) {
      flipFromRef.current = null;
      return undefined;
    }
    const from = flipFromRef.current ?? (!fullscreen ? { left: 0, top: 0, width: innerWidth, height: innerHeight } : null);
    flipFromRef.current = null;
    if (!from) return undefined;
    const tf = computeFlipTransform(from, el.getBoundingClientRect());
    if (!tf) return undefined;
    el.style.transition = 'none';
    el.style.transformOrigin = 'top left';
    el.style.transform = tf;
    if (!fullscreen) el.style.zIndex = '70';
    void el.offsetWidth;
    el.style.transition = `transform ${FLIP_MS}ms ${FLIP_EASE}`;
    el.style.transform = 'none';
    const clear = () => {
      el.style.transition = '';
      el.style.transformOrigin = '';
      el.style.transform = '';
      el.style.zIndex = '';
    };
    const t = window.setTimeout(clear, FLIP_MS + 20);
    return () => { window.clearTimeout(t); clear(); };
  }, [fullscreen, mode, phase]);

  const srcDoc = useMemo(() => {
    if (snapshotContent == null || !canPreview) return '';
    return buildPreviewDocument(activePath, snapshotContent);
  }, [snapshotContent, activePath, canPreview]);

  if (phase === 'closed' || (!activeFile && !activeLive)) return null;

  const readyContent = !isLiveRunning ? snapshotContent : null;
  const copyContent = async () => {
    if (readyContent == null) return;
    try {
      await navigator.clipboard?.writeText(readyContent);
      toast.success(`已复制 ${activePath || '文件'}`);
    } catch {
      toast.error('复制失败');
    }
  };

  const downloadContent = () => {
    if (readyContent == null) return;
    triggerFileDownload(activePath || 'file.txt', readyContent);
  };

  const toggleFullscreen = () => {
    if (!onFullscreenChange) return;
    flipFromRef.current = asideRef.current?.getBoundingClientRect() ?? null;
    onFullscreenChange(!fullscreen);
  };

  const pickTab = (nextView: ViewMode, pin = true) => {
    if (pin) userPinnedView.current = true;
    setView(nextView);
  };

  const effectiveFull = hasTarget ? fullscreen : shownFull;
  const asOverlay = mode === 'overlay' || effectiveFull;
  const activeView: ViewMode = canPreview ? view : 'source';
  const liveLabel = activeLive ? liveFileActionLabel(activeLive) : '';
  const liveMeta = activeLive ? liveFileMetaText(activeLive) : '';

  const renderPreviewBody = () => {
    if (isLiveRunning) {
      if (snapshotContent != null) {
        // Editing or appending an existing file: keep the previous preview visible
        // under a translucent Canvas shimmer sweep overlay.
        return (
          <div className="dlg-preview-live-wrap">
            <iframe
              className="dlg-preview-frame"
              title={activePath}
              sandbox={iframeSandboxAttr()}
              referrerPolicy="no-referrer"
              srcDoc={srcDoc}
            />
            <div className="dlg-preview-shimmer-overlay" role="status" aria-live="polite">
              <div className="dlg-preview-shimmer-pill">
                <Loader2 className="spin" aria-hidden />
                <span>{liveLabel}此文件…</span>
                <button type="button" onClick={() => pickTab('source', false)}>查看实时源码</button>
              </div>
            </div>
          </div>
        );
      }
      // Brand-new previewable file still streaming: show Canvas preview skeleton.
      return (
        <div className="dlg-preview-skel" role="status" aria-live="polite">
          <div className="dlg-preview-skel-head">
            <span className="dlg-preview-skel-bar w-40" />
            <span className="dlg-preview-skel-bar w-20" />
          </div>
          <div className="dlg-preview-skel-card">
            <span className="dlg-preview-skel-bar lg w-65" />
            <span className="dlg-preview-skel-bar w-95" />
            <span className="dlg-preview-skel-bar w-85" />
            <span className="dlg-preview-skel-bar w-50" />
          </div>
          <div className="dlg-preview-skel-grid">
            <div className="dlg-preview-skel-box" />
            <div className="dlg-preview-skel-box" />
          </div>
          <div className="dlg-preview-skel-note">
            <Loader2 className="spin" aria-hidden />
            <span>正在生成 {activePath || '文件'}，完成后自动渲染预览</span>
            <button type="button" onClick={() => pickTab('source', false)}>
              <Code2 aria-hidden />查看实时源码
            </button>
          </div>
        </div>
      );
    }

    if (isLiveFailed && snapshotContent == null) {
      return (
        <div className="dlg-preview-empty failed" role="alert">
          <AlertCircle aria-hidden />
          <span>{activeLive?.error || '文件未能成功生成'}</span>
        </div>
      );
    }

    if (error && snapshotContent == null) {
      return <div className="dlg-preview-empty" role="alert">{error}</div>;
    }

    if (snapshotContent == null) {
      return <div className="dlg-preview-empty"><Loader2 className="spin" aria-hidden />正在加载文件…</div>;
    }

    return (
      <iframe
        className="dlg-preview-frame"
        title={activePath}
        sandbox={iframeSandboxAttr()}
        referrerPolicy="no-referrer"
        srcDoc={srcDoc}
      />
    );
  };

  const renderSourceBody = () => {
    if (isLiveRunning && activeLive?.tool === 'write_file') {
      return (
        <pre
          ref={sourceRef}
          className="dlg-preview-source streaming"
          onScroll={(e) => { followSource.current = atEnd(e.currentTarget); }}
        >
          <code>
            {sourceContent || ''}
            <span className="dlg-live-caret" aria-hidden />
          </code>
        </pre>
      );
    }

    if (isLiveRunning && activeLive?.tool === 'edit_file') {
      return (
        <div className="dlg-preview-edit-stack">
          <div className="dlg-preview-edit-banner" role="status" aria-live="polite">
            <Loader2 className="spin" aria-hidden />
            <span>{liveLabel}此文件 · {liveMeta}</span>
          </div>
          {sourceContent != null ? (
            <pre className="dlg-preview-source dimmed"><code>{sourceContent}</code></pre>
          ) : null}
          <div className="dlg-preview-patch">
            <div className="dlg-preview-patch-head">
              <span className="dlg-file-op-dot" aria-hidden />
              <span>正在写入修改片段</span>
            </div>
            <pre
              ref={patchRef}
              className="dlg-preview-patch-code"
              onScroll={(e) => { followPatch.current = atEnd(e.currentTarget); }}
            >
              <code>
                {activeLive.patchText || '正在定位要替换的代码段…'}
                <span className="dlg-live-caret" aria-hidden />
              </code>
            </pre>
          </div>
        </div>
      );
    }

    if (isLiveFailed && sourceContent == null) {
      return (
        <div className="dlg-preview-empty failed" role="alert">
          <AlertCircle aria-hidden />
          <span>{activeLive?.error || '文件未能成功生成'}</span>
        </div>
      );
    }

    if (error && sourceContent == null) {
      return <div className="dlg-preview-empty" role="alert">{error}</div>;
    }

    if (sourceContent == null) {
      return <div className="dlg-preview-empty"><Loader2 className="spin" aria-hidden />正在加载文件…</div>;
    }

    return <pre className="dlg-preview-source"><code>{sourceContent}</code></pre>;
  };

  const panel = (
    <aside
      ref={asideRef}
      className={cn('dlg-preview', isLiveRunning && 'live', asOverlay && 'overlay', asOverlay && `phase-${phase}`)}
      role={asOverlay ? 'dialog' : 'region'}
      aria-modal={asOverlay || undefined}
      aria-label={`文件预览：${activePath || '生成中'}`}
      inert={phase === 'leave' || undefined}
    >
      <header className="dlg-preview-head">
        <div className="dlg-preview-title-wrap">
          <div className="dlg-preview-title-row">
            {activePath ? (
              <span className="dlg-preview-path" title={activePath}>{activePath}</span>
            ) : (
              <span className="dlg-file-skel lg" aria-label="正在解析文件名" />
            )}
            {isLiveRunning ? (
              <span className="dlg-preview-live-badge"><Loader2 className="spin" aria-hidden />{liveLabel}</span>
            ) : isLiveFailed ? (
              <span className="dlg-preview-badge failed"><AlertCircle aria-hidden />{liveLabel}</span>
            ) : loading ? (
              <Loader2 className="dlg-preview-spin spin" aria-label="加载中" />
            ) : isHistorical ? (
              <span className="dlg-preview-badge"><History aria-hidden />历史快照</span>
            ) : null}
          </div>
          <span className="dlg-preview-meta">
            {activeLive ? (
              liveMeta
            ) : activeFile ? (
              <>
                {formatFileSize(activeFile.byteSize)} · {activeFile.lines} 行
                {isHistorical && onJumpLatest ? (
                  <button type="button" className="dlg-preview-latest" onClick={onJumpLatest}>查看最新版</button>
                ) : null}
              </>
            ) : null}
          </span>
        </div>

        <div className="dlg-preview-tools">
          {canPreview ? (
            <div className="dlg-preview-tabs" role="tablist" aria-label="预览模式">
              <button
                type="button"
                role="tab"
                aria-selected={activeView === 'preview'}
                className={cn(activeView === 'preview' && 'active')}
                onClick={() => pickTab('preview', true)}
              >
                <Eye aria-hidden /><span>预览</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeView === 'source'}
                className={cn(activeView === 'source' && 'active')}
                onClick={() => pickTab('source', true)}
              >
                <Code2 aria-hidden /><span>源码</span>
              </button>
            </div>
          ) : null}

          <div className="dlg-preview-acts">
            <button type="button" disabled={readyContent == null} onClick={() => void copyContent()} aria-label="复制内容" title="复制内容">
              <Copy aria-hidden />
            </button>
            <button type="button" disabled={readyContent == null} onClick={downloadContent} aria-label="下载文件" title="下载文件">
              <Download aria-hidden />
            </button>
            {mode === 'side' && onFullscreenChange ? (
              <button
                type="button"
                onClick={toggleFullscreen}
                aria-label={fullscreen ? '退出全屏' : '全屏预览'}
                title={fullscreen ? '退出全屏' : '全屏预览'}
              >
                {fullscreen ? <Minimize2 aria-hidden /> : <Maximize2 aria-hidden />}
              </button>
            ) : null}
            <button type="button" onClick={onClose} aria-label="关闭预览" title="关闭预览">
              <X aria-hidden />
            </button>
          </div>
        </div>
      </header>

      <div className="dlg-preview-body">
        {activeView === 'preview' ? renderPreviewBody() : renderSourceBody()}
      </div>
    </aside>
  );

  if (asOverlay) {
    return createPortal(
      <>
        <div className={cn('dlg-preview-backdrop', `phase-${phase}`)} onClick={onClose} aria-hidden />
        {panel}
      </>,
      document.body,
    );
  }
  return (
    <div className={cn('dlg-preview-slot', `phase-${phase}`)} inert={phase === 'leave' || undefined}>
      {panel}
    </div>
  );
}
