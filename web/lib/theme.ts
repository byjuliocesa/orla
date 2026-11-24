/** The ground Orla is drawn on: night blue, black or white. One choice for the login and the
 *  panel, kept in this browser. */
export type Theme = 'blue' | 'black' | 'white';

export const THEMES: Theme[] = ['blue', 'black', 'white'];
const KEY = 'orla-theme';
// The browser's own chrome (address bar, scrollbars) follows the ground.
const GROUND: Record<Theme, string> = { blue: '#091116', black: '#0a0a0a', white: '#f2f4f5' };

export function readTheme(): Theme {
  try {
    const t = localStorage.getItem(KEY);
    return t === 'black' || t === 'white' ? t : 'blue';
  } catch {
    return 'blue';
  }
}

export function applyTheme(t: Theme) {
  const root = document.documentElement;
  if (t === 'blue') delete root.dataset.theme;
  else root.dataset.theme = t;
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', GROUND[t]);
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', t === 'white' ? 'light' : 'dark');
}

export function saveTheme(t: Theme) {
  try {
    localStorage.setItem(KEY, t);
  } catch {
    // A browser that keeps nothing still shows the choice until the page reloads.
  }
  applyTheme(t);
  dispatchEvent(new CustomEvent('orla-theme', { detail: t }));
}
