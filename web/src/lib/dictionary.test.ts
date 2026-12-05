import { describe, expect, it } from 'vitest';
import {
  DICTIONARY_ACCEPT,
  WIKTIONARY_ACCEPT,
  dictProgressLine,
  dictProgressRatio,
  dictStatusLine,
  pickDictionaryFiles,
  pickWiktionaryFile,
  wordnetStatusLine,
  type DictState,
} from '@/lib/dictionary';

// Seam under test: web/src/lib/dictionary.ts (file selection, accept filters,
// status & progress helpers across ECDICT, Wiktionary, and WordNet).
// Catches: selecting ECDICT .zip/.tar.gz/.tgz/.csv (+ optional .txt) or
// Wiktionary .jsonl/.jsonl.gz/.gz, rejecting unsupported picks, status formatting
// across upload/download/import/ready/failed states and import-count vs download-byte progress.
// Misses: DOM rendering, file dialog interaction, and XHR upload progress UI.
describe('dictionary upload file selection and status helpers', () => {
  it('accepts csv, txt, zip, tar.gz and tgz in the ECDICT file picker', () => {
    for (const ext of ['.csv', '.txt', '.zip', '.tar.gz', '.tgz']) {
      expect(DICTIONARY_ACCEPT).toContain(ext);
    }
    for (const ext of ['.jsonl', '.jsonl.gz', '.gz']) {
      expect(WIKTIONARY_ACCEPT).toContain(ext);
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

  it('picks Wiktionary .jsonl, .jsonl.gz, or .gz files', () => {
    const jsonl = { name: 'kaikki.org-dictionary-English.jsonl' };
    const gz = { name: 'raw-wiktextract-data.jsonl.gz' };
    const plainGz = { name: 'dump.GZ' };
    const bad = { name: 'ecdict.csv' };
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
