// Accepted file extensions and MIME types for manual ECDICT upload.
export const DICTIONARY_ACCEPT =
  '.csv,.txt,.zip,.tar.gz,.tgz,text/csv,text/plain,application/zip,application/x-zip-compressed,application/gzip,application/x-gzip';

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
