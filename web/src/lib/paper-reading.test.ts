import { describe, expect, it } from 'vitest';
import { activeSection, entryLabel, flatOutline, previewKind } from '@/lib/paper-reading';

describe('outline', () => {
  const outline = [{ id: 'abstract1', kind: 'abstract', title: '摘要' }, { id: 'S3', kind: 'section', number: '3', title: 'Tasks', children: [{ id: 'S3.SS1', kind: 'subsection', number: '3.1', title: 'Setup' }] }];
  it('lists subsections after their section', () => {
    expect(flatOutline(outline).map((e) => e.id)).toEqual(['abstract1', 'S3', 'S3.SS1']);
  });
  it('labels an entry by number and title', () => {
    expect(entryLabel(outline[1])).toBe('3 Tasks');
    expect(entryLabel(outline[0])).toBe('摘要');
  });
  it('takes the last section scrolled past, the first before any', () => {
    const tops = [{ id: 'a', top: -500 }, { id: 'b', top: 40 }, { id: 'c', top: 600 }];
    expect(activeSection(tops, 100)).toBe('b');
    expect(activeSection(tops, 10)).toBe('a');
    expect(activeSection([{ id: 'a', top: 300 }], 100)).toBe('a');
    expect(activeSection([], 100)).toBe('');
  });
});

describe('previewKind', () => {
  it('tells citations, cross-references and footnotes apart', () => {
    expect(previewKind({ tagName: 'A', className: 'ltx_ref', href: '#bib.bib9', closestNote: false })).toBe('cite');
    expect(previewKind({ tagName: 'A', className: 'ltx_ref', href: '#S3.F1', closestNote: false })).toBe('ref');
    expect(previewKind({ tagName: 'SUP', className: 'ltx_note_mark', closestNote: true })).toBe('note');
    expect(previewKind({ tagName: 'A', className: 'ltx_ref', href: 'https://x', closestNote: false })).toBe(null);
    expect(previewKind({ tagName: 'A', className: '', href: '#S1', closestNote: false })).toBe(null);
  });
});
