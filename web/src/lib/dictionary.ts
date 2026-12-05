import { formatBytes } from '@/lib/storage';

// Accepted file extensions and MIME types for manual ECDICT upload.
export const DICTIONARY_ACCEPT =
  '.csv,.txt,.zip,.tar.gz,.tgz,text/csv,text/plain,application/zip,application/x-zip-compressed,application/gzip,application/x-gzip';

// Accepted file extensions and MIME types for manual Wiktionary upload.
export const WIKTIONARY_ACCEPT =
  '.jsonl,.gz,.jsonl.gz,application/gzip,application/x-gzip,application/json,text/plain';

// DictProgress is how far a download or import under way has come (bytes for
// download or ECDICT/Wiktionary import; entry counts for WordNet database import).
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

export interface WordNetState {
  state: 'none' | 'downloading' | 'ready' | 'failed';
  error?: string;
  entries: number;
  relations: number;
  hasOmw: boolean;
  progress?: DictProgress;
}

export function dictProgressLine(p: DictProgress | undefined): string {
  if (!p) return '正在准备…';
  if (p.phase === 'download') {
    const amount = p.total > 0 ? `${formatBytes(p.done)} / ${formatBytes(p.total)}` : formatBytes(p.done);
    return `正在下载 ${p.file} · ${amount}`;
  }
  if (p.total > 0) return `正在导入数据库 · ${Math.round((p.done / p.total) * 100)}%`;
  return `正在导入数据库 · ${p.file === 'wordnet' ? `${p.done.toLocaleString('zh-CN')} 条` : formatBytes(p.done)}`;
}

export function dictProgressRatio(st: DictState | WordNetState | null, sending: number | null): number | null {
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

export function wordnetStatusLine(st: WordNetState | null, sending: number | null): string {
  if (sending !== null) return sending < 1 ? `正在上传 ${Math.round(sending * 100)}%` : '上传完成，正在校验…';
  if (!st) return '正在加载…';
  if (st.state === 'ready') {
    return `已就绪 · ${st.entries.toLocaleString('zh-CN')} 个词条 · ${st.relations.toLocaleString('zh-CN')} 组关系 · ${st.hasOmw ? '含 OMW 中文' : '仅英文'}`;
  }
  if (st.state === 'downloading') return dictProgressLine(st.progress);
  if (st.state === 'failed') return `失败：${st.error || '未知原因'}`;
  return '还没有下载';
}

function isArchiveName(name: string): boolean {
  const lower = name.toLowerCase();
  return lower.endsWith('.zip') || lower.endsWith('.tar.gz') || lower.endsWith('.tgz');
}

// pickDictionaryFiles maps picked files to the multipart fields expected by
// POST /api/admin/dictionary/upload: a single .zip/.tar.gz/.tgz archive or
// .csv file as "entries", plus an optional .txt file as "lemmas".
export function pickDictionaryFiles<T extends { name: string }>(picked: readonly T[]): Record<string, T> | null {
  const entries =
    picked.find((f) => isArchiveName(f.name)) ??
    picked.find((f) => f.name.toLowerCase().endsWith('.csv'));
  if (!entries) return null;
  const lemmas = picked.find((f) => f.name.toLowerCase().endsWith('.txt'));
  return lemmas ? { entries, lemmas } : { entries };
}

export function pickWiktionaryFile<T extends { name: string }>(picked: readonly T[]): T | null {
  return picked.find((f) => {
    const name = f.name.toLowerCase();
    return name.endsWith('.jsonl') || name.endsWith('.jsonl.gz') || name.endsWith('.gz');
  }) ?? null;
}
