import { describe, expect, it } from 'vitest';
import { pendings, worst } from './pending';

const wa = { owner: '', session: '', connected: false };

describe('pendings', () => {
  it('raises nothing before WhatsApp is read or while it was never linked', () => {
    expect(pendings({ whatsapp: null })).toEqual([]);
    expect(pendings({ whatsapp: wa })).toEqual([]);
  });

  it('raises a red item when a linked number is offline', () => {
    const p = pendings({ whatsapp: { ...wa, phone: '5571999999999' } });
    expect(p).toEqual([{ tab: 'whatsapp', level: 'fail', reason: 'The agent’s WhatsApp is disconnected' }]);
    expect(worst(p)?.level).toBe('fail');
  });

  it('raises nothing when the linked number is online', () => {
    expect(pendings({ whatsapp: { ...wa, phone: '5571999999999', connected: true } })).toEqual([]);
  });
});
