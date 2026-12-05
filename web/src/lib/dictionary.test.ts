import { describe, expect, it } from 'vitest';
import { DICTIONARY_ACCEPT, dictProgressLine, pickDictionaryFiles, wordnetStatusLine } from '@/lib/dictionary';

// Seam under test: web/src/lib/dictionary.ts (pickDictionaryFiles,
// DICTIONARY_ACCEPT, dictProgressLine, and wordnetStatusLine).
// Catches: selecting single .zip/.tar.gz/.tgz archives or .csv (+ optional .txt)
// into multipart upload fields, rejecting unsupported/.txt-only picks,
// status formatting for WordNet (entries/relations/OMW vs English-only,
// import-count vs download-byte progress).
// Misses: DOM rendering, file dialog interaction, and XHR upload progress UI.
describe('dictionary upload file selection', () => {
  it('accepts csv, txt, zip, tar.gz and tgz in the file picker', () => {
    for (const ext of ['.csv', '.txt', '.zip', '.tar.gz', '.tgz']) {
      expect(DICTIONARY_ACCEPT).toContain(ext);
    }
  });

  it('picks a single .zip, .tar.gz, or .tgz archive as entries without requiring .txt', () => {
    const zip = { name: 'ECDICT-1.0.28.zip' };
    expect(pickDictionaryFiles([zip])).toEqual({ entries: zip });

    const tarGz = { name: 'ECDICT-1.0.28.tar.gz' };
    expect(pickDictionaryFiles([tarGz])).toEqual({ entries: tarGz });

    const tgz = { name: 'ecdict.TGZ' };
    expect(pickDictionaryFiles([tgz])).toEqual({ entries: tgz });
  });

  it('picks .csv alone or paired with .txt lemmas', () => {
    const csv = { name: 'ecdict.csv' };
    const txt = { name: 'lemma.en.txt' };
    expect(pickDictionaryFiles([csv])).toEqual({ entries: csv });
    expect(pickDictionaryFiles([txt, csv])).toEqual({ entries: csv, lemmas: txt });
  });

  it('prefers an archive over .csv if both are selected and pairs optional .txt', () => {
    const zip = { name: 'ECDICT-1.0.28.zip' };
    const csv = { name: 'other.csv' };
    const txt = { name: 'lemma.en.txt' };
    expect(pickDictionaryFiles([csv, zip, txt])).toEqual({ entries: zip, lemmas: txt });
  });

  it('returns null when no archive or .csv is present', () => {
    expect(pickDictionaryFiles([])).toBeNull();
    expect(pickDictionaryFiles([{ name: 'lemma.en.txt' }])).toBeNull();
    expect(pickDictionaryFiles([{ name: 'ecdict.mdx' }, { name: 'ecdict-sqlite-28.db' }])).toBeNull();
  });
});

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
