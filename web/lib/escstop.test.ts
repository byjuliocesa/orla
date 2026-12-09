import { describe, expect, it } from 'vitest';
import { escPress } from './escstop';

describe('escPress', () => {
  it('only arms on the first press', () => {
    expect(escPress(0, 1000)).toEqual({ stop: false, armedAt: 1000 });
  });
  it('stops on a second press within 3 seconds', () => {
    expect(escPress(1000, 4000)).toEqual({ stop: true, armedAt: 0 });
  });
  it('arms again when the second press comes late', () => {
    expect(escPress(1000, 4001)).toEqual({ stop: false, armedAt: 4001 });
  });
});
