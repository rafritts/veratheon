// Light and dark (SPEC-0012). This module owns the resolved theme: it reads the Theme setting
// (System, Light, Dark) and the device's own preference, sets data-theme on the root element
// (which picks the stylesheet's colour set), the page's colour scheme and the address-bar
// colour, and tells listeners when it changes. motion-boot.js applies it before the first
// paint with the same rule (resolve below); keep the two in step.
//
// A change made by pressing something (the toggle, a choice in Settings) is revealed as a
// circle growing from the centre of what was pressed, through the browser's view transition:
// the old screen is captured, the theme switched, and the new screen clipped to the circle.
// A change that comes from the device (System) cross-fades. The Motion setting sets the
// time (Full, half at Reduced, none at Off), and a browser without view transitions changes
// at once. Nothing waits on the reveal: the new screen inside the circle is live (output keeps
// arriving), keys go where they went, and a press finishes the reveal and goes through (below).

import * as settings from './settings.js';
import * as motion from './motion.js';

const root = document.documentElement;
const deviceLight = window.matchMedia?.('(prefers-color-scheme: light)');

// A token from the stylesheet, as written in the current theme ('#0c0e11', 'rgba(...)').
export const token = (name) => getComputedStyle(root).getPropertyValue(name).trim();

// The theme a choice comes to on a device that prefers light (or not).
export const resolve = (choice, prefersLight) => (choice === 'light' || choice === 'dark' ? choice : prefersLight ? 'light' : 'dark');
// The theme on screen, or the one a change under way is heading for.
export const current = () => heading || (root.dataset.theme === 'light' ? 'light' : 'dark');
let heading = null;
const wanted = () => resolve(settings.get('theme'), !!deviceLight?.matches);

const listeners = new Set();
// fn(theme) runs inside the change, before the new screen is captured: whatever draws its own
// colours (the terminal's canvas) redraws there, so the reveal never shows it in the old ones.
export function onTheme(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

// The terminal's colours in the current theme, as xterm takes them.
const ANSI = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];
export function terminalTheme() {
  const t = {
    background: token('--bg-term'),
    foreground: token('--term-fg'),
    cursor: token('--term-cursor'),
    cursorAccent: token('--term-cursor-accent'),
    selectionBackground: token('--term-selection'),
    scrollbarSliderBackground: token('--term-scroll'),
    scrollbarSliderHoverBackground: token('--term-scroll-hover'),
    scrollbarSliderActiveBackground: token('--term-scroll-active'),
  };
  for (const n of ANSI) {
    t[n] = token(`--ansi-${n}`);
    t['bright' + n[0].toUpperCase() + n.slice(1)] = token(`--ansi-bright-${n}`);
  }
  return t;
}

// The same colours by name, for what is drawn as text (the scrollback and live rows, the
// status strip): each names the stylesheet's token, so it follows a change by itself.
export const terminalVars = () => {
  const t = { background: 'var(--bg-term)', foreground: 'var(--term-fg)' };
  for (const n of ANSI) {
    t[n] = `var(--ansi-${n})`;
    t['bright' + n[0].toUpperCase() + n.slice(1)] = `var(--ansi-bright-${n})`;
  }
  return t;
};

function paint(theme) {
  root.dataset.theme = theme;
  document.querySelector('meta[name="color-scheme"]')?.setAttribute('content', theme);
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', token('--bg'));
  try {
    const choice = settings.get('theme');
    if (choice === 'light' || choice === 'dark') localStorage.setItem('veratheon.theme', choice);
    else localStorage.removeItem('veratheon.theme');
  } catch {}
  for (const fn of listeners) {
    try { fn(theme); } catch (e) { console.error(e); }
  }
}

// What was last pressed, so a change it caused grows from it. Recorded on the way down the
// tree (capture), before the control's own handler changes the setting.
let pressed = null;
document.addEventListener('click', (e) => {
  const el = e.target instanceof Element ? e.target.closest('button, a, label, [role="button"]') || e.target : null;
  pressed = el ? { el, at: performance.now() } : null;
}, true);
// A change about to be made by something other than a press (an agent, SPEC-0015): it
// cross-fades, whatever the owner last touched.
export function forgetPress() { pressed = null; }
// The centre of the control that caused a change just now, in the window; null if nothing did.
function pressOrigin() {
  if (!pressed || performance.now() - pressed.at > 1000 || !pressed.el.isConnected) return null;
  const r = pressed.el.getBoundingClientRect();
  if (!r.width && !r.height) return null;
  return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
}

