// The progress of a run as the analysis popover shows it (ADR 0008): the
// server sends each tool call as an activity with its kind, target and
// status; the words are made here.

export interface ToolActivity {
  id: string;
  kind: string;
  target?: string;
  status: 'running' | 'done' | 'failed';
  reason?: string;
  // a failed web call ran on the reader's own key
  ownKey?: boolean;
  // when it last changed, counted in the run's changes (set by track)
  seq?: number;
}

// track records an activity: a new call is added at the end, a known one
// takes its latest status; either way it is the run's latest change.
export function track(list: ToolActivity[], a: ToolActivity): ToolActivity[] {
  const seq = list.reduce((n, x) => Math.max(n, x.seq ?? 0), 0) + 1;
  const i = list.findIndex((x) => x.id === a.id);
  if (i < 0) return [...list, { ...a, seq }];
  const next = list.slice();
  next[i] = { ...a, seq };
  return next;
}

// note says why a web call failed, in place of the bare failure mark
export interface ProgressLine { text: string; running: boolean; failed: boolean; note?: string }

// the words of each kind: running, done, failed (with the target), and
// running for several at once
const words: Record<string, { running: string; done: string; failed: string; several: string }> = {
  read_lesson: { running: '正在查阅「%」', done: '查阅了「%」', failed: '没能查阅「%」', several: '正在查阅 # 处' },
  list_sections: { running: '正在查看「%」的目录', done: '查看了「%」的目录', failed: '没能查看「%」的目录', several: '正在查看 # 讲的目录' },
  search_course: { running: '正在课程里查找「%」', done: '在课程里查找了「%」', failed: '没能在课程里查找「%」', several: '正在课程里查找 # 项' },
  web_search: { running: '正在搜索「%」', done: '搜索了「%」', failed: '没能搜索「%」', several: '正在搜索 # 项' },
  web_fetch: { running: '正在读「%」', done: '读了「%」', failed: '没能读「%」', several: '正在读 # 个网页' },
  read_file: { running: '正在读取「%」', done: '读取了「%」', failed: '没能读取「%」', several: '正在读取 # 个文件' },
  write_file: { running: '正在写入「%」', done: '写入了「%」', failed: '没能写入「%」', several: '正在写入 # 个文件' },
  edit_file: { running: '正在修改「%」', done: '修改了「%」', failed: '没能修改「%」', several: '正在修改 # 个文件' },
};

// the failures of a web call that are the search service's, not the
// page's (ADR 0008): on the site's key the reader only hears that web
// search is unavailable; on their own key, why
const serviceReasons = new Set(['quota_exhausted', 'auth', 'unavailable', 'timeout', 'rate_limited', 'internal']);
const ownKeyNotes: Record<string, string> = { quota_exhausted: '你的搜索 key 余额不足', auth: '你的搜索 key 无效' };

// Why a web call failed when the page or the address was to blame, and
// why a lookup in the course found nothing.
const webNotes: Record<string, string> = {
  not_found: '找不到网页', unsupported_content: '内容读不出来', blocked_address: '不能访问这个地址',
};
const courseNotes: Record<string, string> = { not_found: '没找到', unsupported_content: '没有文字正文' };
const isWeb = (a: ToolActivity) => a.kind === 'web_search' || a.kind === 'web_fetch';
const serviceNote = (a: ToolActivity) => (a.ownKey && ownKeyNotes[a.reason ?? '']) || '联网搜索暂不可用';
const serviceFailed = (a: ToolActivity) => a.status === 'failed' && isWeb(a) && serviceReasons.has(a.reason ?? '');

function failureNote(a: ToolActivity): string | undefined {
  if (serviceFailed(a)) return serviceNote(a);
  return (isWeb(a) ? webNotes : courseNotes)[a.reason ?? ''];
}

// byChange is the list in the order its calls last changed (track's seq).
const byChange = (list: ToolActivity[]) => [...list].sort((x, y) => (x.seq ?? 0) - (y.seq ?? 0));

// webDown is what stays said while web search as a whole is out (ADR
// 0008): that it is unavailable, or why the reader's own key failed. It
// holds while the web call that ended last failed for the service; a
// page that could not be read is not the service's failure.
export function webDown(list: ToolActivity[]): string | undefined {
  const last = byChange(list).filter((a) => isWeb(a) && a.status !== 'running').at(-1);
  return last && serviceFailed(last) ? serviceNote(last) : undefined;
}
const general = { running: '正在查阅「%」', done: '查阅了「%」', failed: '没能查阅「%」', several: '正在查阅 # 项' };
const wordsOf = (kind: string) => words[kind] ?? general;

