import type { UnitView } from '@/lib/translation-align';
import { failureText } from '@/lib/translation';

// translatedDoc lays a paper's text out in the translated or the
// side-by-side view (#256), from its stored markup and its translation so
// far. In the browser only (it parses with DOMParser).
//
// translated: each sentence's text is its translation, formulas, citations
// and cross-references kept as they are; a paragraph kept whole is one
// span; a paragraph not translated yet stays in the original, one that
// failed offers 重试.
// compare: each paragraph is a row, the original over its translation
//(a skeleton while it is on its way, 重试 when it failed); figures,
// tables and display formulas show once, a caption's translation under it.
//
// What is translated is marked data-chrome, which the annotator's text
// map skips (#257): the text it reads is the original's that shows, so
// annotations and selections on the original work as in the original
// view, and a selection in the translation is mapped (originalQuote).
export interface Laid { html: string }

const sentenceSuffix = /\.s\d+$/;

export function translatedDoc(html: string, units: UnitView[], mode: 'translated' | 'compare'): Laid {
  const doc = new DOMParser().parseFromString(`<div>${html}</div>`, 'text/html');
  const root = doc.body.firstElementChild as HTMLElement;
  const byId = new Map(units.map((u) => [u.id, u]));

  // the paragraphs and captions: the parents of marked sentences
  const paragraphs = new Map<string, HTMLElement>();
  for (const s of root.querySelectorAll<HTMLElement>('span.ltx_s[data-s]')) {
    const id = s.dataset.s!;
    const unit = id.replace(sentenceSuffix, '');
    if (!paragraphs.has(unit) && s.parentElement) paragraphs.set(unit, s.parentElement);
  }

  for (const [id, p] of paragraphs) {
    const u = byId.get(id);
    if (!u) continue;
    if (mode === 'translated') {
      if (u.state === 'done') translateParagraph(p, u, byId);
      else if (u.state === 'failed') p.append(failedNote(doc, u.error), retry(doc, id));
      // a footnote's text shows only in its note's box
      if (u.translating && u.kind !== 'footnote') markBusy(p);
      continue;
    }
    const caption = p.tagName === 'FIGCAPTION';
    // a paragraph a table is set in: each run of its sentences is followed
    // by theirs, the table left where it is, once (its cells are in no
    // sentence, internal/paper/sentences.go, and stay as they are)
    const runs = runsOf(p);
    if (runs.length > 1 || runs[0]?.table) {
      compareAroundTables(doc, runs, u);
      continue;
    }
    // in a paragraph (a table cell's, in one set in a paragraph) a div
    // would close the paragraph when the page is read again: a span, laid
    // out as a block
    const tag = p.parentElement?.closest('p') ? 'span' : 'div';
    let side: HTMLElement;
    if (u.state === 'done') {
      side = p.cloneNode(true) as HTMLElement;
      translateParagraph(side, u, byId);
      stripIds(side);
      if (u.translating && u.kind !== 'footnote') markBusy(side);
    } else side = placeholder(doc, u, tag);
    side.classList.add('cmp-tr');
    side.dataset.chrome = '';
    if (caption) {
      p.after(side);
      continue;
    }
    const row = doc.createElement(tag);
    row.className = 'cmp-row';
    p.replaceWith(row);
    p.classList.add('cmp-orig');
    row.append(p, side);
  }

  // headings and the title: the translation is one sentence, of the
  // heading's id (as the hidden original's heading is, originalCopy), so a
  // selection of it maps to the original's
  for (const u of units) {
    if (u.kind !== 'heading' && u.kind !== 'title') continue;
    const h = headingOf(root, u.id);
    if (!h) continue;
    if (u.state === 'done' && u.sentences.length) {
      const t = doc.createElement('span');
      t.className = 'ltx_s tr';
      t.dataset.s = u.id;
      t.dataset.chrome = '';
      t.innerHTML = u.sentences[0].html;
      if (mode === 'translated') {
        h.replaceChildren(t);
        h.classList.add('tr');
        h.dataset.chrome = '';
      } else {
        t.classList.add('cmp-heading-tr');
        stripIds(t);
        h.append(t);
      }
    }
    if (u.translating) markBusy(h);
  }
  return { html: root.innerHTML };
}

