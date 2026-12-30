// First-paint bootstrap: applies motion, theme, autocorrect switch visibility, sidebar width,
// and session layout before modules load so the page never flashes defaults. Keep in step with
// settings.js, motion.js, theme.js, sidebar.js, and places.js.
(function () {
  var root = document.documentElement;
  var mq = function (q) { return window.matchMedia && matchMedia(q).matches; };
  var settings = {};
  try { settings = JSON.parse(localStorage.getItem('veratheon.settings')) || {}; } catch (e) {}

  // Motion
  var stop = settings.motion;
  if (stop !== 'full' && stop !== 'reduced' && stop !== 'off') {
    stop = mq('(prefers-reduced-motion: reduce)') ? 'off' : 'full';
  }
  root.setAttribute('data-motion', stop);

  // Theme (synced with veratheon.com's veratheon.theme when sharing origin)
  var cloudTheme = null;
  try { cloudTheme = localStorage.getItem('veratheon.theme'); } catch (e) {}
  var pick = settings.theme === 'light' || settings.theme === 'dark' ? settings.theme
    : (settings.theme !== 'system' && (cloudTheme === 'light' || cloudTheme === 'dark')) ? cloudTheme : 'system';
  var theme = pick !== 'system' ? pick : mq('(prefers-color-scheme: light)') ? 'light' : 'dark';
  root.setAttribute('data-theme', theme);
  var bar = document.querySelector('meta[name="theme-color"]');
  if (bar && bar.getAttribute('data-' + theme)) bar.setAttribute('content', bar.getAttribute('data-' + theme));
  var scheme = document.querySelector('meta[name="color-scheme"]');
  if (scheme) scheme.setAttribute('content', theme);

  // Autocorrect switch visibility
  try {
    var ac = settings.autocorrect;
    var physical = !mq('(pointer: coarse)') && mq('(pointer: fine)') && mq('(hover: hover)');
    var last = JSON.parse(localStorage.getItem('veratheon.last'));
    var mine = ((JSON.parse(localStorage.getItem('veratheon.acSessions')) || {})[last] || {}).mode;
    if (ac !== 'on' && ac !== 'off' && physical && mine !== 'inline') root.setAttribute('data-ac-switch', 'off');
  } catch (e) {}

  // Sidebar width & collapsed state
  try {
    var w = Number(localStorage.getItem('veratheon.sideWidth'));
    if (w > 0) root.style.setProperty('--side-w', Math.round(Math.max(200, Math.min(480, w))) + 'px');
    if (localStorage.getItem('veratheon.sideCollapsed') === 'true') root.setAttribute('data-side', 'collapsed');
  } catch (e) {}

  // Session layout & tab strip collapsed state
  var at = settings.sessionsPosition;
  if (at === 'right' || at === 'top' || at === 'bottom') root.setAttribute('data-sessions', at);
  try {
    if (localStorage.getItem('veratheon.tabsCollapsed') === 'true') root.setAttribute('data-tabs', 'collapsed');
  } catch (e) {}

  // macOS Safari "Add to Dock" standalone Web App overlays Liquid Glass traffic lights
  // and navigation controls over the top ~40pt while reporting env(safe-area-inset-top)=0.
  try {
    var ua = navigator.userAgent || '';
    if (
      mq('(display-mode: standalone)') &&
      /Macintosh/.test(ua) &&
      /AppleWebKit/.test(ua) &&
      !/Chrome|Chromium|CriOS|Edg|Firefox|FxiOS|OPR|Brave/.test(ua) &&
      !(navigator.maxTouchPoints > 1)
    ) {
      root.setAttribute('data-mac-webapp', '1');
    }
  } catch (e) {}
})();
