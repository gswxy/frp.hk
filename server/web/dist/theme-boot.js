/*!
 * FRP.HK console theme bootstrap.
 *
 * Loaded as a plain <script> in <head> so it executes before first paint:
 * resolves the persisted theme preference (light | dark | system) and pins
 * data-theme on <html>. CSP forbids inline scripts, hence this file.
 * Keep in sync with src/lib/theme.ts (same storage key and resolution).
 */
(function () {
  'use strict';
  try {
    var mode = localStorage.getItem('frphk.theme');
    if (mode !== 'light' && mode !== 'dark' && mode !== 'system') mode = 'system';
    var dark =
      mode === 'dark' ||
      (mode === 'system' &&
        window.matchMedia &&
        window.matchMedia('(prefers-color-scheme: dark)').matches);
    document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
  } catch (e) {
    document.documentElement.setAttribute('data-theme', 'light');
  }
})();
