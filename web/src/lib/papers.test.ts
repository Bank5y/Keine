import { describe, expect, it } from 'vitest';
import { arxivURL, authorLine, libraryQuery, readPaperFilter } from '@/lib/papers';

describe('authorLine', () => {
  it('names up to three authors, then et al.', () => {
    expect(authorLine(['A'])).toBe('A');
    expect(authorLine(['A', 'B', 'C'])).toBe('A, B, C');
    expect(authorLine(['A', 'B', 'C', 'D'])).toBe('A, B, C et al.');
  });
});

describe('arxivURL', () => {
  it('points at the abstract, a kind, a version', () => {
    expect(arxivURL('2210.03629')).toBe('https://arxiv.org/abs/2210.03629');
    expect(arxivURL('hep-th/9711200', 'pdf', 3)).toBe('https://arxiv.org/pdf/hep-th/9711200v3');
  });
});

describe('paper filter', () => {
  it('reads the address, defaulting what it does not know', () => {
    expect(readPaperFilter('')).toEqual({ tab: 'library', q: '', category: '', sort: 'added' });
    expect(readPaperFilter('?tab=mine&q=react&category=cs.CL&sort=submitted')).toEqual({ tab: 'mine', q: 'react', category: 'cs.CL', sort: 'submitted' });
    expect(readPaperFilter('?tab=x&sort=y')).toEqual({ tab: 'library', q: '', category: '', sort: 'added' });
  });
  it('asks the library with only what narrows it', () => {
    expect(libraryQuery({ q: ' ', category: '', sort: 'added' })).toBe('');
    expect(libraryQuery({ q: 'react', category: 'cs.CL', sort: 'submitted' })).toBe('q=react&category=cs.CL&sort=submitted');
  });
});
