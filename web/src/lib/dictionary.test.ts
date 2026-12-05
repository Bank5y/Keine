import { describe, expect, it } from 'vitest';
import { DICTIONARY_ACCEPT, pickDictionaryFiles } from '@/lib/dictionary';

// Seam under test: web/src/lib/dictionary.ts (pickDictionaryFiles & DICTIONARY_ACCEPT).
// Catches: selecting single .zip/.tar.gz/.tgz archives or .csv (+ optional .txt)
// into multipart upload fields, rejecting unsupported/.txt-only picks, and
// keeping the <input accept> list aligned with supported extensions.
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
