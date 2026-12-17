// The theme before the first paint: the app's own script comes after it. The same rules as
// lib/theme.ts, which theme.test.ts holds this file to. A file because the CSP bars inline scripts.
(function () {
  var theme = null;
  try {
    theme = localStorage.getItem('orla-theme');
  } catch (e) {}
  if (theme === 'system') theme = matchMedia('(prefers-color-scheme: light)').matches ? 'white' : 'black';
  if (theme !== 'black' && theme !== 'white') return;
  document.documentElement.dataset.theme = theme;
  document.querySelector('meta[name="theme-color"]').setAttribute('content', theme === 'white' ? '#f2f4f5' : '#0a0a0a');
  document.querySelector('meta[name="color-scheme"]').setAttribute('content', theme === 'white' ? 'light' : 'dark');
})();
