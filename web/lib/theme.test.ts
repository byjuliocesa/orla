import { readFileSync } from 'node:fs';
import { afterEach, describe, expect, it, vi } from 'vitest';

const boot = readFileSync(new URL('../public/theme.js', import.meta.url), 'utf8');

/** A browser with that kept choice, on a system in light or dark mode. */
function browser(kept: string | null, light: boolean) {
  const system = Object.assign(new EventTarget(), { matches: light });
  const metas: Record<string, string> = { 'theme-color': '#091116', 'color-scheme': 'dark' };
  const dataset: Record<string, string> = {};
  const page = new EventTarget();
  const store = { value: kept };
  vi.stubGlobal('localStorage', { getItem: () => store.value, setItem: (_: string, v: string) => void (store.value = v) });
  vi.stubGlobal('matchMedia', (q: string) => {
    if (q !== '(prefers-color-scheme: light)') throw new Error(q);
    return system;
  });
  vi.stubGlobal('document', {
    documentElement: { dataset },
    querySelector: (s: string) => ({ setAttribute: (_: string, v: string) => void (metas[/"(.+)"/.exec(s)![1]!] = v) }),
  });
  vi.stubGlobal('dispatchEvent', page.dispatchEvent.bind(page));
  return {
    page,
    store,
    look: () => ({ theme: dataset.theme, ...metas }),
    turn: (to: boolean) => {
      system.matches = to;
      system.dispatchEvent(new Event('change'));
    },
  };
}

async function load() {
  vi.resetModules();
  return import('./theme');
}

const BLUE = { theme: undefined, 'theme-color': '#091116', 'color-scheme': 'dark' };
const BLACK = { theme: 'black', 'theme-color': '#0a0a0a', 'color-scheme': 'dark' };
const WHITE = { theme: 'white', 'theme-color': '#f2f4f5', 'color-scheme': 'light' };

afterEach(() => vi.unstubAllGlobals());

describe('theme', () => {
  it.each([
    [null, true, BLUE],
    ['nonsense', true, BLUE],
    ['blue', true, BLUE],
    ['black', true, BLACK],
    ['white', false, WHITE],
    ['system', true, WHITE],
    ['system', false, BLACK],
  ])('kept %s, system light %s: the same before and after the app loads', async (kept, light, want) => {
    const b = browser(kept, light);
    new Function(boot)();
    expect(b.look()).toEqual(want);

    const again = browser(kept, light);
    (await load()).startTheme();
    expect(again.look()).toEqual(want);
  });

  it('follows the system while open, only when that is the choice', async () => {
    const b = browser('black', false);
    const { startTheme, saveTheme } = await load();
    startTheme();
    b.turn(true);
    expect(b.look()).toEqual(BLACK);

    saveTheme('system');
    expect(b.store.value).toBe('system');
    expect(b.look()).toEqual(WHITE);

    const redraw = vi.fn();
    b.page.addEventListener('orla-theme', redraw);
    b.turn(false);
    expect(b.look()).toEqual(BLACK);
    expect(redraw).toHaveBeenCalledOnce();

    saveTheme('blue');
    b.turn(true);
    expect(b.look()).toEqual(BLUE);
  });
});
