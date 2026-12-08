import { useRef, useState, type MutableRefObject } from 'react';
import { AlertCircle, Code2, Copy, Download, Eye, FileCode2, Loader2 } from 'lucide-react';
import { toast } from 'sonner';
import { triggerFileDownload } from '@/components/file-preview-pane';
import { Dialog } from '@/components/ui/dialog';
import { ApiError } from '@/lib/api';
import { formatFileSize, getExplorationFile, type ExplorationFile, type TurnFile } from '@/lib/explorations';
import { isPreviewable } from '@/lib/file-preview';
import type { LiveFile } from '@/lib/live-files';
import { cn } from '@/lib/utils';

// TurnFiles renders compact cards for virtual workspace files created or
// updated in a dialogue turn (#295, #296): open in preview/source pane, copy,
// and download.
export function TurnFiles({
  expId,
  files,
  activeFileId,
  onOpenFile,
  cache: externalCache,
}: {
  expId: number;
  files?: TurnFile[];
  activeFileId?: number | null;
  onOpenFile?: (f: TurnFile) => void;
  cache?: MutableRefObject<Map<number, ExplorationFile>>;
}) {
  const ownCache = useRef<Map<number, ExplorationFile>>(new Map());
  const cache = externalCache ?? ownCache;
  const [loadingId, setLoadingId] = useState<number | null>(null);
  const [viewing, setViewing] = useState<ExplorationFile | null>(null);

  if (!files || files.length === 0) return null;

  const load = async (f: TurnFile): Promise<ExplorationFile | null> => {
    const cached = cache.current.get(f.id);
    if (cached) return cached;
    setLoadingId(f.id);
    try {
      const full = await getExplorationFile(expId, f.id);
      cache.current.set(f.id, full);
      return full;
    } catch (ex: unknown) {
      toast.error(ex instanceof ApiError ? ex.message : '读取文件内容失败');
      return null;
    } finally {
      setLoadingId((cur) => (cur === f.id ? null : cur));
    }
  };

  const openFile = async (f: TurnFile) => {
    if (onOpenFile) {
      onOpenFile(f);
      return;
    }
    const full = await load(f);
    if (full) setViewing(full);
  };

  const copyContent = async (path: string, content: string) => {
    try {
      await navigator.clipboard?.writeText(content);
      toast.success(`已复制 ${path}`);
    } catch {
      toast.error('复制失败');
    }
  };

  const copyFile = async (f: TurnFile) => {
    const full = await load(f);
    if (full) await copyContent(f.path, full.content);
  };

  const downloadFile = async (f: TurnFile) => {
    const full = await load(f);
    if (!full) return;
    triggerFileDownload(f.path, full.content);
  };

  return (
    <div className="dlg-files" aria-label="本轮生成的文件">
      {files.map((f) => {
        const busy = loadingId === f.id;
        const previewable = isPreviewable(f.path);
        const active = activeFileId === f.id;
        return (
          <div key={f.id} className={cn('dlg-file-card', active && 'active')}>
            <button
              type="button"
              className="dlg-file-info"
              disabled={busy}
              onClick={() => void openFile(f)}
              title={previewable ? `预览 ${f.path}` : `查看 ${f.path} 源码`}
            >
              <FileCode2 className="dlg-file-icon" aria-hidden />
              <div className="dlg-file-meta">
                <div className="dlg-file-head">
                  <span className="dlg-file-path" title={f.path}>{f.path}</span>
                  <span className="dlg-file-op">{f.op === 'update' ? '已更新' : '新建'}</span>
                </div>
                <span className="dlg-file-size">{formatFileSize(f.byteSize)} · {f.lines} 行</span>
              </div>
            </button>
            <div className="dlg-file-acts">
              <button
                type="button"
                className={cn(previewable && 'primary')}
                disabled={busy}
                onClick={() => void openFile(f)}
                title={previewable ? '打开预览' : '查看源码'}
              >
                {busy ? <Loader2 className="spin" aria-hidden /> : previewable ? <Eye aria-hidden /> : <Code2 aria-hidden />}
                <span>{previewable ? '预览' : '源码'}</span>
              </button>
              <button type="button" disabled={busy} onClick={() => void copyFile(f)} aria-label={`复制 ${f.path}`} title="复制内容">
                <Copy aria-hidden />
              </button>
              <button type="button" disabled={busy} onClick={() => void downloadFile(f)} aria-label={`下载 ${f.path}`} title="下载文件">
                <Download aria-hidden />
              </button>
            </div>
          </div>
        );
      })}
      {!onOpenFile ? (
        <Dialog
          open={!!viewing}
          onOpenChange={(o) => { if (!o) setViewing(null); }}
          title={viewing ? `${viewing.path}（${formatFileSize(viewing.byteSize)} · ${viewing.lines} 行）` : ''}
          wide
        >
          {viewing ? (
            <div className="dlg-file-dialog">
              <div className="dlg-file-dialog-acts">
                <button type="button" onClick={() => void copyContent(viewing.path, viewing.content)}>
                  <Copy aria-hidden />复制
                </button>
                <button type="button" onClick={() => void downloadFile(viewing)}>
                  <Download aria-hidden />下载
                </button>
              </div>
              <pre className="dlg-file-source"><code>{viewing.content}</code></pre>
            </div>
          ) : null}
        </Dialog>
      ) : null}
    </div>
  );
}

