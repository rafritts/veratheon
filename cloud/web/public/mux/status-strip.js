// The tmux status line strip under the terminal, shown and hidden from Settings (SPEC-0013,
// pass 10). It changes the terminal's room, so it moves by transform and the session is
// resized once, when it has settled.
//
// While it moves the strip lies over the bottom of the terminal area instead of taking room
// from it, so the terminal keeps its size the whole time, and it rises from behind the key bar
// (or the window's bottom edge). A view kept at the bottom of the output moves up with the
// strip's edge as it rises, and down with it as it goes, so when the room really changes at
// the end nothing on screen jumps. Showing: the room shrinks at the end. Hiding: the strip
// leaves the room at the start (so what it uncovers is already there), and the resize waits
// until it has gone (holdingRoom). Turned round part-way it carries on from where it is, at
// the speed it has. At Off it changes at once.

import { springTrack, springConfig } from './motion.js';

export function createStatusStrip({ strip, main, wrap, scroller, pinned, onSettled }) {
  let target = !strip.hidden;  // shown, or heading there
  let overlay = false;         // lying over the terminal area while it moves
  let h = 0;                   // its height
  let shift = 0;               // how far the view moves with it (0 for a reader scrolled up)
  let track = null;

  const clamp = (p) => Math.min(1, Math.max(0, p));
  const render = (p) => {
    const q = clamp(p);
    return [
      [strip, { transform: `translateY(${((1 - q) * h).toFixed(2)}px)` }],
      // Always a transform while it moves, even of nothing, so the terminal is one layer of
      // the stacking order and the strip (z 2) passes over everything drawn in it.
      [scroller, { transform: `translateY(${(-q * shift).toFixed(2)}px)` }],
    ];
  };

  // Out of the layout, over the bottom of the terminal area, where it is drawn now.
  function lift() {
    if (overlay) return;
    const wasShown = !strip.hidden;
    const atBottom = pinned();
    // How far a reader scrolled up is from the end of the output.
    const below = scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop;
    strip.hidden = false;
    strip.classList.add('sb-overlay');
    h = strip.offsetHeight;
    // Coming, a view at the bottom rises with the strip's edge; a reader scrolled up keeps
    // their rows exactly where they are (the view's top does not move when the room shrinks).
    // Going, the room grows at once, and the view moves only by as much of that as the output
    // below it cannot fill (the browser pulls the view down that far): the strip's height at
    // the bottom, less for a reader a little way up, none for one further up. It is put back
    // by the same transform and follows the strip's edge down from there, so nothing jumps.
    shift = wasShown ? Math.max(0, Math.min(h, h - below)) : atBottom ? h : 0;
    // Its bottom edge on the terminal area's, which now has the whole room.
    strip.style.bottom = `${main.clientHeight - (wrap.offsetTop + wrap.offsetHeight)}px`;
    overlay = true;
    track = springTrack({ value: wasShown ? 1 : 0, render });
  }

  // Back in the layout (or hidden), with nothing left on either element.
  function land() {
    track?.stop();
    track = null;
    strip.hidden = !target;
    strip.classList.remove('sb-overlay');
    strip.style.bottom = '';
    strip.style.transform = '';
    scroller.style.transform = '';
    overlay = false;
    onSettled();
  }

  return {
    get shown() { return target; },
    // Whether the terminal's room is changing: the size waits until it has settled.
    get holdingRoom() { return overlay; },
    set(on, { animate = false } = {}) {
      on = !!on;
      if (on === target && (overlay || strip.hidden === !on)) return;
      target = on;
      const config = animate ? springConfig(on ? {} : { leaving: true }) : null;
      if (!config) { if (overlay || strip.hidden === on) land(); return; }
      lift();
      track.to(on ? 1 : 0, { config, onRest: land });
    },
  };
}
