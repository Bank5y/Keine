import { describe, expect, it } from 'vitest';
import { listedExplorations, overlapping, type Exploration } from '@/lib/explorations';

const at = (id: number, start: number, end: number): Exploration => ({
  id, quote: 'q', prefix: '', suffix: '', state: 'attached', title: `探索 ${id}`, concept: '概念', range: { start, end }, nodes: 0, createdAt: '',
});

describe('overlapping', () => {
  const list = [at(1, 10, 15), at(2, 30, 40)];

  it('finds the exploration a selection shares a character with', () => {
    expect(overlapping({ start: 12, end: 20 }, list)?.id).toBe(1);
    expect(overlapping({ start: 0, end: 11 }, list)?.id).toBe(1);
    expect(overlapping({ start: 32, end: 33 }, list)?.id).toBe(2);
    // a selection holding a whole exploration
    expect(overlapping({ start: 25, end: 45 }, list)?.id).toBe(2);
  });

  it('lets a selection that only touches one go', () => {
    expect(overlapping({ start: 15, end: 30 }, list)).toBeNull();
    expect(overlapping({ start: 0, end: 10 }, list)).toBeNull();
    expect(overlapping({ start: 40, end: 50 }, list)).toBeNull();
  });

  it('skips explorations not placed in the text', () => {
    expect(overlapping({ start: 10, end: 15 }, [{ ...at(3, 0, 0), range: null }])).toBeNull();
  });

  it('finds nothing for a selection it cannot place', () => {
    expect(overlapping(null, list)).toBeNull();
  });
});

describe('listedExplorations', () => {
  const shown = () => true;
  const ids = (rows: { e: Exploration; off: string | null }[]) => rows.map((r) => [r.e.id, r.off]);

  it('lists those on the page in the order of the text', () => {
    const rows = listedExplorations([at(1, 30, 35), at(2, 5, 9), at(3, 12, 20)], shown, () => true);
    expect(ids(rows)).toEqual([[2, null], [3, null], [1, null]]);
  });

  it('puts one whose text changed last, saying so', () => {
    const rows = listedExplorations([at(1, 30, 35), at(2, 5, 9)], shown, (id) => id !== 2);
    expect(ids(rows)).toEqual([[1, null], [2, '原文已变化']]);
  });

  it('says on which text of a paper one the view does not show was made', () => {
    const tr = { ...at(1, 5, 9), translated: '译文' };
    const orig = at(2, 12, 20);
    const onlyTranslation = (e: Exploration) => !!e.translated;
    expect(ids(listedExplorations([tr, orig], onlyTranslation, () => true))).toEqual([[1, null], [2, '在原文上']]);
    const onlyOriginal = (e: Exploration) => !e.translated;
    expect(ids(listedExplorations([tr, orig], onlyOriginal, () => true))).toEqual([[2, null], [1, '在译文上']]);
  });

  it('says nothing changed while the text is not laid out yet', () => {
    expect(ids(listedExplorations([at(1, 5, 9)], shown, null))).toEqual([[1, null]]);
  });

  it('lists one with no place in the text after those that have one', () => {
    const gone = { ...at(2, 0, 0), range: null };
    expect(ids(listedExplorations([gone, at(1, 30, 35)], shown, null))).toEqual([[1, null], [2, null]]);
  });
});
