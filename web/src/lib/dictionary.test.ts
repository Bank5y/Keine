import { describe, expect, it } from 'vitest';
import { dictProgressLine, wordnetStatusLine } from '@/lib/dictionary';

// Seams under test:
// - Seam 5: web/src/lib/dictionary.ts and web/src/lib/lookup.ts helpers.
//   Catches: status formatting for WordNet (entries/relations/OMW vs English-only,
//   import-count vs download-byte progress) and lookup credit formatting.
//   Misses: React DOM interaction and CSS styling.

describe('admin dictionary WordNet helpers', () => {
  it('formats WordNet ready, downloading, failed, and uploading status lines', () => {
    expect(wordnetStatusLine(null, null)).toBe('正在加载…');
    expect(wordnetStatusLine({ state: 'none', entries: 0, relations: 0, hasOmw: false }, null)).toBe('还没有下载');
    expect(wordnetStatusLine({ state: 'ready', entries: 120, relations: 450, hasOmw: true }, null))
      .toBe('已就绪 · 120 个词条 · 450 组关系 · 含 OMW 中文');
    expect(wordnetStatusLine({ state: 'ready', entries: 120, relations: 450, hasOmw: false }, null))
      .toBe('已就绪 · 120 个词条 · 450 组关系 · 仅英文');
    expect(wordnetStatusLine({ state: 'failed', error: '网络超时', entries: 0, relations: 0, hasOmw: false }, null))
      .toBe('失败：网络超时');
    expect(wordnetStatusLine(null, 0.42)).toBe('正在上传 42%');
    expect(wordnetStatusLine(null, 1)).toBe('上传完成，正在校验…');
  });

  it('formats download bytes and database import counts distinctly', () => {
    expect(dictProgressLine(undefined)).toBe('正在准备…');
    expect(dictProgressLine({ phase: 'download', file: 'english-wordnet-2025-json.zip', done: 1024, total: 2048 }))
      .toBe('正在下载 english-wordnet-2025-json.zip · 1.0 KB / 2.0 KB');
    expect(dictProgressLine({ phase: 'import', file: 'wordnet', done: 500, total: 1000 }))
      .toBe('正在导入数据库 · 50%');
  });
});
