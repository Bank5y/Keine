// Papers: arXiv papers in the paper library, parallel to courses (ADR 0016).

export type Sharing = 'shared' | 'shared_body' | 'personal';
export interface Category { code: string; name?: string }
export interface Version { n: number; date: string; size: string }

export interface PaperSummary {
  id: number;
  arxivId: string;
  title: string;
  // the title in Simplified Chinese ('' until made, #288)
  translatedTitle: string;
  authors: string[];
  category: Category;
  licence: string;
  licenceName: string;
  sharing: Sharing;
  submittedAt: string;
  addedAt: string;
  withdrawn: boolean;
  // the overall difficulty of the assessment the reader sees (#289), 0 before there is one
  difficulty: number;
}

export interface PaperDetail extends PaperSummary {
  abstract: string;
  categories: Category[];
  comments: string;
  journalRef: string;
  doi: string;
  reportNo: string;
  versions: Version[];
  version: number;
  // mine: the reader added it to their papers, or marked it read
  mine: boolean;
  // reading: marked read or not, and the sentence the reader got to
  reading: { read: boolean; position: string };
}

// SHARING_NOTE says what a paper's licence lets Keine share of it
// (ADR 0017), for its card.
export const SHARING_NOTE: Record<Sharing, string> = {
  shared: '正文和全文译文全站共享。',
  shared_body: '正文全站共享；许可不允许分发改编作品，全文译文只保存给你自己。',
  personal: '此论文的许可不允许共享，正文和译文只保存给你自己。',
};

// authorLine names the first n authors, then et al. for the rest.
export function authorLine(authors: string[], n = 3): string {
  if (authors.length <= n) return authors.join(', ');
  return authors.slice(0, n).join(', ') + ' et al.';
}

// arxivURL is the paper's page of a kind on arXiv; with a version, that
// version's.
export function arxivURL(arxivId: string, kind: 'abs' | 'pdf' | 'html' = 'abs', version?: number): string {
  return `https://arxiv.org/${kind}/${arxivId}${version ? 'v' + version : ''}`;
}

// TextStatus is where the reader's text of a paper stands. absent: a
// personal copy the reader has not asked for; none: arXiv has no HTML.
export type TextState = 'absent' | 'queued' | 'fetching' | 'ready' | 'none' | 'failed';
export interface TextStatus { state: TextState; source?: 'arxiv' | 'ar5iv'; version?: number; error?: string; personal: boolean }

// fetchingText tells whether the text is on its way, so the card keeps
// asking.
export const fetchingText = (t: TextStatus) => t.state === 'queued' || t.state === 'fetching';

// textSource says where the text came from, for the card.
export function textSource(t: TextStatus): string {
  if (t.source === 'ar5iv') return '来自 ar5iv，版本可能不是最新';
  return t.version ? `来自 arXiv HTML（v${t.version}）` : '来自 arXiv HTML';
}

export type PaperTab = 'library' | 'mine';
export type PaperSort = 'added' | 'submitted';
export interface PaperFilter { tab: PaperTab; q: string; category: string; sort: PaperSort }

// readPaperFilter reads the paper list's filter from the address
// (?tab=mine&q=&category=&sort=submitted); a value it does not know is
// the default.
export function readPaperFilter(search: string): PaperFilter {
  const p = new URLSearchParams(search);
  return {
    tab: p.get('tab') === 'mine' ? 'mine' : 'library',
    q: p.get('q') ?? '',
    category: p.get('category') ?? '',
    sort: p.get('sort') === 'submitted' ? 'submitted' : 'added',
  };
}

// libraryQuery is the query of GET /api/papers for a filter.
export function libraryQuery(f: Pick<PaperFilter, 'q' | 'category' | 'sort'>): string {
  const p = new URLSearchParams();
  if (f.q.trim()) p.set('q', f.q.trim());
  if (f.category) p.set('category', f.category);
  if (f.sort !== 'added') p.set('sort', f.sort);
  return p.toString();
}

// day is a date as the card writes it: 2022-10-06.
export const day = (iso: string) => iso.slice(0, 10);

// A link to a section of the paper being read (an answer's 本文里的相关内容,
// #253) does not leave the page: what lies over the reader closes, and the
// reader goes to the section once it has.
export const SECTION_EVENT = 'keine:paper-section';
export const goToSection = (id: string) => dispatchEvent(new CustomEvent<string>(SECTION_EVENT, { detail: id }));
// how long what lies over the reader takes to close
export const SECTION_DELAY = 350;
