import { api, ApiError } from '@/lib/api';

// An exploration is an analysis the reader pinned (ADR 0007): a stretch of
// the lesson text, placed like an annotation by its quote and the text
// around it, with the head of its exploration document. Only the reader
// sees it.

export interface TextRange { start: number; end: number }

export interface Exploration {
  id: number;
  quote: string;
  prefix: string;
  suffix: string;
  state: 'attached' | 'pending' | 'excerpt';
  title: string;
  // the document's one sentence, which the card shows
  concept: string;
  // made on a paper's translation: its translated words there; '' otherwise
  translated?: string;
  // where the quote sits in the lesson text as it is now, counted in
  // non-whitespace characters like an annotation's
  range: TextRange | null;
  // how many nodes its dialogue has besides the main one (#137)
  nodes: number;
  createdAt: string;
}

const overlaps = (a: TextRange, b: TextRange) => a.start < b.end && b.start < a.end;

// overlapping is the exploration a selection shares text with, which
// keeps it from being analyzed (a stretch of text belongs to one
// exploration at most). It only greys 分析 out: the server decides.
export function overlapping(sel: TextRange | null, list: Exploration[]): Exploration | null {
  if (!sel) return null;
  return list.find((e) => e.range && overlaps(e.range, sel)) ?? null;
}

// what 分析 says when the selection overlaps an exploration
export const OVERLAP_TEXT = '这段文字已有探索';

// Place is the text a reader annotates and analyses: a lesson of a course,
// or a paper (#253).
export type Place = { courseId: number; lessonId: number } | { paperId: number };
// placePath is the API address of a place's text, which its annotations,
// analysis and explorations hang under.
export const placePath = (p: Place) => ('paperId' in p ? `/api/papers/${p.paperId}` : `/api/courses/${p.courseId}/lessons/${p.lessonId}`);

// listExplorations is the reader's explorations shown in the text.
export const listExplorations = (p: Place) =>
  api<{ explorations: Exploration[] }>('GET', placePath(p) + '/explorations').then((r) => r.explorations);

// ---- the text's list of explorations (#286) ----

// Why an exploration in the list is not on the page as it shows: its text
// changed since (原文已变化), or it was made on the other text of a paper,
// the translation or the original, which the view does not show.
export type OffPage = '原文已变化' | '在译文上' | '在原文上';

// A row of the list: the exploration, and why it is not on the page (null
// when it is).
export interface ListedExploration { e: Exploration; off: OffPage | null }

// listedExplorations orders the text's explorations for its list: those on
// the page in the order of the text, then those that are not, each saying
// why. shows tells whether the view shows the text the exploration was
// made on; placed, whether it was found in that text, null while the text
// is not yet laid out (nothing is said to have changed until it is).
export function listedExplorations(all: Exploration[], shows: (e: Exploration) => boolean, placed: ((id: number) => boolean) | null): ListedExploration[] {
  const offOf = (e: Exploration): OffPage | null => {
    if (!shows(e)) return e.translated ? '在译文上' : '在原文上';
    return placed && !placed(e.id) ? '原文已变化' : null;
  };
  const rows = all.map((e) => ({ e, off: offOf(e) }));
  const byText = (a: ListedExploration, b: ListedExploration) => (a.e.range?.start ?? Infinity) - (b.e.range?.start ?? Infinity);
  return [...rows.filter((r) => !r.off).sort(byText), ...rows.filter((r) => r.off).sort(byText)];
}

// pinAnalysis keeps the reader's finished analysis, named by the ID its
// done event gave, as an exploration.
export const pinAnalysis = (p: Place, analysisId: string) =>
  api<Exploration>('POST', placePath(p) + '/explorations', { analysisId });

// ---- one exploration whole: its document and its dialogue (#134) ----

export type NodeKind = 'main' | 'child' | 'branch' | 'divergent';

// a selection (选段); one quoted in the words of a question on a wide
// screen also says where it came from: the turn, and where in its reply
// as the reader saw it (characters of the reply as shown), for its tag
export interface Attachment { kind: 'selection'; text: string; turn?: number; start?: number; end?: number }
export interface Question { text: string; attachments: Attachment[] }

// why a reply stops short; absent when it is whole
export type Interruption = 'credits_exhausted' | 'timeout' | 'truncated' | 'failed';

