// The terminal's edges (SPEC-0013, pass 10): the top bar's controls that come and go, and how
// the text view and the top bar's parts arrive (their poses).
// The title's own text, icon and host tag cross-fade (sessions.js drawTop); switching the
// screen itself is screen-switch.js, the status strip status-strip.js.

import { shown, springTrack, springConfig } from './motion.js';
import { reveal } from './ui.js';
import { slideFrom } from './flip.js';

// The files button fades and grows a little in its place; the autocorrect switch the same,
// from its right edge; the title's host tag fades.
export const FILES_POSE = { from: { scale: 0.85, opacity: 0 }, origin: 'center' };
export const AC_POSE = { from: { scale: 0.92, opacity: 0 }, origin: 'right center' };
export const HOST_POSE = { from: { scale: 1, opacity: 0 }, arrive: 'fast' };
// The chips and the jump button come from the edge they sit on; the attention badge grows
// from its centre.
export const SIZE_CHIP_POSE = { from: { y: -10, scale: 0.96, opacity: 0 }, origin: 'top right' };
export const UPDATE_CHIP_POSE = { from: { y: 12, scale: 0.96, opacity: 0 }, origin: 'bottom center' };
export const JUMP_POSE = { from: { y: 14, scale: 0.9, opacity: 0 }, origin: 'bottom right' };
export const BADGE_POSE = { from: { scale: 0.5, opacity: 0 }, origin: 'center' };

const lefts = (els) => new Map(els.map((e) => [e, e.getBoundingClientRect().left]));
const others = (el) => [...(el.parentElement?.children || [])].filter((c) => c !== el && !c.hidden);

// Show or hide el in its row, moving as it should (motion.js show and hide, from `pose`).
// Arriving, the controls beside it slide over to make room as it fades in; leaving, it fades
// where it is and then they slide into the gap. animate false: at once (a hidden tab, the
// first drawing of the page).
export function revealInRow(el, on, pose, animate = true) {
  if (!el || shown(el) === on) return;
  if (!animate) { reveal(el, on, { ...pose, instant: true }); return; }
  if (on) {
    const before = lefts(others(el));
    reveal(el, true, pose);
    slideFrom(before);
    return;
  }
  reveal(el, false, {
    ...pose,
    onDone: () => {
      // Where they were with it still there, then where they are now: they close the gap.
      el.hidden = false;
      const before = lefts(others(el));
      el.hidden = true;
      slideFrom(before);
    },
  });
}

// A full-screen view over the terminal that has no edge of its own (the text view). It
// arrives as a surface: its opaque background covers the terminal in the first third of the
// motion, and only then does what it holds settle in, rising a little; leaving, the reverse.
// So two screens of text never show through each other. One progress value on the app's
// spring drives both, so turned round part-way it carries on from where it is; at Off it is
// there or gone at once.
//   view     the overlay (toggled with `hidden`)
//   content  what it holds, inside it
export const SURFACE_UNTIL = 1 / 3; // the share of the motion the surface takes to cover
export const CONTENT_FROM = 0.4;    // where the content starts (a little after, so the two never overlap)
export const CONTENT_RISE = 10;     // px the content rises as it settles
export function surfaceLook(p) {
  const q = Math.min(1, Math.max(0, p));
  const surface = Math.min(1, q / SURFACE_UNTIL);
  const inner = Math.max(0, (q - CONTENT_FROM) / (1 - CONTENT_FROM));
  return { surface, inner, rise: (1 - inner) * CONTENT_RISE };
}
export function createSurfaceView(view, content) {
  let open = !view.hidden;
  const track = springTrack({
    value: open ? 1 : 0,
    render: (p) => {
      const l = surfaceLook(p);
      return [
        [view, { opacity: l.surface.toFixed(3) }],
        [content, { opacity: l.inner.toFixed(3), transform: `translateY(${l.rise.toFixed(2)}px)` }],
      ];
    },
  });
  return {
    get open() { return open; },
    get moving() { return track.running; },
    show() {
      if (open) return;
      open = true;
      view.hidden = false;
      view.style.pointerEvents = '';
      track.to(1, { config: springConfig() });
    },
    hide() {
      if (!open) return;
      open = false;
      // While it goes it takes no touch, so nothing under it waits for it.
      view.style.pointerEvents = 'none';
      track.to(0, { config: springConfig({ leaving: true }), onRest: () => { view.hidden = true; view.style.pointerEvents = ''; } });
    },
  };
}
