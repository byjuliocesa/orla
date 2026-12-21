import { describe, expect, it } from 'vitest';
import { familyOf, isVersion, modelLabel, versionOf, type ModelList } from './models';

const list: ModelList = {
  families: [
    { id: 'opus', name: 'Opus 9.1', resolved: 'claude-opus-9-1' },
    { id: 'sonnet[1m]', name: 'Sonnet 9 (1M context)', resolved: 'claude-sonnet-9[1m]' },
  ],
  versions: [{ id: 'claude-haiku-4-5-20251001', name: 'Haiku 4.5' }],
};

describe('models', () => {
  it('tells a family from a version', () => {
    expect(['opus', 'sonnet[1m]'].map(isVersion)).toEqual([false, false]);
    expect(['claude-opus-5', 'claude-sonnet-9[1m]', 'vendor.claude-opus-5'].map(isVersion)).toEqual([true, true, true]);
    expect(['opus', 'sonnet[1m]', 'claude-fable-5-1', 'vendor.x'].map(familyOf)).toEqual(['opus', 'sonnet', 'fable', undefined]);
  });
  it('reads the version of an id', () => {
    expect(['claude-opus-5-6', 'claude-opus-5', 'claude-haiku-4-5-20251001', 'claude-opus-4-20250514', 'claude-sonnet-9[1m]'].map((x) => versionOf(x))).toEqual(['5.6', '5', '4.5', '4', '9 1M']);
    expect(versionOf('vendor.x')).toBe('vendor.x');
    expect(versionOf(undefined)).toBe('');
  });
  it('names a family with the version it runs', () => {
    expect(modelLabel('opus', list)).toBe('Opus 9.1');
    expect(modelLabel('sonnet[1m]', list)).toBe('Sonnet 9 1M');
    expect(modelLabel('opus', null)).toBe('Opus');
  });
  it('names a version, listed or not', () => {
    expect(modelLabel('claude-haiku-4-5-20251001', list)).toBe('Haiku 4.5');
    expect(modelLabel('claude-opus-5-5', list)).toBe('Opus 5.5');
    expect(modelLabel('vendor.x', list)).toBe('vendor.x');
  });
});
