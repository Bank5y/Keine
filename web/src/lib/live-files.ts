// Live workspace file state machine for streaming write_file / edit_file tool
// calls within an in-progress dialogue turn.

export interface FileProgressEvent {
  callId: string;
  tool: string;
  path?: string;
  op?: string;
  append?: boolean;
  status: 'running' | 'done' | 'failed';
  delta?: string;
  content?: string;
  byteSize?: number;
  lines?: number;
  error?: string;
}

export interface LiveFile {
  // Stable key within a run: path once decoded, else callId (merged when path arrives).
  key: string;
  callId: string;
  tool: 'write_file' | 'edit_file';
  path: string;
  op: 'create' | 'update';
  append: boolean;
  status: 'running' | 'done' | 'failed';
  // Displayable content: accumulated live content for write_file, or the latest
  // complete snapshot for edit_file / done files.
  content: string;
  // Last committed complete content of this path in the current turn.
  baseContent: string;
  // Decoded stream buffer for the currently running write_file call.
  streamText: string;
  // Decoded new_text stream for the currently running edit_file call.
  patchText: string;
  // True once this entry holds a complete renderable snapshot (not partial text).
  hasSnapshot: boolean;
  byteSize: number;
  lines: number;
  patchBytes: number;
  patchLines: number;
  error?: string;
  seq: number;
}

const encoder = new TextEncoder();

export function utf8ByteLength(text: string): number {
  return text ? encoder.encode(text).length : 0;
}

export function countLines(text: string): number {
  if (!text) return 0;
  const trimmed = text.endsWith('\n') ? text.slice(0, -1) : text;
  if (!trimmed) return 1;
  let n = 1;
  for (let i = 0; i < trimmed.length; i++) {
    if (trimmed.charCodeAt(i) === 10) n++;
  }
  return n;
}

function normalizeOp(raw: string | undefined, tool: 'write_file' | 'edit_file', fallback: 'create' | 'update'): 'create' | 'update' {
  if (raw === 'create' || raw === 'update') return raw;
  if (tool === 'edit_file') return 'update';
  return fallback;
}

