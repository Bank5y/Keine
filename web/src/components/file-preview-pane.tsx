import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MutableRefObject } from 'react';
import { createPortal } from 'react-dom';
import { Code2, Copy, Download, Eye, History, Loader2, Maximize2, Minimize2, X } from 'lucide-react';
import { toast } from 'sonner';
import { ApiError } from '@/lib/api';
import { fileBaseName, formatFileSize, getExplorationFile, type ExplorationFile, type TurnFile } from '@/lib/explorations';
import { buildPreviewDocument, computeFlipTransform, iframeSandboxAttr, isPreviewable, previewKind, type RectLike } from '@/lib/file-preview';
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
// or a full-screen overlay (#296), with enter/leave transitions and FLIP
// expand/shrink animations. HTML/SVG artifacts run inside a strictly
// sandboxed iframe (`sandbox="allow-scripts"`) with an injected no-network CSP;
// non-HTML/SVG files default to source view.
export function FilePreviewPane({
  expId,
  file,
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

  const [shownFile, setShownFile] = useState<TurnFile | null>(file);
  const [shownFull, setShownFull] = useState<boolean>(fullscreen);
  const [phase, setPhase] = useState<Phase>(() => (file ? (reducedMotion() ? 'open' : 'enter') : 'closed'));

  if (file) {
    if (file !== shownFile) setShownFile(file);
    if (fullscreen !== shownFull) setShownFull(fullscreen);
    if (phase === 'closed' || phase === 'leave') setPhase(reducedMotion() ? 'open' : 'enter');
  } else if (phase === 'enter' || phase === 'open') {
    if (reducedMotion()) {
      setPhase('closed');
      setShownFile(null);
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
      }, LEAVE_MS);
      return () => window.clearTimeout(t);
    }
    return undefined;
  }, [phase]);

  const activeFile = file ?? shownFile;
  const activePath = activeFile?.path ?? '';
  const activeId = activeFile?.id ?? 0;

  const canPreview = isPreviewable(activePath);
  const [view, setView] = useState<ViewMode>(() => (canPreview ? 'preview' : 'source'));
  const prevPath = useRef(activePath);
  useEffect(() => {
    if (!activePath) return;
    if (prevPath.current !== activePath) {
      prevPath.current = activePath;
      setView(isPreviewable(activePath) ? 'preview' : 'source');
    } else if (!canPreview && view === 'preview') {
      setView('source');
    }
  }, [activePath, canPreview, view]);

  const [loaded, setLoaded] = useState<ExplorationFile | null>(() => (activeId ? cache.current.get(activeId) ?? null : null));
  const [loading, setLoading] = useState(() => !!(activeId && !cache.current.has(activeId)));
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!file || !activeId) return undefined;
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
  }, [expId, file, activeId, cache]);

  // Esc closes standalone overlay (desktop side/fullscreen Esc is coordinated by ExplorationDialogue).
  useEffect(() => {
    if (mode !== 'overlay' || !file) return undefined;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [mode, file, onClose]);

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
    if (!loaded || !canPreview) return '';
    return buildPreviewDocument(loaded.path, loaded.content);
  }, [loaded, canPreview]);

  if (phase === 'closed' || !activeFile) return null;

  const copyContent = async () => {
    if (!loaded) return;
    try {
      await navigator.clipboard?.writeText(loaded.content);
      toast.success(`已复制 ${loaded.path}`);
    } catch {
      toast.error('复制失败');
    }
  };

  const downloadContent = () => {
    if (!loaded) return;
    triggerFileDownload(loaded.path, loaded.content);
  };

  const toggleFullscreen = () => {
    if (!onFullscreenChange) return;
    flipFromRef.current = asideRef.current?.getBoundingClientRect() ?? null;
    onFullscreenChange(!fullscreen);
  };

  const effectiveFull = file ? fullscreen : shownFull;
  const asOverlay = mode === 'overlay' || effectiveFull;
  const activeView: ViewMode = canPreview ? view : 'source';

  const panel = (
    <aside
      ref={asideRef}
      className={cn('dlg-preview', asOverlay && 'overlay', asOverlay && `phase-${phase}`)}
      role={asOverlay ? 'dialog' : 'region'}
      aria-modal={asOverlay || undefined}
      aria-label={`文件预览：${activeFile.path}`}
      inert={phase === 'leave' || undefined}
    >
      <header className="dlg-preview-head">
        <div className="dlg-preview-title-wrap">
          <div className="dlg-preview-title-row">
            <span className="dlg-preview-path" title={activeFile.path}>{activeFile.path}</span>
            {loading ? <Loader2 className="dlg-preview-spin spin" aria-label="加载中" /> : null}
            {isHistorical ? <span className="dlg-preview-badge"><History aria-hidden />历史快照</span> : null}
          </div>
          <span className="dlg-preview-meta">
            {formatFileSize(activeFile.byteSize)} · {activeFile.lines} 行
            {isHistorical && onJumpLatest ? (
              <button type="button" className="dlg-preview-latest" onClick={onJumpLatest}>查看最新版</button>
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
                onClick={() => setView('preview')}
              >
                <Eye aria-hidden /><span>预览</span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={activeView === 'source'}
                className={cn(activeView === 'source' && 'active')}
                onClick={() => setView('source')}
              >
                <Code2 aria-hidden /><span>源码</span>
              </button>
            </div>
          ) : null}

          <div className="dlg-preview-acts">
            <button type="button" disabled={!loaded} onClick={() => void copyContent()} aria-label="复制内容" title="复制内容">
              <Copy aria-hidden />
            </button>
            <button type="button" disabled={!loaded} onClick={downloadContent} aria-label="下载文件" title="下载文件">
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
        {error && !loaded ? (
          <div className="dlg-preview-empty" role="alert">{error}</div>
        ) : !loaded ? (
          <div className="dlg-preview-empty"><Loader2 className="spin" aria-hidden />正在加载文件…</div>
        ) : activeView === 'preview' ? (
          <iframe
            className="dlg-preview-frame"
            title={loaded.path}
            sandbox={iframeSandboxAttr()}
            referrerPolicy="no-referrer"
            srcDoc={srcDoc}
          />
        ) : (
          <pre className="dlg-preview-source"><code>{loaded.content}</code></pre>
        )}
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
