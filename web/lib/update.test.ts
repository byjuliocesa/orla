import { describe, expect, it } from 'vitest';
import { interruption } from './update';

describe('interruption', () => {
  it('is empty with nothing running', () => expect(interruption([])).toBe(''));
  it('tells runs, which come back, from terminals, which do not', () => {
    expect(
      interruption([
        { id: 'run_1', kind: 'run' },
        { id: 'run_2', kind: 'run' },
        { id: 'term_1', kind: 'terminal' },
      ]),
    ).toBe('2 runs stop and go on by themselves after the restart. 1 terminal closes, with what is running in it.');
  });
});