// progressLines is the list of what the run looked up: one line per call,
// except that calls of a kind running at once share one.
export function progressLines(list: ToolActivity[]): ProgressLine[] {
  const running = runningByKind(list);
  const merged = new Set<string>();
  const out: ProgressLine[] = [];
  for (const a of list) {
    if (a.status === 'running' && (running.get(a.kind) ?? 0) > 1) {
      if (merged.has(a.kind)) continue;
      merged.add(a.kind);
    }
    out.push(lineOf(a, running));
  }
  return out;
}

// runningByKind counts the calls running of each kind.
function runningByKind(list: ToolActivity[]): Map<string, number> {
  const out = new Map<string, number>();
  for (const a of list) if (a.status === 'running') out.set(a.kind, (out.get(a.kind) ?? 0) + 1);
  return out;
}

// Fallback phrasing when a file tool starts streaming before its path is decoded.
const untargetedWords: Record<string, { running: string; done: string; failed: string }> = {
  read_file: { running: '正在读取文件…', done: '读取了文件', failed: '没能读取文件' },
  write_file: { running: '正在写入文件…', done: '写入了文件', failed: '没能写入文件' },
  edit_file: { running: '正在修改文件…', done: '修改了文件', failed: '没能修改文件' },
};

// lineOf is the line of one call, or of all of its kind running with it.
function lineOf(a: ToolActivity, running: Map<string, number>): ProgressLine {
  const w = wordsOf(a.kind);
  const n = running.get(a.kind) ?? 0;
  if (a.status === 'running' && n > 1) return { text: w.several.replace('#', String(n)), running: true, failed: false };
  const note = a.status === 'failed' ? failureNote(a) : undefined;
  const fallback = !a.target ? untargetedWords[a.kind]?.[a.status] : undefined;
  const text = fallback ?? w[a.status].replace('%', a.target ?? '');
  return { text, running: a.status === 'running', failed: a.status === 'failed', ...(note ? { note } : {}) };
}

// currentLine is the one line the progress takes while the run looks
// things up (#182): the latest change. A failure flashes: once it has
// shown (settled), it counts as finished. After a finished call comes the
// latest started of those still running, and once none runs, what was
// done last.
export function currentLine(list: ToolActivity[], settled = false): ProgressLine | null {
  if (!list.length) return null;
  const running = runningByKind(list);
  const changed = byChange(list);
  const last = changed.at(-1)!;
  if (last.status === 'running' || (last.status === 'failed' && !settled)) return lineOf(last, running);
  const still = list.filter((a) => a.status === 'running').at(-1);
  const done = changed.filter((a) => a.status === 'done').at(-1);
  return lineOf(still ?? done ?? last, running);
}

// statusLine resolves the single fixed-height status row shown while a turn is
// working before reply text streams, so thinking, tool calls, and inter-step
// gaps transition in place without mounting extra rows that jump the layout.
export function statusLine(
  list: ToolActivity[],
  opts: { thinking?: boolean; hasLiveFiles?: boolean; fallback?: string; settled?: boolean } = {},
): ProgressLine | null {
  const cur = currentLine(list, opts.settled);
  if (cur && (cur.running || (cur.failed && !opts.settled))) return cur;
  if (opts.thinking) return { text: '正在思考…', running: true, failed: false };
  if (list.length > 0 || opts.hasLiveFiles) {
    return { text: '正在继续…', running: true, failed: false };
  }
  if (opts.fallback) return { text: opts.fallback, running: true, failed: false };
  return null;
}

// summary is the one line the progress folds into once the answer shows:
// how many lessons were read, how many searches made, how many failed.
export function summary(list: ToolActivity[]): string {
  const lessons = new Set<string>();
  const filesRead = new Set<string>();
  const filesChanged = new Set<string>();
  let searches = 0;
  let pages = 0;
  let failed = 0;
  for (const a of list) {
    if (a.status === 'failed') { failed++; continue; }
    if (a.status !== 'done') continue;
    // a read's target is the lesson's title, then the heading's after ' › '
    if (a.kind === 'read_lesson' || a.kind === 'list_sections') lessons.add((a.target ?? '').split(' › ')[0]);
    else if (a.kind === 'search_course' || a.kind === 'web_search') searches++;
    else if (a.kind === 'web_fetch') pages++;
    else if (a.kind === 'read_file') filesRead.add(a.target || a.id);
    else if (a.kind === 'write_file' || a.kind === 'edit_file') filesChanged.add(a.target || a.id);
  }
  const parts: string[] = [];
  if (lessons.size) parts.push(`查阅了 ${lessons.size} 讲`);
  if (searches) parts.push(`搜索 ${searches} 次`);
  if (pages) parts.push(`读了 ${pages} 个网页`);
  if (filesRead.size) parts.push(`读取了 ${filesRead.size} 个文件`);
  if (filesChanged.size) parts.push(`更新了 ${filesChanged.size} 个文件`);
  if (failed) parts.push(`${failed} 项失败`);
  return parts.join(' · ');
}
