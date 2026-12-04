export type ExplorationStorage = {
  usedBytes: number;
  quotaBytes: number;
  customQuotaBytes: number | null;
  defaultQuotaBytes: number;
  fileCount: number;
};

export type UserSort = 'default' | 'storage_desc' | 'storage_asc';

const KB = 1024;
const MB = 1024 * 1024;
const GB = 1024 * 1024 * 1024;

function trimDecimal(n: number): string {
  return Number.isInteger(n) ? String(n) : n.toFixed(1).replace(/\.0$/, '');
}

export function formatStorageBytes(bytes: number): string {
  const n = Math.max(0, bytes);
  if (n >= GB) return `${trimDecimal(n / GB)} GB`;
  if (n >= MB) return `${trimDecimal(n / MB)} MB`;
  if (n >= KB) return `${trimDecimal(n / KB)} KB`;
  return `${Math.round(n)} B`;
}

export function parseQuotaMB(input: string): number | null {
  const trimmed = input.trim();
  if (!trimmed) return null;
  const v = Number(trimmed);
  if (!Number.isFinite(v) || v < 0) return null;
  return Math.round(v * MB);
}

export function bytesToMBInput(bytes: number): string {
  const mb = Math.max(0, bytes) / MB;
  if (Number.isInteger(mb)) return String(mb);
  return String(Number(mb.toFixed(2)));
}

export function nextStorageSort(current: UserSort): UserSort {
  if (current === 'default') return 'storage_desc';
  if (current === 'storage_desc') return 'storage_asc';
  return 'default';
}

export function storageSortQuery(sort: UserSort): string {
  return sort === 'default' ? '' : `?sort=${sort}`;
}