export interface TurnFile {
  id: number;
  turnId: number;
  path: string;
  byteSize: number;
  lines: number;
  op: 'create' | 'update';
  createdAt: string;
}

export interface ExplorationFile extends TurnFile {
  content: string;
}

export interface Turn {
  id: number;
  parentId: number | null;
  question: Question;
  reply: string;
  meta: { source: 'site' | 'own'; model: string; degraded?: string[]; sources: unknown[]; interrupted?: Interruption };
  createdAt: string;
  // what the turn a node forks with linked of the course (ADR 0011)
  courseLinks?: CourseLink[];
  // on a paper, what it linked of the paper's other sections (#253)
  paperLinks?: PaperLink[];
  // virtual workspace files created or updated in this turn (#295)
  files?: TurnFile[];
}

// CourseLink is a section of another lesson a turn's answer linked: its
// label, where it is (the section null for the lesson's top) and how it
// relates.
export interface CourseLink {
  label: string;
  note: string;
  lesson: { id: number; key: string; title: string };
  section: { id: string; title: string } | null;
}

// PaperLink is another section of the paper a turn's answer linked: its
// label (the section's title), how it relates, and the section.
export interface PaperLink {
  label: string;
  note: string;
  section: { id: string; title: string };
}

export interface DialogueNode {
  id: number;
  kind: NodeKind;
  name: string;
  parentId: number | null;
  forkTurnId: number | null;
  turns: Turn[];
  createdAt: string;
}

export type ExplorationSource = 'course' | 'paper' | 'free';

export interface ExplorationDetail {
  id: number;
  source?: ExplorationSource;
  // the course it was made on; 0 on a paper or free exploration
  courseId: number;
  courseTitle?: string;
  lessonId?: number;
  paperId?: number;
  paperTitle?: string;
  projectId?: number;
  projectName?: string;
  quote: string;
  state: Exploration['state'];
  lessonTitle: string;
  // the exploration document (ADR 0012): title, concept and concept
  // explanation, fixed once pinned (empty on free explorations)
  title: string;
  concept: string;
  explanation: string;
  // the question the analysis stands for, which opens the dialogue (ADR 0011)
  firstQuestion: string;
  nodes: DialogueNode[];
  createdAt: string;
  activeAt?: string;
}

export interface RecentExploration {
  id: number;
  source: ExplorationSource;
  title: string;
  courseId?: number;
  courseTitle?: string;
  lessonId?: number;
  lessonTitle?: string;
  paperId?: number;
  paperTitle?: string;
  projectId?: number;
  projectName?: string;
  nodes: number;
  activeAt: string;
  createdAt: string;
}

export function isFreeExploration(d: Pick<ExplorationDetail, 'source' | 'projectId' | 'courseId' | 'paperId'>): boolean {
  return d.source === 'free' || (!!d.projectId && d.projectId > 0) || (!d.courseId && !d.paperId);
}

export const getExploration = (id: number) => api<ExplorationDetail>('GET', `/api/explorations/${id}`);

export const renameExploration = (id: number, title: string) =>
  api<ExplorationDetail>('PATCH', `/api/explorations/${id}`, { title });

export const getRecentExplorations = (limit = 5) =>
  api<{ explorations: RecentExploration[] }>('GET', `/api/explorations/recent?limit=${limit}`).then((r) => r.explorations ?? []);

export const deleteExploration = (id: number) => api<void>('DELETE', `/api/explorations/${id}`);

// dropExploration deletes an exploration; one already gone counts as deleted.
export const dropExploration = (id: number) => deleteExploration(id).catch((ex: unknown) => {
  if (!(ex instanceof ApiError && ex.status === 404)) throw ex;
});

// deleteNode deletes a node of an exploration's dialogue, and the nodes under it.
export const deleteNode = (exp: number, node: number) => api<void>('DELETE', `/api/explorations/${exp}/nodes/${node}`);

// getExplorationFile fetches one persisted workspace file snapshot (#295).
export const getExplorationFile = (exp: number, fileId: number) =>
  api<ExplorationFile>('GET', `/api/explorations/${exp}/files/${fileId}`);

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  return `${kb >= 10 ? Math.round(kb) : kb.toFixed(1)} KB`;
}

export function fileBaseName(path: string): string {
  const parts = path.split('/');
  return parts[parts.length - 1] || path;
}