// translateParagraph puts the unit's translation in the paragraph p, and
// its footnotes' in the notes in it.
function translateParagraph(p: HTMLElement, u: UnitView, byId: Map<string, UnitView>) {
  const spans = [...p.querySelectorAll<HTMLElement>(':scope > span.ltx_s[data-s]')];
  if (u.whole) {
    const one = p.ownerDocument.createElement('span');
    one.className = 'ltx_s tr whole';
    one.dataset.s = u.id;
    one.dataset.chrome = '';
    one.innerHTML = u.sentences[0]?.html ?? '';
    spans[0]?.before(one);
    spans.forEach((s) => s.remove());
  } else {
    const by = new Map(u.sentences.map((s) => [s.id, s.html]));
    for (const s of spans) {
      const t = by.get(s.dataset.s!);
      if (t === undefined) continue;
      s.innerHTML = t;
      s.classList.add('tr');
      s.dataset.chrome = '';
    }
  }
  for (const note of p.querySelectorAll<HTMLElement>('.ltx_note.ltx_role_footnote[id]')) {
    const n = byId.get(note.id);
    const content = note.querySelector<HTMLElement>('.ltx_note_content');
    if (!n || n.state !== 'done' || !content || !n.sentences.length) continue;
    // the marks stay; the text is the translation
    const marks = [...content.querySelectorAll<HTMLElement>(':scope > .ltx_note_mark, :scope > .ltx_tag_note')];
    content.replaceChildren(...marks);
    content.insertAdjacentHTML('beforeend', ' ' + n.sentences[0].html);
  }
}

// failedUnitLabel formats a failed translation unit's user-facing reason.
export function failedUnitLabel(error?: string): string {
  return error ? `未能翻译：${failureText(error)}` : '未能翻译';
}

// placeholder is what stands for a translation not there: 翻译中 while
// it is with the model, a skeleton while it waits, 重试 when it failed.
function placeholder(doc: Document, u: UnitView, tag: 'div' | 'span'): HTMLElement {
  const side = doc.createElement(tag);
  if (u.state === 'failed') {
    side.className = 'cmp-failed';
    side.append(failedUnitLabel(u.error), retry(doc, u.id));
  } else if (u.translating) {
    side.className = 'cmp-busy';
    side.append(busy(doc), '翻译中');
  } else {
    side.className = 'cmp-skel';
    side.innerHTML = '<span></span><span></span><span></span>';
  }
  return side;
}

// holdsTable tells whether n is or holds a table outside a footnote, as
// the sentence marking does (internal/paper/sentences.go): no sentence
// reaches into it.
function holdsTable(n: Element): boolean {
  if (n.classList.contains('ltx_note')) return false;
  if (n.classList.contains('ltx_tabular')) return true;
  return [...n.children].some(holdsTable);
}

// runsOf splits p's children at the tables set in it: each run of other
// nodes, then a table, in order.
function runsOf(p: HTMLElement): { nodes: ChildNode[]; table?: Element }[] {
  const out: { nodes: ChildNode[]; table?: Element }[] = [{ nodes: [] }];
  for (const c of [...p.childNodes]) {
    if (c instanceof Element && holdsTable(c)) {
      out[out.length - 1].table = c;
      out.push({ nodes: [] });
    } else out[out.length - 1].nodes.push(c);
  }
  return out.filter((r) => r.table || r.nodes.some((n) => n instanceof Element && n.matches('span.ltx_s[data-s]')));
}

