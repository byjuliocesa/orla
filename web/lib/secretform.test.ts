import { describe, expect, it } from 'vitest';
import { nameProblem, secretName } from './secretform';

describe('secret names', () => {
  it('keeps them in capitals', () => {
    expect(secretName(' github_token ')).toBe('GITHUB_TOKEN');
    expect(nameProblem('github_token', [])).toBe('');
  });
  it('refuses what a variable cannot be called, and a name in use', () => {
    for (const bad of ['', '  ', '1TOKEN', 'GITHUB-TOKEN', 'A B', 'A=B']) expect(nameProblem(bad, [])).not.toBe('');
    expect(nameProblem('github_token', ['GITHUB_TOKEN'])).toContain('already exists');
  });
});
