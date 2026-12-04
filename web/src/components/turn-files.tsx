import { useRef, useState } from 'react';
import { Code2, Copy, Download, FileCode2, Loader2 } from 'lucide-react';
import { toast } from 'sonner';
import { Dialog } from '@/components/ui/dialog';
import { ApiError } from '@/lib/api';
import { fileBaseName, formatFileSize, getExplorationFile, type ExplorationFile, type TurnFile } from '@/lib/explorations';

// TurnFiles renders compact cards for virtual workspace files created or
// updated in a dialogue turn (#295): view source, copy, and download.
export function TurnFiles({ expId, files }: { expId: number; files?: TurnFile[] }) {
  const cache = useRef<Map<number, ExplorationFile>>(new Map());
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

  const viewSource = async (f: TurnFile) => {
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
    const blob = new Blob([full.content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = fileBaseName(f.path);
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="dlg-files" aria-label="本轮生成的文件">
      {files.map((f) => {
        const busy = loadingId === f.id;
        return (
          <div key={f.id} className="dlg-file-card">
            <div className="dlg-file-info">
              <FileCode2 className="dlg-file-icon" aria-hidden />
              <div className="dlg-file-meta">
                <div className="dlg-file-head">
                  <span className="dlg-file-path" title={f.path}>{f.path}</span>
                  <span className="dlg-file-op">{f.op === 'update' ? '已更新' : '新建'}</span>
                </div>
                <span className="dlg-file-size">{formatFileSize(f.byteSize)} · {f.lines} 行</span>
              </div>
            </div>
            <div className="dlg-file-acts">
              <button type="button" disabled={busy} onClick={() => void viewSource(f)} title="查看源码">
                {busy ? <Loader2 className="spin" aria-hidden /> : <Code2 aria-hidden />}
                <span>源码</span>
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
    </div>
  );
}
