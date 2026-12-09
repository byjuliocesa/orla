import { describe, expect, it } from 'vitest';
import { expandPastes, inPrompt, nextId, shouldCollapse, tokenOf } from './pastes';

const p = { id: 1, text: Array.from({ length: 12 }, (_, i) => `line ${i}`).join('\n') };

describe('pastes', () => {
  it('collapses long texts only', () => {
    expect(shouldCollapse('one line')).toBe(false);
    expect(shouldCollapse('a\nb\nc')).toBe(false);
    expect(shouldCollapse(p.text)).toBe(true);
    expect(shouldCollapse('x'.repeat(1000))).toBe(true);
  });

  it('names the token with the extra lines', () => {
    expect(tokenOf(p)).toBe('[Pasted text #1 +11 lines]');
    expect(tokenOf({ id: 2, text: 'x'.repeat(2000) })).toBe('[Pasted text #2]');
  });

  it('sends the whole text where the token stands, whatever it holds', () => {
    const tricky = { id: 2, text: 'cost $& and $1\n'.repeat(8) };
    expect(expandPastes(`look at ${tokenOf(p)} then ${tokenOf(tricky)}`, [p, tricky])).toBe(`look at ${p.text} then ${tricky.text}`);
  });

  it('drops a paste whose token was deleted and numbers the next one after the rest', () => {
    expect(inPrompt('nothing here', [p])).toEqual([]);
    expect(inPrompt(`a ${tokenOf(p)}`, [p])).toEqual([p]);
    expect(nextId([p, { id: 4, text: '' }])).toBe(5);
    expect(nextId([])).toBe(1);
  });
});
