// The sidebar on a wide screen: it can be collapsed out of the way and brought back, and its
// width dragged by its inner edge. It sits at the left, or mirrored at the right (the Sessions
// setting, places.js): its edge, grip, toggle and slide all go to the other side. With the
// sessions as tabs (top or bottom) it is out of the layout on a wide screen, and the shortcut
// collapses the tab strip instead. On a phone it is the drawer (drawer.js) and nothing here
// touches it, except that the shortcut opens and closes the drawer there.
//
// Collapsing and expanding slide on the app's spring like the files panel beside the terminal
// (files-motion.js panelSlide, from the sidebar's own side): while it moves, the sidebar lies
// over the terminal's edge and what sits on that edge rides with it, so the terminal is
// resized once per settle, never per frame. Turned round part-way, it carries on from where
// it is. At Off it is instant.
//
// The edge follows the pointer with no motion of its own; the terminal's room changes as it
// goes but the session is resized once, when it is let go (holdingRoom). Dragged well past
// its narrowest, it collapses when let go.
//
// Remembered per device: tyrant.sideWidth (the width chosen, in px) and tyrant.sideCollapsed.
// motion-boot.js applies both before the first paint (keep it in step with readSide below).

import { panelSlide } from './files-motion.js';

import {
  SIDE_DEFAULT, SIDE_MIN, SNAP, STEP, sideMax, clampSide, readSide,
} from './sidebar-width.js';

export { SIDE_DEFAULT, SIDE_MIN, SIDE_MAX, sideMax, clampSide, readSide } from './sidebar-width.js';

const ls = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch {} },
};

let current = null;
// Whether the session list can be seen on a wide screen: open, or sliding in or out.
export const sidebarOnScreen = () => !current || current.onScreen;
export const showSidebar = () => current?.expand();

