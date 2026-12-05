import { describe, expect, it } from 'vitest';
import {
  dictProgressRatio,
  dictStatusLine,
  pickEcdictFiles,
  pickWiktionaryFile,
  type DictState,
} from '@/lib/dictionary';

// Seam under test (Slice 4): dictionary admin UI helpers (file selection, status lines, progress).
// Catches: .jsonl / .jsonl.gz / .gz file matching, ECDICT .csv/.txt matching, status and progress text/ratio.
// Misses: live React DOM rendering and XHR multipart requests.

describe('admin dictionary helpers', () => {
  it('picks ECDICT entries and optional lemmas by extension', () => {
    const csv = { name: 'ECDICT.CSV' } as File;
    const txt = { name: 'lemma.en.txt' } as File;
    expect(pickEcdictFiles([txt])).toBeNull();
    expect(pickEcdictFiles([csv])).toEqual({ entries: csv });
    expect(pickEcdictFiles([csv, txt])).toEqual({ entries: csv, lemmas: txt });
  });

  it('picks Wiktionary .jsonl, .jsonl.gz, or .gz files', () => {
    const jsonl = { name: 'kaikki.org-dictionary-English.jsonl' } as File;
    const gz = { name: 'raw-wiktextract-data.jsonl.gz' } as File;
    const plainGz = { name: 'dump.GZ' } as File;
    const bad = { name: 'ecdict.csv' } as File;
    expect(pickWiktionaryFile([bad])).toBeNull();
    expect(pickWiktionaryFile([jsonl])).toBe(jsonl);
    expect(pickWiktionaryFile([gz])).toBe(gz);
    expect(pickWiktionaryFile([plainGz])).toBe(plainGz);
  });

  it('formats status line and progress ratio across upload, download, import, ready and failed states', () => {
    expect(dictStatusLine(null, null)).toBe('正在加载…');
    expect(dictStatusLine({ state: 'none', entries: 0 }, null)).toBe('还没有下载');
    expect(dictStatusLine({ state: 'ready', entries: 1234 }, null)).toBe('已就绪 · 1,234 个词条');
    expect(dictStatusLine({ state: 'failed', error: '网络超时', entries: 0 }, null)).toBe('失败：网络超时');

    expect(dictStatusLine({ state: 'none', entries: 0 }, 0.42)).toBe('正在上传 42%');
    expect(dictStatusLine({ state: 'none', entries: 0 }, 1)).toBe('上传完成，正在校验…');
    expect(dictProgressRatio({ state: 'none', entries: 0 }, 0.42)).toBe(0.42);

    const downloading: DictState = {
      state: 'downloading',
      entries: 0,
      progress: { phase: 'download', file: 'raw-wiktextract-data.jsonl.gz', done: 512, total: 1024 },
    };
    expect(dictStatusLine(downloading, null)).toBe('正在下载 raw-wiktextract-data.jsonl.gz · 512 B / 1.0 KB');
    expect(dictProgressRatio(downloading, null)).toBe(0.5);

    const importing: DictState = {
      state: 'downloading',
      entries: 0,
      progress: { phase: 'import', file: 'wiktionary.jsonl.gz', done: 3, total: 4 },
    };
    expect(dictStatusLine(importing, null)).toBe('正在导入数据库 · 75%');
    expect(dictProgressRatio(importing, null)).toBe(0.75);
  });
});
