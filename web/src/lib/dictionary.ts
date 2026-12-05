import { formatBytes } from '@/lib/storage';

// DictProgress is how far a download or import under way has come (bytes of file;
// total 0: not known).
export interface DictProgress {
  phase: 'download' | 'import';
  file: string;
  done: number;
  total: number;
}

export interface DictState {
  state: 'none' | 'downloading' | 'ready' | 'failed';
  error?: string;
  entries: number;
  progress?: DictProgress;
}

export function dictProgressLine(p: DictProgress | undefined): string {
  if (!p) return '正在准备…';
  const amount = p.total > 0 ? `${formatBytes(p.done)} / ${formatBytes(p.total)}` : formatBytes(p.done);
  return p.phase === 'download' ? `正在下载 ${p.file} · ${amount}` : `正在导入数据库 · ${p.total > 0 ? `${Math.round((p.done / p.total) * 100)}%` : amount}`;
}

export function dictProgressRatio(st: DictState | null, sending: number | null): number | null {
  if (sending !== null) return sending;
  const p = st?.state === 'downloading' ? st.progress : undefined;
  return p && p.total > 0 ? Math.min(p.done / p.total, 1) : null;
}

export function dictStatusLine(st: DictState | null, sending: number | null): string {
  if (sending !== null) return sending < 1 ? `正在上传 ${Math.round(sending * 100)}%` : '上传完成，正在校验…';
  if (!st) return '正在加载…';
  if (st.state === 'ready') return `已就绪 · ${st.entries.toLocaleString('zh-CN')} 个词条`;
  if (st.state === 'downloading') return dictProgressLine(st.progress);
  if (st.state === 'failed') return `失败：${st.error || '未知原因'}`;
  return '还没有下载';
}

export function pickEcdictFiles(list: FileList | File[] | null): Record<string, File> | null {
  const picked = Array.from(list ?? []);
  const entries = picked.find((f) => f.name.toLowerCase().endsWith('.csv'));
  if (!entries) return null;
  const lemmas = picked.find((f) => f.name.toLowerCase().endsWith('.txt'));
  return lemmas ? { entries, lemmas } : { entries };
}

export function pickWiktionaryFile(list: FileList | File[] | null): File | null {
  const picked = Array.from(list ?? []);
  return picked.find((f) => {
    const name = f.name.toLowerCase();
    return name.endsWith('.jsonl') || name.endsWith('.jsonl.gz') || name.endsWith('.gz');
  }) ?? null;
}