// opts:
//   panel             #sidebar
//   hideBtn, showBtn  the toggle in the sidebar's header, and its twin at the top bar's left
//                     (shown while collapsed)
//   isMac
//   followers()       what rides the terminal's left edge while it slides
//   onRoomChange()    the terminal's room changed: resize it now
//   filesOpen()       whether the files panel is beside the terminal
//   narrow            the phone media query
//   drawer            { open(), close(), isOpen() } for the shortcut on a phone
//   onHide()          collapsing (close the row menu)
//   onShowStart()     coming back into the layout (the list puts its highlight where its row is)
//   onResized()       its width was changed by hand and has settled
//   beforeMove()      it is about to slide (the files panel lands first: both move the terminal's edges)
//   side()            'left' or 'right': where it is (places.js)
//   strip()           whether the sessions are tabs instead (then it is not in the layout here)
//   toggleStrip()     the shortcut, while they are tabs: collapse or bring back the strip
//   showStrip()       bring the strip back (a notice's "Sessions")
export function createSidebar(opts) {
  const { panel, hideBtn, showBtn, narrow } = opts;
  const root = document.documentElement;
  const wide = () => !narrow.matches;
  const side = () => opts.side?.() || 'left';
  const strip = () => !!opts.strip?.();
  const saved = readSide(ls.get);
  let chosen = saved.width;           // the width asked for (the window may hold it narrower)
  let collapsed = saved.collapsed;    // where it is heading
  let dragging = false;
  let keyHold = 0;                    // arrow keys nudging the edge: the resize waits for a pause
  let restore = null;                 // collapsed by a drag: the width it comes back at

  const keys = opts.isMac ? '⌘B' : 'Ctrl+Shift+B';
  hideBtn.title = `Hide sessions (${keys})`;
  showBtn.title = `Show sessions (${keys})`;

  const handle = document.createElement('div');
  handle.className = 'side-resize';
  Object.assign(handle, { tabIndex: 0 });
  handle.setAttribute('role', 'separator');
  handle.setAttribute('aria-orientation', 'vertical');
  handle.setAttribute('aria-label', 'Sidebar width');
  handle.setAttribute('aria-controls', 'sidebar');
  handle.title = 'Drag to resize, double-click for the usual width';
  panel.append(handle);

  const width = () => clampSide(chosen, window.innerWidth, opts.filesOpen());
  // In the layout now: open and not sliding. The files panel keeps its room beside it.
  const inLayout = () => wide() && !strip() && !collapsed && !panel.classList.contains('sliding') && root.dataset.side !== 'collapsed';
  function apply() {
    const w = width();
    const px = `${w}px`;
    if (root.style.getPropertyValue('--side-w') !== px) root.style.setProperty('--side-w', px);
    const room = inLayout() ? px : '0px';
    if (root.style.getPropertyValue('--side-room') !== room) root.style.setProperty('--side-room', room);
    handle.setAttribute('aria-valuemin', String(SIDE_MIN));
    handle.setAttribute('aria-valuemax', String(sideMax(window.innerWidth, opts.filesOpen())));
    handle.setAttribute('aria-valuenow', String(w));
    return w;
  }
  function labels() {
    hideBtn.setAttribute('aria-expanded', String(!collapsed));
    showBtn.setAttribute('aria-expanded', String(!collapsed));
  }

  const slide = panelSlide({
    root: panel,
    side,
    followers: opts.followers,
    wide,
    present: () => root.dataset.side !== 'collapsed',
    setPresent: (on) => {
      if (on) { delete root.dataset.side; opts.onShowStart?.(); } else root.dataset.side = 'collapsed';
    },
    onRoomChange: () => { apply(); opts.onRoomChange(); },
    onHidden: () => {
      if (restore != null) { chosen = restore; restore = null; }
      apply();
    },
  });

  function setCollapsed(on, { focus = false } = {}) {
    if (!wide() || strip()) return;
    if (on === collapsed && !slide.moving) return;
    const hadFocus = panel.contains(document.activeElement) || document.activeElement === showBtn;
    collapsed = on;
    ls.set('tyrant.sideCollapsed', String(on));
    labels();
    opts.beforeMove?.();
    if (on) {
      opts.onHide?.();
      slide.hide();
      if (focus || hadFocus) showBtn.focus({ preventScroll: true });
    } else {
      // Turned round before it had gone: it stays at the width it was dragged to.
      if (restore != null) { restore = null; ls.set('tyrant.sideWidth', String(chosen)); }
      slide.show();
      if (focus || hadFocus) hideBtn.focus({ preventScroll: true });
    }
  }
  const toggle = (o) => setCollapsed(!collapsed, o);
  // Brought into view: with the sessions as tabs, the strip.
  const expand = () => (wide() && strip() ? opts.showStrip?.() : setCollapsed(false));

  hideBtn.addEventListener('click', () => setCollapsed(true));
  showBtn.addEventListener('click', () => setCollapsed(false));

  // The shortcut: ⌘B on a Mac, Ctrl+Shift+B elsewhere (Ctrl+B is tmux's prefix, so it is the
  // terminal's; Ctrl+Shift is where the app's own keys live, as Ctrl+Shift+C copies). Capture
  // phase on the window, so neither the terminal nor the inline field sees it.
  window.addEventListener('keydown', (e) => {
    if (e.isComposing || e.repeat || e.altKey || (e.key || '').toLowerCase() !== 'b') return;
    const hit = opts.isMac ? e.metaKey && !e.ctrlKey && !e.shiftKey : e.ctrlKey && e.shiftKey && !e.metaKey;
    if (!hit) return;
    e.preventDefault();
    e.stopPropagation();
    if (wide() && strip()) opts.toggleStrip?.();
    else if (wide()) toggle();
    else if (opts.drawer.isOpen()) opts.drawer.close();
    else opts.drawer.open();
  }, true);

  // ---- the edge

  function settleRoom() {
    apply();
    opts.onRoomChange();
    opts.onResized?.();
  }
  function choose(w) {
    chosen = clampSide(w, window.innerWidth, opts.filesOpen());
    ls.set('tyrant.sideWidth', String(chosen));
    return apply();
  }

  handle.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || slide.moving || !wide() || collapsed) return;
    e.preventDefault();
    handle.setPointerCapture(e.pointerId);
    opts.onHide?.(); // the row menu would be left where its cog was
    // Its outer edge stays where it is; the width is from there to the pointer.
    const r = panel.getBoundingClientRect();
    const right = side() === 'right';
    const before = chosen;
    let snap = false;
    dragging = true;
    panel.classList.add('resizing');
    const move = (ev) => {
      const raw = right ? r.right - ev.clientX : ev.clientX - r.left;
      snap = raw < SNAP;
      panel.classList.toggle('snap', snap);
      chosen = clampSide(raw, window.innerWidth, opts.filesOpen());
      apply();
    };
    const up = (ev) => {
      handle.removeEventListener('pointermove', move);
      handle.removeEventListener('pointerup', up);
      handle.removeEventListener('pointercancel', up);
      panel.classList.remove('resizing', 'snap');
      dragging = false;
      if (snap && ev.type === 'pointerup') {
        // Pulled well past its narrowest: it goes, and comes back at the width it had.
        restore = before;
        setCollapsed(true);
        return;
      }
      choose(chosen);
      settleRoom();
    };
    handle.addEventListener('pointermove', move);
    handle.addEventListener('pointerup', up);
    handle.addEventListener('pointercancel', up);
  });
  handle.addEventListener('dblclick', () => {
    if (collapsed || slide.moving) return;
    choose(SIDE_DEFAULT);
    settleRoom();
  });
  handle.addEventListener('keydown', (e) => {
    if (collapsed || slide.moving) return;
    let w = null;
    const step = e.shiftKey ? STEP * 4 : STEP;
    // The arrows move the edge itself: toward the terminal is wider, whichever side it is on.
    const out = side() === 'right' ? -1 : 1;
    if (e.key === 'ArrowLeft') w = width() - step * out;
    else if (e.key === 'ArrowRight') w = width() + step * out;
    else if (e.key === 'Home') w = SIDE_MIN;
    else if (e.key === 'End') w = sideMax(window.innerWidth, opts.filesOpen());
    else if (e.key === 'Enter') { e.preventDefault(); setCollapsed(true, { focus: true }); return; }
    if (w == null) return;
    e.preventDefault();
    choose(w);
    // Held or pressed in a row: the session is resized once, after a pause.
    clearTimeout(keyHold);
    keyHold = setTimeout(() => { keyHold = 0; settleRoom(); }, 350);
  });

  // The window resized, or the files panel opened or closed: the width the window can hold.
  window.addEventListener('resize', () => apply());
  narrow.addEventListener?.('change', () => { slide.settle(); apply(); });

  labels();
  apply();

  current = {
    get onScreen() { return !wide() || (!strip() && (!collapsed || slide.moving)); },
    expand,
  };
  return {
    toggle, expand, apply,
    collapse: () => setCollapsed(true),
    settle: () => slide.settle(),
    get collapsed() { return collapsed; },
    get moving() { return slide.moving; },
    // The edge is being dragged or nudged: the terminal's room is changing but not settled.
    get holdingRoom() { return dragging || !!keyHold; },
    handle,
  };
}