// compareAroundTables lays out, in the side-by-side view, a paragraph a
// table is set in: after each run of its sentences, their translation
// (all of it after the first, for a paragraph kept whole), so the table
// shows once, in its place.
function compareAroundTables(doc: Document, runs: ReturnType<typeof runsOf>, u: UnitView) {
  const by = new Map(u.sentences.map((s) => [s.id, s.html]));
  let first = true;
  for (const run of runs) {
    const spans = run.nodes.filter((n): n is HTMLElement => n instanceof HTMLElement && n.matches('span.ltx_s[data-s]'));
    if (!spans.length) continue;
    let side: HTMLElement;
    if (u.state !== 'done') {
      if (!first) continue;
      side = placeholder(doc, u, 'span');
    } else {
      side = doc.createElement('span');
      // a paragraph kept whole: all of it after the first run
      let pairs: [string, string][];
      if (u.whole) pairs = first ? [[u.id, u.sentences[0]?.html ?? '']] : [];
      else pairs = spans.flatMap((s) => { const t = by.get(s.dataset.s!); return t === undefined ? [] : [[s.dataset.s!, t] as [string, string]]; });
      if (!pairs.length) continue;
      for (const [sid, html] of pairs) {
        const t = doc.createElement('span');
        t.className = u.whole ? 'ltx_s tr whole' : 'ltx_s tr';
        t.dataset.s = sid;
        t.innerHTML = html;
        stripIds(t);
        side.append(t, ' ');
      }
    }
    if (first && u.state === 'done' && u.translating) markBusy(side);
    first = false;
    side.classList.add('cmp-tr', 'cmp-run');
    side.dataset.chrome = '';
    spans[spans.length - 1].after(side);
  }
}

// busy is the turning mark of a unit with the model now; markBusy sets it
// in the margin before el.
function busy(doc: Document): HTMLElement {
  const b = doc.createElement('span');
  b.className = 'tr-busy';
  b.dataset.chrome = '';
  b.setAttribute('aria-hidden', 'true');
  b.title = '翻译中';
  return b;
}

function markBusy(el: HTMLElement) {
  el.classList.add('tr-busy-host');
  el.prepend(busy(el.ownerDocument));
}

// headingOf is the heading a heading or title unit translates.
function headingOf(root: HTMLElement, unit: string): HTMLElement | null {
  if (unit === 'title') return root.querySelector<HTMLElement>('.ltx_title_document');
  const section = unit.replace(/\.title$/, '');
  return root.ownerDocument.getElementById(section)?.querySelector<HTMLElement>(':scope > .ltx_title') ?? null;
}

// originalCopy is the original text kept out of sight under the
// translated views, which a selection in the translation is mapped onto
// (#257): without the ids the text that shows keeps, and each heading a
// sentence of its unit's id, as its translation is.
export function originalCopy(html: string): string {
  const doc = new DOMParser().parseFromString(`<div>${html}</div>`, 'text/html');
  const root = doc.body.firstElementChild as HTMLElement;
  for (const h of root.querySelectorAll<HTMLElement>('.ltx_title')) {
    const id = h.classList.contains('ltx_title_document') ? 'title' : h.parentElement?.id ? `${h.parentElement.id}.title` : '';
    if (!id || !/^H[1-6]$/.test(h.tagName)) continue;
    h.classList.add('ltx_s');
    h.dataset.s = id;
  }
  stripIds(root);
  return root.innerHTML;
}

function failedNote(doc: Document, error?: string): HTMLElement {
  const s = doc.createElement('span');
  s.className = 'tr-failed-note';
  s.dataset.chrome = '';
  s.textContent = failedUnitLabel(error);
  return s;
}

function retry(doc: Document, unit: string): HTMLElement {
  const b = doc.createElement('button');
  b.type = 'button';
  b.className = 'tr-retry';
  b.dataset.chrome = '';
  b.dataset.retry = unit;
  b.textContent = '重试';
  return b;
}

// stripIds leaves the copy without ids, which the original keeps.
function stripIds(el: HTMLElement) {
  el.removeAttribute('id');
  el.querySelectorAll('[id]').forEach((x) => x.removeAttribute('id'));
}

// translatedSentences are the ids of the translated sentences a selection
// touches, in reading order.
export function translatedSentences(range: Range, root: HTMLElement): string[] {
  const out: string[] = [];
  for (const s of root.querySelectorAll<HTMLElement>('.ltx_s.tr[data-s]')) {
    if (range.intersectsNode(s) && !out.includes(s.dataset.s!)) out.push(s.dataset.s!);
  }
  return out;
}

// spanOf is a range over the original sentences, from the first's start to
// the last's end, in the original text under orig.
export function spanOf(orig: HTMLElement, ids: string[]): Range | null {
  const els = ids.map((id) => orig.querySelector(`.ltx_s[data-s="${CSS.escape(id)}"]`)).filter((x): x is Element => !!x);
  if (!els.length) return null;
  const r = orig.ownerDocument.createRange();
  r.setStartBefore(els[0]);
  r.setEndAfter(els[els.length - 1]);
  return r;
}