export function stepLiveFiles(list: LiveFile[], e: FileProgressEvent): LiveFile[] {
  const tool: 'write_file' | 'edit_file' = e.tool === 'edit_file' ? 'edit_file' : 'write_file';
  const seq = list.reduce((n, f) => Math.max(n, f.seq), 0) + 1;
  const path = e.path?.trim() ?? '';

  const byCallIdx = e.callId ? list.findIndex((f) => f.callId === e.callId) : -1;
  const byPathIdx = path ? list.findIndex((f) => f.path === path) : -1;

  // Locate target entry, merging a temporary pathless call entry into an existing
  // file entry once its path is decoded.
  let next = list.slice();
  let idx = -1;
  let cur: LiveFile | null = null;
  let isNewCall = false;

  if (byCallIdx >= 0 && byPathIdx >= 0 && byCallIdx !== byPathIdx) {
    const temp = list[byCallIdx];
    const existing = list[byPathIdx];
    const baseContent = existing.hasSnapshot ? existing.content : existing.baseContent;
    cur = {
      ...existing,
      callId: temp.callId,
      tool,
      append: temp.append,
      baseContent,
      streamText: temp.streamText,
      patchText: temp.patchText,
      hasSnapshot: existing.hasSnapshot,
      error: undefined,
    };
    next.splice(byCallIdx, 1);
    idx = byCallIdx < byPathIdx ? byPathIdx - 1 : byPathIdx;
  } else if (byCallIdx >= 0) {
    idx = byCallIdx;
    cur = list[byCallIdx];
  } else if (byPathIdx >= 0) {
    idx = byPathIdx;
    const existing = list[byPathIdx];
    const baseContent = existing.hasSnapshot ? existing.content : existing.baseContent;
    cur = {
      ...existing,
      callId: e.callId || existing.callId,
      tool,
      baseContent,
      streamText: '',
      patchText: '',
      patchBytes: 0,
      patchLines: 0,
      error: undefined,
    };
    isNewCall = true;
  } else {
    isNewCall = true;
  }

  const resolvedPath = path || cur?.path || '';
  const key = resolvedPath || e.callId || `file-${seq}`;
  const append = tool === 'write_file' ? (isNewCall ? !!e.append : (cur?.append ?? false) || !!e.append) : false;
  const op = normalizeOp(e.op, tool, cur?.op ?? (tool === 'edit_file' ? 'update' : 'create'));
  const baseContent = cur?.baseContent ?? '';
  const hasSnapshot = cur?.hasSnapshot ?? false;

  let updated: LiveFile;

  if (e.status === 'running') {
    if (tool === 'write_file') {
      const streamText = (isNewCall ? '' : (cur?.streamText ?? '')) + (e.delta ?? '');
      const content = append && baseContent ? baseContent + streamText : streamText;
      const byteSize = content ? utf8ByteLength(content) : (e.byteSize ?? cur?.byteSize ?? 0);
      const lines = content ? countLines(content) : (e.lines ?? cur?.lines ?? 0);
      updated = {
        key,
        callId: e.callId || cur?.callId || key,
        tool,
        path: resolvedPath,
        op,
        append,
        status: 'running',
        content,
        baseContent,
        streamText,
        patchText: '',
        hasSnapshot,
        byteSize,
        lines,
        patchBytes: 0,
        patchLines: 0,
        seq,
      };
    } else {
      const patchText = (isNewCall ? '' : (cur?.patchText ?? '')) + (e.delta ?? '');
      const patchBytes = patchText ? utf8ByteLength(patchText) : (e.byteSize ?? cur?.patchBytes ?? 0);
      const patchLines = patchText ? countLines(patchText) : (e.lines ?? cur?.patchLines ?? 0);
      updated = {
        key,
        callId: e.callId || cur?.callId || key,
        tool,
        path: resolvedPath,
        op: 'update',
        append: false,
        status: 'running',
        content: baseContent,
        baseContent,
        streamText: '',
        patchText,
        hasSnapshot,
        byteSize: hasSnapshot ? utf8ByteLength(baseContent) : 0,
        lines: hasSnapshot ? countLines(baseContent) : 0,
        patchBytes,
        patchLines,
        seq,
      };
    }
  } else if (e.status === 'done') {
    const finalContent = e.content ?? (tool === 'write_file' ? (cur?.content ?? '') : baseContent);
    const byteSize = e.byteSize ?? utf8ByteLength(finalContent);
    const lines = e.lines ?? countLines(finalContent);
    updated = {
      key,
      callId: e.callId || cur?.callId || key,
      tool,
      path: resolvedPath,
      op,
      append,
      status: 'done',
      content: finalContent,
      baseContent: finalContent,
      streamText: '',
      patchText: '',
      hasSnapshot: true,
      byteSize,
      lines,
      patchBytes: 0,
      patchLines: 0,
      seq,
    };
  } else {
    // status === 'failed': preserve any earlier committed snapshot cleanly.
    updated = {
      key,
      callId: e.callId || cur?.callId || key,
      tool,
      path: resolvedPath,
      op,
      append,
      status: 'failed',
      content: baseContent,
      baseContent,
      streamText: '',
      patchText: '',
      hasSnapshot,
      byteSize: hasSnapshot ? utf8ByteLength(baseContent) : (cur?.byteSize ?? 0),
      lines: hasSnapshot ? countLines(baseContent) : (cur?.lines ?? 0),
      patchBytes: 0,
      patchLines: 0,
      ...(e.error ? { error: e.error } : {}),
      seq,
    };
  }

  if (idx >= 0) {
    next[idx] = updated;
  } else {
    next.push(updated);
  }
  return next;
}

// latestStreamingFile returns the most recently updated actively streaming file
// that has enough signal (path or content/patch) to open in the live Canvas pane.
export function latestStreamingFile(files: LiveFile[]): LiveFile | null {
  let picked: LiveFile | null = null;
  for (const f of files) {
    if (f.status !== 'running') continue;
    if (!f.path && !f.content && !f.patchText) continue;
    if (!picked || f.seq > picked.seq) picked = f;
  }
  return picked;
}

export function findLiveFile(files: LiveFile[], keyOrPath: string | null | undefined): LiveFile | null {
  if (!keyOrPath) return null;
  return files.find((f) => f.key === keyOrPath || (f.path !== '' && f.path === keyOrPath)) ?? null;
}
