// The Motion setting, applied before the page is first drawn (SPEC-0013), so nothing on it
// ever moves at the wrong amount on load. A plain script in <head>, not a module: modules run
// after the first paint. It does what settings.js get('motion') and motion.js applyStop do,
// with no imports; keep the three in step.
(function () {
  var stop = 'full';
  try {
    var stored = (JSON.parse(localStorage.getItem('tyrant.settings')) || {}).motion;
    if (stored === 'full' || stored === 'reduced' || stored === 'off') stop = stored;
    else if (window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches) stop = 'off';
  } catch (e) { /* no storage: the default */ }
  document.documentElement.setAttribute('data-motion', stop);
})();

// The theme (SPEC-0012), before the first paint, so a light device never shows dark for a
// moment: the Theme setting, or for System (the default) the device's own preference. The
// same rule as theme.js resolve; the address bar's colour for each theme is on its meta tag.
(function () {
  var pick = 'system';
  try {
    var stored = (JSON.parse(localStorage.getItem('tyrant.settings')) || {}).theme;
    if (stored === 'light' || stored === 'dark') pick = stored;
  } catch (e) { /* no storage: System */ }
  var theme = pick !== 'system' ? pick : window.matchMedia && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  document.documentElement.setAttribute('data-theme', theme);
  var bar = document.querySelector('meta[name="theme-color"]');
  if (bar && bar.getAttribute('data-' + theme)) bar.setAttribute('content', bar.getAttribute('data-' + theme));
  var scheme = document.querySelector('meta[name="color-scheme"]');
  if (scheme) scheme.setAttribute('content', theme);
})();

// The first drawing of the page (SPEC-0013, pass 10): the top bar's autocorrect switch is
// drawn only where it will stay, so it never shows for a moment and then goes. app.js
// applyMode takes over (and removes the mark). The same rule as app.js acSwitchShown, for the
// session about to be resumed (its switch's own choice, session-choice.js).
(function () {
  try {
    var ac = (JSON.parse(localStorage.getItem('tyrant.settings')) || {}).autocorrect;
    var mq = function (q) { return window.matchMedia && matchMedia(q).matches; };
    var physical = !mq('(pointer: coarse)') && mq('(pointer: fine)') && mq('(hover: hover)');
    var last = null;
    try { last = JSON.parse(localStorage.getItem('tyrant.last')); } catch (e) { /* an old bare id */ }
    var mine = ((JSON.parse(localStorage.getItem('tyrant.acSessions')) || {})[last] || {}).mode;
    if (ac !== 'on' && ac !== 'off' && physical && mine !== 'inline') document.documentElement.setAttribute('data-ac-switch', 'off');
  } catch (e) { /* no storage: app.js decides */ }
})();

// The sidebar on a wide screen (sidebar.js), drawn at its remembered width and, if it was
// collapsed, not drawn at all, so it never shows for a moment and then goes. The same reading
// as sidebar.js readSide and apply (the window's own clamp follows when the page has loaded).
(function () {
  try {
    var w = Number(localStorage.getItem('tyrant.sideWidth'));
    if (w > 0) document.documentElement.style.setProperty('--side-w', Math.round(Math.max(200, Math.min(480, w))) + 'px');
    if (localStorage.getItem('tyrant.sideCollapsed') === 'true') document.documentElement.setAttribute('data-side', 'collapsed');
  } catch (e) { /* no storage: the default */ }
})();

// Where the sessions are (settings.js sessionsPosition, places.js): the side panel at the
// left (the default) or right, or the tab strip along the top or bottom, so the first drawing
// is already in its place. The tab strip's own collapsed state comes with it.
(function () {
  try {
    var at = (JSON.parse(localStorage.getItem('tyrant.settings')) || {}).sessionsPosition;
    if (at === 'right' || at === 'top' || at === 'bottom') document.documentElement.setAttribute('data-sessions', at);
    if (localStorage.getItem('tyrant.tabsCollapsed') === 'true') document.documentElement.setAttribute('data-tabs', 'collapsed');
  } catch (e) { /* no storage: the default */ }
})();
