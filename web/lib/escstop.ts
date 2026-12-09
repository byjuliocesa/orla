import { useSyncExternalStore } from 'react';

/** Two Esc presses this close stop the run; the first only asks. */
export const ESC_WINDOW_MS = 3000;

/** What one Esc press does, given when the last unanswered press was (0 for none). */
export function escPress(armedAt: number, now: number): { stop: boolean; armedAt: number } {
  return armedAt && now - armedAt <= ESC_WINDOW_MS ? { stop: true, armedAt: 0 } : { stop: false, armedAt: now };
}

// One state for the page: the prompt's own Esc and the page-wide Esc count together, and the
// prompt shows the hint either way.
let armedAt = 0;
let timer: ReturnType<typeof setTimeout> | undefined;
const listeners = new Set<() => void>();
const set = (v: number) => {
  armedAt = v;
  clearTimeout(timer);
  if (v) timer = setTimeout(() => set(0), ESC_WINDOW_MS);
  listeners.forEach((l) => l());
};

/** Counts an Esc press; calls stop when it is the second within 3 seconds. */
export function escToStop(stop: () => void, now = Date.now()) {
  const r = escPress(armedAt, now);
  set(r.armedAt);
  if (r.stop) stop();
}

/** Forgets the first press: anything else typed, or the run ended. */
export const escReset = () => armedAt && set(0);

/** True for the 3 seconds after a first Esc. */
export function useEscArmed(): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => armedAt > 0,
    () => false,
  );
}
