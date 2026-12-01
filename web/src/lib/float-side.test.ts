import { describe, expect, it } from 'vitest';
import { floatBelow, growsBelow } from './float-side';

describe('floatBelow', () => {
  it('keeps a bar above its spot while it fits there', () => {
    expect(floatBelow({ top: 300, bottom: 320, height: 40, view: 800 })).toBe(false);
  });
  it('puts a bar below when the room above is under the top bar', () => {
    expect(floatBelow({ top: 100, bottom: 120, height: 40, view: 800 })).toBe(true);
  });
});

describe('growsBelow', () => {
  it('puts a growing card below a spot in the upper part of the screen', () => {
    expect(growsBelow({ top: 250, bottom: 270, height: 40, view: 800 })).toBe(true);
  });
  it('puts a growing card above a spot in the lower part of the screen', () => {
    expect(growsBelow({ top: 600, bottom: 620, height: 40, view: 800 })).toBe(false);
  });
});
