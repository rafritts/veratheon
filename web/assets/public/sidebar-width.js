// The sidebar's width on a wide screen (sidebar.js): how wide it may be, and what is stored.
// No imports, so the unit tests can load it.

export const SIDE_DEFAULT = 330;  // px: as the stylesheet's --side-w
export const SIDE_MIN = 200;
export const SIDE_MAX = 480;
export const TERM_MIN = 420;      // px the terminal keeps beside the sidebar (the files panel keeps the same)
export const FILES_MIN = 320;     // the files panel's own narrowest (style.css .files)
export const SNAP = 120;          // let go with the edge left of this, the sidebar collapses
export const STEP = 16;           // px an arrow key moves the edge (four times with Shift)

// The widest the sidebar may be in a window `vw` px wide: never more than half the window,
// and the terminal (and the files panel, when it is open) keep their least room. Never below
// SIDE_MIN, which wins in a window too narrow for all three.
export function sideMax(vw, filesOpen = false) {
  return Math.max(SIDE_MIN, Math.min(SIDE_MAX, Math.floor(vw / 2), vw - TERM_MIN - (filesOpen ? FILES_MIN : 0)));
}
export function clampSide(w, vw, filesOpen = false) {
  const n = Number(w);
  if (!Number.isFinite(n)) return Math.min(SIDE_DEFAULT, sideMax(vw, filesOpen));
  return Math.round(Math.max(SIDE_MIN, Math.min(sideMax(vw, filesOpen), n)));
}
// What is stored, read back: { width, collapsed }. get(key) returns the raw string or null.
export function readSide(get) {
  const w = Number(get('veratheon.sideWidth'));
  return {
    width: Number.isFinite(w) && w > 0 ? Math.round(w) : SIDE_DEFAULT,
    collapsed: get('veratheon.sideCollapsed') === 'true',
  };
}
