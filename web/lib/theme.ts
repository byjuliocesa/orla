/** What Orla is drawn on: night blue, black or white. */
export type Ground = 'blue' | 'black' | 'white';
/** The owner's choice: a ground, or the system's light and dark modes. One choice for the login and
 *  the panel, kept in this browser. */
export type Theme = Ground | 'system';

export const THEMES: Theme[] = ['blue', 'black', 'white', 'system'];
const KEY = 'orla-theme';
// The browser's own chrome (address bar, scrollbars) follows the ground.
const COLOR: Record<Ground, string> = { blue: '#091116', black: '#0a0a0a', white: '#f2f4f5' };

const light = () => matchMedia('(prefers-color-scheme: light)');
// Kept apart from the storage, which a browser may refuse.
let chosen: Theme = 'blue';

export function readTheme(): Theme {
  try {
    const t = localStorage.getItem(KEY) as Theme;
    return THEMES.includes(t) ? t : 'blue';
  } catch {
    return 'blue';
  }
}

function apply() {
  const ground: Ground = chosen !== 'system' ? chosen : light().matches ? 'white' : 'black';
  const root = document.documentElement;
  if (ground === 'blue') delete root.dataset.theme;
  else root.dataset.theme = ground;
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', COLOR[ground]);
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', ground === 'white' ? 'light' : 'dark');
  // What draws with the page's colours (the sea) draws again.
  dispatchEvent(new CustomEvent('orla-theme', { detail: chosen }));
}

/** Draws the page in the kept theme, and follows the system from then on when that is the choice. */
export function startTheme() {
  chosen = readTheme();
  apply();
  light().addEventListener('change', () => {
    if (chosen === 'system') apply();
  });
}

export function saveTheme(t: Theme) {
  try {
    localStorage.setItem(KEY, t);
  } catch {
    // A browser that keeps nothing still shows the choice until the page reloads.
  }
  chosen = t;
  apply();
}