export function liveFileActionLabel(f: LiveFile): string {
  if (f.status === 'running') {
    if (f.tool === 'edit_file') return '正在修改';
    if (f.append) return '正在追加';
    return f.op === 'update' ? '正在更新' : '正在创建';
  }
  if (f.status === 'done') {
    return f.op === 'update' ? '已更新' : '新建';
  }
  return f.tool === 'edit_file' ? '修改未完成' : '写入未完成';
}

export function liveFileMetaText(f: LiveFile): string {
  if (f.status === 'running') {
    if (f.tool === 'edit_file') {
      if (f.patchBytes > 0) return `已生成变更 ${formatFileSize(f.patchBytes)} · ${f.patchLines} 行`;
      return '正在定位修改位置…';
    }
    if (f.byteSize > 0) return `已生成 ${formatFileSize(f.byteSize)} · ${f.lines} 行`;
    return f.path ? '正在写入内容…' : '准备写入文件…';
  }
  if (f.status === 'done') {
    return `${formatFileSize(f.byteSize)} · ${f.lines} 行`;
  }
  if (f.error) return f.error;
  return f.hasSnapshot ? `已保留上一版（${formatFileSize(f.byteSize)} · ${f.lines} 行）` : '未能写入此文件';
}

// LiveFiles renders in-progress, just-completed, or failed file cards inside an
// active turn (Asking) while the model streams write_file / edit_file calls.
export function LiveFiles({
  files,
  activeKey,
  onOpenFile,
}: {
  files?: LiveFile[];
  activeKey?: string | null;
  onOpenFile?: (f: LiveFile) => void;
}) {
  if (!files || files.length === 0) return null;

  const copyLive = async (f: LiveFile) => {
    if (!f.hasSnapshot) return;
    try {
      await navigator.clipboard?.writeText(f.content);
      toast.success(`已复制 ${f.path || '文件'}`);
    } catch {
      toast.error('复制失败');
    }
  };

  return (
    <div className="dlg-files" aria-label="本轮处理中的文件">
      {files.map((f) => {
        const running = f.status === 'running';
        const done = f.status === 'done';
        const failed = f.status === 'failed';
        const previewable = !!f.path && isPreviewable(f.path);
        const active = !!activeKey && (activeKey === f.key || (!!f.path && activeKey === f.path));
        const canOpen = !!onOpenFile && (running || done || f.hasSnapshot);
        const opLabel = liveFileActionLabel(f);
        const metaText = liveFileMetaText(f);

        return (
          <div
            key={f.key}
            className={cn('dlg-file-card', running && 'live', failed && 'failed', active && 'active')}
            aria-busy={running || undefined}
          >
            <button
              type="button"
              className="dlg-file-info"
              disabled={!canOpen}
              onClick={() => { if (canOpen) onOpenFile?.(f); }}
              title={
                running
                  ? `实时查看 ${f.path || '文件'}`
                  : previewable
                    ? `预览 ${f.path}`
                    : `查看 ${f.path || '文件'} 源码`
              }
            >
              {running ? (
                <Loader2 className="dlg-file-icon spin live" aria-hidden />
              ) : failed ? (
                <AlertCircle className="dlg-file-icon failed" aria-hidden />
              ) : (
                <FileCode2 className="dlg-file-icon" aria-hidden />
              )}
              <div className="dlg-file-meta">
                <div className="dlg-file-head">
                  {f.path ? (
                    <span className="dlg-file-path" title={f.path}>{f.path}</span>
                  ) : (
                    <span className="dlg-file-skel" aria-label="正在解析文件名" />
                  )}
                  <span className={cn('dlg-file-op', running && 'live', failed && 'failed')}>
                    {running ? <span className="dlg-file-op-dot" aria-hidden /> : null}
                    {opLabel}
                  </span>
                </div>
                <span className={cn('dlg-file-size', failed && 'failed')} title={metaText}>{metaText}</span>
              </div>
            </button>

            <div className="dlg-file-acts">
              {running && canOpen ? (
                <button
                  type="button"
                  className="primary"
                  onClick={() => onOpenFile?.(f)}
                  title="在侧栏实时查看生成过程"
                >
                  <Code2 aria-hidden />
                  <span>{active ? '查看中' : '实时查看'}</span>
                </button>
              ) : null}

              {done ? (
                <>
                  {canOpen ? (
                    <button
                      type="button"
                      className={cn(previewable && 'primary')}
                      onClick={() => onOpenFile?.(f)}
                      title={previewable ? '打开预览' : '查看源码'}
                    >
                      {previewable ? <Eye aria-hidden /> : <Code2 aria-hidden />}
                      <span>{previewable ? '预览' : '源码'}</span>
                    </button>
                  ) : null}
                  {f.hasSnapshot ? (
                    <>
                      <button type="button" onClick={() => void copyLive(f)} aria-label={`复制 ${f.path}`} title="复制内容">
                        <Copy aria-hidden />
                      </button>
                      <button type="button" onClick={() => triggerFileDownload(f.path || 'file.txt', f.content)} aria-label={`下载 ${f.path}`} title="下载文件">
                        <Download aria-hidden />
                      </button>
                    </>
                  ) : null}
                </>
              ) : null}

              {failed && f.hasSnapshot && canOpen ? (
                <button
                  type="button"
                  onClick={() => onOpenFile?.(f)}
                  title="查看上一版本"
                >
                  {previewable ? <Eye aria-hidden /> : <Code2 aria-hidden />}
                  <span>上一版</span>
                </button>
              ) : null}
            </div>
          </div>
        );
      })}
    </div>
  );
}
