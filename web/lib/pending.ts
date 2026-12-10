import type { WhatsAppStatus } from '@/components/WhatsAppView';

/** Library tabs a pending item can point at. */
export type PendingTab = 'skills' | 'flows' | 'automations' | 'mcp' | 'envs' | 'whatsapp';

/** Something in the Library that waits on the owner: red when it is stopped, yellow when it needs a look. */
export interface Pending {
  tab: PendingTab;
  level: 'fail' | 'warn';
  reason: string;
}

/** What the checks read. A field still null has not been read yet and raises nothing. */
export interface PendingInput {
  whatsapp: WhatsAppStatus | null;
}

/** Every pending item, in one place: a new kind of pending item is one more check here. */
export function pendings(input: PendingInput): Pending[] {
  const out: Pending[] = [];
  const wa = input.whatsapp;
  // A hub Orla talks through that is down or offline: nothing reaches the agent or the owner.
  if (wa?.hub && !wa.connected) out.push({ tab: 'whatsapp', level: 'fail', reason: wa.note || 'WhatsApp is offline in comms-hub' });
  return out;
}

/** The most urgent level among items, or none. */
export function worst(items: Pending[]): Pending | undefined {
  return items.find((p) => p.level === 'fail') ?? items[0];
}
