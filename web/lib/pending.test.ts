import { describe, expect, it } from 'vitest';
import { pendings, worst } from './pending';

const wa = { session: '', connected: false };

describe('pendings', () => {
  it('raises nothing before WhatsApp is read or while Orla has no hub', () => {
    expect(pendings({ whatsapp: null })).toEqual([]);
    expect(pendings({ whatsapp: wa })).toEqual([]);
  });

  it('raises a red item when the hub is offline', () => {
    const p = pendings({ whatsapp: { ...wa, hub: 'http://127.0.0.1:4420' } });
    expect(p).toEqual([{ tab: 'whatsapp', level: 'fail', reason: 'WhatsApp is offline in comms-hub' }]);
    expect(worst(p)?.level).toBe('fail');
  });

  it('raises nothing when the hub is online', () => {
    expect(pendings({ whatsapp: { ...wa, hub: 'http://127.0.0.1:4420', connected: true } })).toEqual([]);
  });
});