let running = null; // the view transition under way

// While a transition runs, the browser sends every touch and click to the root element (the
// transition's pictures lie over the page, and in Chromium they take pointer events whatever
// the stylesheet says). So a press then finishes the reveal at once, as a second press of the
// toggle does, and the tap it began is handed to what is under the finger: nothing waits for
// the circle, and no tap is lost.
let caught = null; // { x, y } of a press that landed on the transition
document.addEventListener('pointerdown', (e) => {
  if (!running || e.target !== root) return;
  caught = { x: e.clientX, y: e.clientY };
  running.skipTransition();
}, true);
document.addEventListener('click', (e) => {
  if (!caught || e.target !== root) { caught = null; return; }
  const { x, y } = caught;
  caught = null;
  const hit = document.elementFromPoint(x, y);
  if (!hit || hit === root || hit === document.body) return;
  e.stopPropagation();
  const field = hit.closest('input, textarea, select, [contenteditable]');
  if (field) { field.focus(); return; }
  (hit.closest('button, a, label, summary, [role="button"], [role="menuitem"], [role="switch"]') || hit).click();
}, true);

// Switch to `theme`. from: { x, y } to reveal it from there; without, a cross-fade.
export function applyTheme(theme, { from = null } = {}) {
  // A second change while one is under way finishes the first at once.
  const now = current();
  if (running) running.skipTransition();
  if (theme === now) return;
  const ms = motion.duration(from ? 'reveal' : 'slow');
  const vt = ms > 0 && document.visibilityState === 'visible' && typeof document.startViewTransition === 'function';
  if (!vt) { paint(theme); return; }
  root.dataset.themeChange = from ? 'reveal' : 'fade';
  let t;
  try {
    t = document.startViewTransition(() => paint(theme));
  } catch {
    delete root.dataset.themeChange;
    paint(theme);
    return;
  }
  running = t;
  heading = theme;
  if (from) {
    t.ready.then(() => {
      const w = window.innerWidth, h = window.innerHeight;
      const r = Math.ceil(Math.hypot(Math.max(from.x, w - from.x), Math.max(from.y, h - from.y)));
      const at = `${from.x.toFixed(1)}px ${from.y.toFixed(1)}px`;
      root.animate({ clipPath: [`circle(0px at ${at})`, `circle(${r}px at ${at})`] }, {
        duration: ms,
        easing: motion.easing('arrive'),
        pseudoElement: '::view-transition-new(root)',
      });
    }, () => {});
  }
  t.finished.then(done, done);
  function done() {
    if (running !== t) return;
    running = null;
    heading = null;
    delete root.dataset.themeChange;
  }
}

// Follow the setting and the device: after a press, from what was pressed.
function follow({ press = false } = {}) {
  applyTheme(wanted(), { from: press ? pressOrigin() : null });
}

let started = false;
export function initTheme() {
  if (started) return;
  started = true;
  // motion-boot.js set the theme before the first paint; make sure, then keep following.
  if (root.dataset.theme !== wanted()) paint(wanted());
  else document.querySelector('meta[name="theme-color"]')?.setAttribute('content', token('--bg'));
  // A choice made here (a press) grows from what was pressed; one that arrives from another
  // host (device-sync.js) has no pressed control and cross-fades, as the device's own does.
  // onLocalChange comes after onChange within the same set(), so the decision waits a moment.
  let local = false, due = false;
  settings.onLocalChange?.((key) => { if (key === 'theme') local = true; });
  settings.onChange((key) => {
    if (key !== 'theme' || due) return;
    due = true;
    queueMicrotask(() => { const press = local; local = due = false; follow({ press }); });
  });
  deviceLight?.addEventListener?.('change', () => follow());
}

// The one-press toggle (the sidebar's sun or moon): to the other theme, as a fixed choice.
// It shows what it will switch to (style.css shows the sun on dark and the moon on light).
export function bindToggle(btn) {
  const label = () => {
    const to = current() === 'dark' ? 'light' : 'dark';
    btn.setAttribute('aria-label', `Switch to ${to} theme`);
    btn.title = `Switch to ${to} theme`;
  };
  label();
  onTheme(label);
  btn.addEventListener('click', () => settings.set('theme', current() === 'dark' ? 'light' : 'dark'));
}
