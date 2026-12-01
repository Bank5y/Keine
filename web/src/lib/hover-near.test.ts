import { describe, expect, it } from 'vitest';
import { nearest } from './hover-near';

const box = (left: number, top: number, right: number, bottom: number) => ({ left, top, right, bottom });

describe('nearest', () => {
  // two sentences: the first on one line, the second on the next two
  const sentences = [[box(0, 0, 100, 20)], [box(100, 0, 300, 20), box(0, 30, 200, 50)]];

  it('is the sentence under the pointer', () => {
    expect(nearest(sentences, { x: 50, y: 10 }, { x: 4, y: 6 })).toBe(0);
    expect(nearest(sentences, { x: 50, y: 40 }, { x: 4, y: 6 })).toBe(1);
  });

  it('reaches over the gap between lines', () => {
    expect(nearest(sentences, { x: 250, y: 25 }, { x: 4, y: 6 })).toBe(1);
  });

  it('takes the closer of two sentences both in reach', () => {
    expect(nearest(sentences, { x: 98, y: 10 }, { x: 4, y: 6 })).toBe(0);
    expect(nearest(sentences, { x: 103, y: 10 }, { x: 4, y: 6 })).toBe(1);
  });

  it('is -1 out of reach', () => {
    expect(nearest(sentences, { x: 250, y: 70 }, { x: 4, y: 6 })).toBe(-1);
    expect(nearest([], { x: 0, y: 0 }, { x: 4, y: 6 })).toBe(-1);
  });
});
