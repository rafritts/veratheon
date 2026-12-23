// Lists that change in place (SPEC-0013, Pass 7 and 8): a keyed list whose items grow in,
// collapse out and move to their new places, a highlight that slides from one item to
// another, and the small cross-fades used when an item's text changes.
//
// How an item moves (first, last, invert, play): its place on screen is read, the document
// is changed once (the real layout change, applied at once), its new place is read, and it is
// drawn back where it was with a transform that then runs out to nothing. Every motion is a
// model in script (a curve or a spring) that can be sampled at any moment for where it is
// and how fast it is going, and is played by the browser as keyframes on the compositor.
// Interrupted, a motion is resampled where it is and carries on from there at the speed it
// has: nothing jumps, nothing is queued, the latest state wins. Only transform and opacity
// move. At Off every change happens at once.

import { duration, easing, springFor, tokenNumber } from './motion.js';
import { springStep, springForDuration, parseEasing, easingSlope } from './spring.js';
import { planOrder, same } from './keyed.js';

const STEP = 1000 / 60;
const now = () => document.timeline?.currentTime ?? performance.now();

// ---------------------------------------------------------------- tracks

// A value over time: a curve (from, to over dur ms on an easing) or a spring (from x with
// velocity v per ms, heading for `to`). at() gives [value, velocity per ms].
function curve(from, to, t0, dur, css) {
  return { kind: 'curve', from, to, t0, dur: Math.max(dur, 1), ease: parseEasing(css) };
}
function spring(x, v, to, t0, config, precision) {
  let d = x - to, vv = v * 1000, e = 0;
  while (e < 3000 && (Math.abs(d) > precision || Math.abs(vv) > precision * 20)) {
    [d, vv] = springStep(d, vv, STEP / 1000, config);
    e += STEP;
  }
  return { kind: 'spring', x, v, to, t0, config, end: t0 + e };
}
const hold = (value) => ({ kind: 'hold', to: value, t0: 0, end: 0 });
function at(tr, t) {
  if (!tr) return null;
  if (tr.kind === 'hold') return [tr.to, 0];
  if (tr.kind === 'curve') {
    if (t <= tr.t0) return [tr.from, 0];
    const u = Math.min(1, (t - tr.t0) / tr.dur);
    const span = tr.to - tr.from;
    return [tr.from + span * tr.ease(u), u >= 1 ? 0 : (span * easingSlope(tr.ease, u)) / tr.dur];
  }
  if (t >= tr.end) return [tr.to, 0];
  const [d, v] = springStep(tr.x - tr.to, tr.v * 1000, Math.max(0, t - tr.t0) / 1000, tr.config);
  return [tr.to + d, v / 1000];
}
const endOf = (tr) => (!tr ? 0 : tr.kind === 'curve' ? tr.t0 + tr.dur : tr.end);

// ---------------------------------------------------------------- an element's motion

// el -> { y, sy, p, from, anim, gone }: an offset in px, a vertical scale (for the highlight
// changing height), and presence (0 gone, 1 there) with the pose it has when gone.
const motions = new WeakMap();
// Items in a list are see-through, so one coming or going is faint while its neighbours
// move through its room: its opacity follows the square of its presence.
const ENTER_FROM = { scale: 0.97, opacity: 0, pow: 2 };

function motionOf(el) {
  let m = motions.get(el);
  if (!m) { m = { y: null, sy: null, p: null, from: ENTER_FROM, anim: null, gone: null }; motions.set(el, m); }
  return m;
}
const val = (tr, t, rest) => (tr ? at(tr, t)[0] : rest);
const vel = (tr, t) => (tr ? at(tr, t)[1] : 0);

// Where el is drawn, as an offset from its place in the layout, right now (px).
export const offsetNow = (el) => val(motions.get(el)?.y, now(), 0);

function poseAt(m, t) {
  const y = val(m.y, t, 0), sy = val(m.sy, t, 1), p = Math.min(1, Math.max(0, val(m.p, t, 1)));
  const s = 1 + (m.from.scale - 1) * (1 - p);
  const o = m.from.opacity + (1 - m.from.opacity) * p ** (m.from.pow || 1);
  // The individual translate and scale properties, not transform: a row's pressed state
  // (press.js) is a transition on its transform, and the two compose, so a row pressed
  // while it moves (or moving while pressed) keeps both.
  return {
    translate: `0px ${y.toFixed(2)}px`,
    scale: `${s.toFixed(4)} ${(s * sy).toFixed(4)}`,
    opacity: o.toFixed(3),
  };
}

// Play el's tracks from now to where they all end, as one set of keyframes.
function play(el) {
  const m = motions.get(el);
  if (!m) return;
  m.anim?.cancel();
  m.anim = null;
  const t = now();
  const end = Math.max(endOf(m.y), endOf(m.sy), endOf(m.p));
  if (end - t < 1 || typeof el.animate !== 'function') { settle(el); return; }
  const n = Math.max(2, Math.ceil((end - t) / STEP));
  const frames = [];
  for (let i = 0; i <= n; i++) frames.push({ ...poseAt(m, t + ((end - t) * i) / n), offset: i / n });
  const anim = el.animate(frames, { duration: end - t, easing: 'linear', fill: 'both' });
  anim.startTime = t;
  m.anim = anim;
  anim.finished.then(() => { if (motions.get(el) === m && m.anim === anim) settle(el); }, () => {});
}

// Done moving (or told to stop): drawn at its place, and gone if it was leaving.
function settle(el) {
  const m = motions.get(el);
  if (!m) return;
  motions.delete(el);
  m.anim?.cancel();
  m.onSettle?.();
  if (m.p && m.p.to === 0) m.gone?.();
}

// ---------------------------------------------------------------- the keyed list

// A list (ul) whose children are drawn from entries [{ key, model }]. draw.create(model)
// makes an item's element; draw.patch(el, prev, next, animate) brings it from one model to
// the next (only called when they differ). Items that are not in the list any more leave
// (fading and shrinking where they were, out of the layout at once, while the items below
// close the gap); new ones grow in where they belong while the items below make room; the
// rest move to their new places. update() with entries equal to the last ones touches
// nothing at all.
//
//   animate()   whether to move this time (false: change at once, e.g. the list is not on
//               screen, or the page is hidden)
//   highlight   a class: when given, a highlight drawn behind the item update() is told is
//               current, which slides from one item to the next
//   companion   (el) -> an element that is not an item but belongs right after item el (a
//               folder's children after the folder's row): it is kept after its item, moves
//               with it, and leaves with it
//   viewport    the element the list scrolls in: items that are out of its view both before
//               and after a change go to their new places at once, so a long list moves only
//               what can be seen
export class KeyedList {
  constructor(box, { animate = () => true, highlight = null, companion = null, viewport = null } = {}) {
    this.box = box;
    this.animate = animate;
    this.companion = companion;
    this.viewport = viewport;
    this.items = new Map();   // key -> element
    this.keys = [];
    this.models = new WeakMap();
    this.leaving = new Map(); // key -> element on its way out
    this.primed = false;      // the first drawing with items is not animated
    this.scrolledAt = -1e9;
    this.hlClass = highlight;
    this.hl = null;
    this.hlKey = null;
    box.classList.add('keyed');
  }

  el(key) { return this.items.get(key) || null; }
  // Take over a list already drawn: [{ key, el, model }] in their order, as if update() had
  // drawn them (the next update moves from there).
  adopt(entries) {
    for (const { key, el, model } of entries) { el.dataset.key = key; this.items.set(key, el); this.models.set(el, model); }
    this.keys = entries.map((e) => e.key);
    if (entries.length) this.primed = true;
  }
  companionOf(el) { const c = this.companion?.(el); return c && c.parentNode === this.box ? c : null; }
  keyOf(el) { for (const [k, e] of this.items) if (e === el || e.contains(el)) return k; return null; }
  // Whether the list's scroll position was just set by an update (not by the user).
  justScrolled() { return performance.now() - this.scrolledAt < 250; }

  update(entries, draw, { current = null } = {}) {
    const box = this.box;
    const keys = entries.map((e) => e.key);
    const active = document.activeElement;
    const focusKey = active && box.contains(active) ? this.keyOf(active) : null;
    const plan = planOrder(this.keys, keys, focusKey);
    const changed = entries.filter((e) => this.items.has(e.key) && !same(this.models.get(this.items.get(e.key)), e.model));
    const hlTarget = this.hlClass && keys.includes(current) ? current : null;
    if (plan.same && !changed.length && hlTarget === this.hlKey) return false;

    const anim = this.primed && duration('medium') > 0 && this.animate();
    if (!anim) this.stopAll();
    const t = now();

    // Read: where everything is drawn now.
    const boxRect = box.getBoundingClientRect();
    const sc0 = box.scrollTop;
    const contentTop = (vp) => vp - boxRect.top - box.clientTop + box.scrollTop;
    const before = new Map();
    let anchor = null, anchorTop = 0;
    const out = [];
    if (anim) {
      for (const el of this.items.values()) {
        before.set(el, el.getBoundingClientRect().top);
        const c = this.companionOf(el);
        if (c) before.set(c, c.getBoundingClientRect().top);
      }
      for (const k of plan.removed) {
        for (const el of [this.items.get(k), this.companionOf(this.items.get(k))]) {
          if (!el) continue;
          const r = el.getBoundingClientRect();
          before.delete(el);
          out.push([el, { top: contentTop(r.top - offsetNow(el)), left: el.offsetLeft, width: el.offsetWidth, vis: r.top }]);
        }
      }
      if (this.hl && !this.hl.hidden) before.set(this.hl, this.hl.getBoundingClientRect().top);
      // Items coming back before they had gone are drawn where they were too.
      for (const k of plan.added) if (this.leaving.has(k)) before.set(this.leaving.get(k), this.leaving.get(k).getBoundingClientRect().top);
    }
    // Keep what is on screen where it is: the first item in view that stays, unless the list
    // is at its top (then what is added at the top is seen arriving).
    if (sc0 > 0) {
      const top = boxRect.top + box.clientTop;
      const kept = new Set(keys);
      for (const k of this.keys) {
        const el = this.items.get(k);
        if (!kept.has(k)) continue;
        const r = el.getBoundingClientRect();
        if (r.bottom > top) { anchor = el; anchorTop = r.top - offsetNow(el); break; }
      }
    }
    const hlBefore = this.hl && !this.hl.hidden ? { h: this.hl.offsetHeight * val(motions.get(this.hl)?.sy, t, 1) } : null;

    // Write: the document, once.
    for (const k of plan.removed) {
      const el = this.items.get(k);
      const c = this.companionOf(el);
      this.items.delete(k);
      if (!anim) { settle(el); el.remove(); if (c) { settle(c); c.remove(); } continue; }
      if (c) { c.classList.add('leaving'); c.setAttribute('aria-hidden', 'true'); c.inert = true; }
      this.leaving.set(k, el);
      delete el.dataset.key;
      el.classList.add('leaving');
      el.setAttribute('aria-hidden', 'true');
      el.inert = true;
    }
    for (const [el, r] of out) {
      Object.assign(el.style, { position: 'absolute', top: `${r.top}px`, left: `${r.left}px`, width: `${r.width}px`, margin: '0' });
      box.append(el); // after the items, so first-child and sibling rules see only the list
    }
    const entering = [];
    for (const k of plan.added) {
      const entry = entries.find((e) => e.key === k);
      let el = this.leaving.get(k);
      if (el) {
        // Back before it had gone: it turns round from where it is.
        this.leaving.delete(k);
        el.classList.remove('leaving');
        el.removeAttribute('aria-hidden');
        el.inert = false;
        for (const p of ['position', 'top', 'left', 'width', 'margin']) el.style[p] = '';
        entering.push([el, true]);
      } else {
        el = draw.create(entry.model, k);
        this.models.set(el, null);
        entering.push([el, false]);
      }
      el.dataset.key = k;
      this.items.set(k, el);
    }
    // Order: what stays is left alone; the rest goes in around it.
    const stay = new Set(plan.stay);
    let ref = this.firstExtra();
    for (let i = keys.length - 1; i >= 0; i--) {
      const el = this.items.get(keys[i]);
      const c = this.companionOf(el);
      if (c) { if (c.nextSibling !== ref) box.insertBefore(c, ref); ref = c; }
      if ((!stay.has(keys[i]) || el.parentNode !== box) && (el.parentNode !== box || el.nextSibling !== ref)) box.insertBefore(el, ref);
      ref = el;
    }
    for (const e of entries) {
      const el = this.items.get(e.key);
      const prev = this.models.get(el);
      if (prev === undefined || prev === null || !same(prev, e.model)) {
        draw.patch(el, prev || null, e.model, anim && prev != null);
        this.models.set(el, e.model);
      }
    }
    // Moving a node can take the focus from it: give it back.
    if (focusKey && document.activeElement !== active && active.isConnected && box.contains(active)) active.focus({ preventScroll: true });
    this.keys = keys;

    // The scroll position, so what was in view stays in view.
    if (anchor) {
      const d = anchor.getBoundingClientRect().top - offsetNow(anchor) - anchorTop;
      // From where it is now: the layout change may itself have moved it (shrinking content
      // clamps the scroll position).
      if (Math.abs(d) >= 0.5) { box.scrollTop += d; this.scrolledAt = performance.now(); }
    }

    // The highlight's place: behind the current item.
    let hlLayout = null;
    if (this.hlClass) hlLayout = this.placeHighlight(hlTarget, contentTop, anim);

    if (entries.length) this.primed = true;
    if (!anim) return true;

    // Read again, and play: everything from where it was drawn to its new place. Moves (and
    // the gap closing) take the slow time, so the spring's soft landing is seen; arrivals
    // take the medium time.
    const moveMs = duration('medium');
    const cfg = springFor(duration('slow'));
    const movers = [];
    const view = this.viewport?.getBoundingClientRect();
    const unseen = (top, h) => view && (top > view.bottom || top + h < view.top);
    for (const [el, vis0] of before) {
      if (el === this.hl) continue;
      if (!el.isConnected) continue;
      const m = motionOf(el);
      const y0 = val(m.y, t, 0), v0 = vel(m.y, t);
      const top1 = el.getBoundingClientRect().top - y0;
      if (!m.y && unseen(vis0, el.offsetHeight) && unseen(top1, el.offsetHeight)) { before.delete(el); continue; }
      const dy = vis0 - top1;
      if (Math.abs(dy) < 0.5 && !(m.y && endOf(m.y) > t)) continue;
      m.y = el.classList.contains('leaving') ? hold(dy) : spring(dy, v0, 0, t, cfg, 0.2);
      if (!el.classList.contains('leaving') && Math.abs(dy) >= 0.5) movers.push([el, dy]);
    }
    // In a reorder (rows moving both ways, so passing through each other) the row that
    // travels furthest is lifted over the others while it moves: an opaque card with a soft
    // shadow, so two rows' words never show through each other. The current row is lifted
    // together with its highlight. Rows only making room for one another are not lifted.
    if (movers.some(([, d]) => d > 0) && movers.some(([, d]) => d < 0)) {
      const [el, dy] = movers.reduce((a, b) => (Math.abs(b[1]) > Math.abs(a[1]) || (Math.abs(b[1]) === Math.abs(a[1]) && b[1] > 0) ? b : a));
      if (Math.abs(dy) > el.offsetHeight * 0.6) {
        el.classList.add('crossing');
        motionOf(el).onSettle = () => el.classList.remove('crossing');
        if (el.classList.contains('current') && this.hl) this.hl.classList.add('crossing');
      }
    }
    for (const [el, r] of out) {
      if (unseen(r.vis, el.offsetHeight)) { settle(el); el.remove(); for (const [k, x] of this.leaving) if (x === el) this.leaving.delete(k); continue; }
      const m = motionOf(el);
      const p0 = val(m.p, t, 1), v0 = vel(m.p, t);
      m.p = m.p && endOf(m.p) > t ? spring(p0, v0, 0, t, springForDuration(duration('fast') / 1000), 0.002) : curve(p0, 0, t, duration('fast') * p0, easing('arrive'));
      m.gone = () => { if (!el.classList.contains('leaving')) return; el.remove(); for (const [k, x] of this.leaving) if (x === el) this.leaving.delete(k); };
      play(el);
    }
    // New items grow in, a little after one another when several come at once.
    const stagger = duration('stagger');
    let n = 0;
    for (const [el, revived] of entering) {
      if (!revived && unseen(el.getBoundingClientRect().top, el.offsetHeight)) continue;
      const m = motionOf(el);
      if (revived) {
        m.p = spring(val(m.p, t, 0), vel(m.p, t), 1, t, springForDuration(moveMs / 1000), 0.002);
        m.gone = null;
      } else {
        m.p = curve(0, 1, t + Math.min(n++, 6) * stagger, moveMs, easing('spring'));
      }
    }
    for (const el of new Set([...before.keys(), ...entering.map(([e]) => e)])) if (el !== this.hl && el.isConnected && motions.has(el)) play(el);
    if (this.hl && hlLayout) this.moveHighlight(hlLayout, before.get(this.hl), hlBefore, t, cfg);
    return true;
  }

  // The first child that is not an item (a leaving item, the highlight): items go before it.
  firstExtra() {
    for (const c of this.box.children) if (c.classList.contains('leaving') || c === this.hl) return c;
    return null;
  }

  placeHighlight(key, contentTop, anim) {
    const prevKey = this.hlKey;
    this.hlKey = key;
    if (!key) {
      if (!this.hl || this.hl.hidden) return null;
      if (anim) return { gone: true, prevKey };
      this.hl.hidden = true;
      return null;
    }
    if (!this.hl) {
      this.hl = document.createElement('li');
      this.hl.className = this.hlClass;
      this.hl.setAttribute('aria-hidden', 'true');
      this.hl.setAttribute('role', 'presentation');
      this.hl.hidden = true;
      this.box.append(this.hl);
    }
    const el = this.items.get(key);
    const top = contentTop(el.getBoundingClientRect().top - offsetNow(el));
    const h = el.offsetHeight;
    const s = this.hl.style;
    if (s.top !== `${top}px`) s.top = `${top}px`;
    if (s.height !== `${h}px`) s.height = `${h}px`;
    const wasHidden = this.hl.hidden;
    if (wasHidden) this.hl.hidden = false;
    return { top, h, appear: wasHidden || prevKey == null };
  }

  moveHighlight(lay, vis0, hb, t, cfg) {
    const hl = this.hl;
    const m = motionOf(hl);
    m.from = { scale: 1, opacity: 0 };
    if (lay.gone) {
      m.p = curve(val(m.p, t, 1), 0, t, duration('fast'), easing('arrive'));
      m.gone = () => { hl.hidden = true; };
    } else if (lay.appear || vis0 == null) {
      m.y = null; m.sy = null;
      m.p = curve(val(m.p, t, 0), 1, t, duration('fast'), easing('arrive'));
      m.gone = null;
    } else {
      const y0 = val(m.y, t, 0);
      const dy = vis0 - (hl.getBoundingClientRect().top - y0);
      if (Math.abs(dy) >= 0.5 || (m.y && endOf(m.y) > t)) m.y = spring(dy, vel(m.y, t), 0, t, cfg, 0.2);
      if (hl.classList.contains('crossing')) m.onSettle = () => hl.classList.remove('crossing');
      const r = hb && lay.h ? hb.h / lay.h : 1;
      if (Math.abs(r - 1) > 0.002 || (m.sy && endOf(m.sy) > t)) m.sy = spring(r, vel(m.sy, t), 1, t, cfg, 0.002);
      if (m.p && m.p.to === 0) m.p = spring(val(m.p, t, 1), vel(m.p, t), 1, t, cfg, 0.002);
      m.gone = null;
    }
    play(hl);
  }

  // Make another element (one that is not in the list, such as a menu attached to an item)
  // move with an item for as long as the item moves. It moves through `translate`, so it
  // keeps its own transform.
  follow(target, el) {
    target.__follow?.cancel();
    target.__follow = null;
    const m = motions.get(el);
    const t = now();
    if (!m?.y || endOf(m.y) <= t || typeof target.animate !== 'function') return;
    const end = endOf(m.y);
    const n = Math.max(2, Math.ceil((end - t) / STEP));
    const frames = [];
    for (let i = 0; i <= n; i++) frames.push({ translate: `0px ${val(m.y, t + ((end - t) * i) / n, 0).toFixed(2)}px`, offset: i / n });
    const anim = target.animate(frames, { duration: end - t, easing: 'linear' });
    anim.startTime = t;
    target.__follow = anim;
  }

  // The window changed size (rows can change height across the phone breakpoint): the
  // highlight goes to where its row now is, at once.
  relayout() {
    if (!this.hl || this.hl.hidden || !this.hlKey || !this.items.has(this.hlKey)) return;
    settle(this.hl);
    const r = this.box.getBoundingClientRect();
    this.placeHighlight(this.hlKey, (vp) => vp - r.top - this.box.clientTop + this.box.scrollTop, false);
  }

  // Everything to its final state at once: motion stopped part-way, leaving items gone.
  stopAll() {
    for (const el of this.items.values()) settle(el);
    for (const el of this.leaving.values()) { settle(el); el.remove(); }
    this.leaving.clear();
    if (this.hl) { const m = motions.get(this.hl); settle(this.hl); if (m?.p?.to === 0) this.hl.hidden = true; }
  }
}

// ---------------------------------------------------------------- text changing in place

// An element's look before a change, left where it was as a copy over it that fades out
// while the element itself (with its new content) fades in. For text that changes in a row:
// the row keeps its size and nothing flickers.
const fading = new WeakMap(); // el -> ghost

function placeOver(ghost, el, r = el.getBoundingClientRect()) {
  const op = el.offsetParent;
  const pr = op ? op.getBoundingClientRect() : { left: 0, top: 0 };
  const left = r.left - pr.left - (op?.clientLeft || 0) + (op?.scrollLeft || 0);
  const top = r.top - pr.top - (op?.clientTop || 0) + (op?.scrollTop || 0);
  Object.assign(ghost.style, {
    position: 'absolute', left: `${left}px`, top: `${top}px`, width: `${r.width}px`, height: `${r.height}px`,
    margin: '0', pointerEvents: 'none',
  });
  ghost.classList.add('xf-ghost');
  ghost.setAttribute('aria-hidden', 'true');
  ghost.removeAttribute('id');
  ghost.inert = true;
}

// Text that changes in place does not cross-fade as two layers at once (for a moment both
// words would show through each other, a muddy double image). It fades through: the old
// content goes quickly, and is mostly gone before the new one starts to come, so at no moment
// are two words legible over each other. The split is two tokens, shares of the fast duration:
// --text-fade-out (the old is gone by then) and --text-fade-in-at (the new starts then).
// `through: false` is a true cross-fade, both at once, for what has no words (a state dot's
// colour), where going through nothing would read as a blink.
function shares(through) {
  if (!through) return [1, 0];
  return [tokenNumber('--text-fade-out', 0.5), tokenNumber('--text-fade-in-at', 0.35)];
}
function fadeAway(ghost, from, ms = duration('fast')) {
  const a = ghost.animate([{ opacity: from }, { opacity: 0 }], { duration: ms, easing: easing('arrive'), fill: 'forwards' });
  const done = () => ghost.remove();
  a.finished.then(done, done);
  return a;
}
function fadeIn(el, to, delay = 0, ms = duration('fast')) {
  return el.animate([{ opacity: 0 }, { opacity: to }], { duration: ms, delay, easing: easing('arrive'), fill: 'backwards' });
}
// The old and the new halves of a change in place, by the shares above.
function fadeThrough(ghost, el, o, through) {
  const ms = duration('fast');
  const [out, inAt] = shares(through);
  const away = fadeAway(ghost, o, ms * out);
  const back = el ? fadeIn(el, o, ms * inAt, ms * (1 - inAt)) : null;
  return [away, back];
}
const opacityOf = (el) => getComputedStyle(el).opacity;

// Finish a cross-fade still running on el at once (a newer change has come).
function finishFade(el) {
  const g = fading.get(el);
  if (g) { g.remove(); fading.delete(el); }
}

// Change el's content with change(), cross-fading from how it looked.
//   move      the old content itself (not a copy) goes into the fading layer, keeping its
//             scroll position: for a large or scrolled box (a panel's body), where a copy would
//             cost a frame and lose its place
//   fadeNew   false: the new content is there at once and the old fades away over it (a text
//             field, which must not fade while it has the caret)
//   dx        the new content drifts in from dx px to the side (the old drifts the other way)
//   ghost     a class for the fading layer
export function crossfade(el, change, animate = true, { move = false, fadeNew = true, dx = 0, ghost: ghostClass = '', through = true } = {}) {
  if (!animate || !el.isConnected || !el.getClientRects().length || duration('fast') <= 0 || typeof el.animate !== 'function') { finishFade(el); change(); return; }
  finishFade(el);
  for (const a of el.getAnimations()) a.cancel();
  const o = opacityOf(el);
  let ghost;
  if (move) {
    const sx = el.scrollLeft, sy = el.scrollTop;
    ghost = el.cloneNode(false);
    placeOver(ghost, el);
    ghost.append(...el.childNodes);
    el.after(ghost);
    ghost.scrollLeft = sx; ghost.scrollTop = sy;
  } else {
    ghost = el.cloneNode(true);
    for (const n of ghost.querySelectorAll('[id]')) n.removeAttribute('id');
    placeOver(ghost, el);
    el.after(ghost);
  }
  if (ghostClass) ghost.classList.add(...ghostClass.split(' '));
  change();
  fading.set(el, ghost);
  // A text field keeps the caret: the new is there at once and the old goes over it.
  const [away] = fadeThrough(ghost, fadeNew ? el : null, o, through && fadeNew);
  away.finished.then(() => { if (fading.get(el) === ghost) fading.delete(el); }, () => {});
  if (dx) ghost.animate([{ translate: '0px 0px' }, { translate: `${-dx}px 0px` }], { duration: duration('fast'), easing: easing('leave'), fill: 'forwards' });
  if (dx && fadeNew) el.animate([{ translate: `${dx}px 0px` }, { translate: '0px 0px' }], { duration: duration('medium'), easing: easing('spring') });
}

// Put `next` in place of `prev` (a new element for the same thing), cross-fading.
export function swap(prev, next, animate = true) {
  if (!animate || !prev.isConnected || duration('fast') <= 0) { prev.replaceWith(next); return; }
  const o = opacityOf(prev);
  for (const a of prev.getAnimations()) a.cancel();
  placeOver(prev, prev);
  prev.before(next);
  fadeThrough(prev, next, o, true);
}

// An element just put in: fades in over the fast duration (or `dur`, a duration token), after
// `delay` ms when what it lands on must first move out of its way.
export function enter(el, animate = true, delay = 0, dur = 'fast') {
  if (!animate || !el.isConnected || duration(dur) <= 0 || typeof el.animate !== 'function') return;
  fadeIn(el, opacityOf(el), delay, duration(dur));
}

// An element on its way out: out of the layout at once, fading where it was (rect: where it
// was, read before anything else in its line changed).
export function leave(el, animate = true, rect) {
  if (!animate || !el.isConnected || duration('fast') <= 0) { el.remove(); return; }
  const o = opacityOf(el);
  for (const a of el.getAnimations()) a.cancel();
  placeOver(el, el, rect);
  fadeAway(el, o);
}

// Children of a line that keep their place in it but were moved sideways by a change
// (a part put in before them): drawn where they were, they slide to where they are now.
// before: Map(child -> left on screen before the change).
export function slideFrom(before, animate = true) {
  if (!animate || duration('medium') <= 0) return;
  for (const [el, x0] of before) {
    if (!el.isConnected) continue;
    const dx = x0 - el.getBoundingClientRect().left;
    if (Math.abs(dx) < 0.5) continue;
    el.animate([{ transform: `translateX(${dx.toFixed(2)}px)` }, { transform: 'none' }], { duration: duration('medium'), easing: easing('spring') });
  }
}

// A number that counts up or down (a badge, a count, the font size): the old one slides out
// the way the value went and fades, and the new one slides in from the other side (up when it
// grows), both over the fast duration. Changed again mid-tick, the number on its way in turns
// into the one going out from where it is, and only the latest arrives. The element holds the
// number in a span of its own. dir: +1 or -1, else from the numbers.
const TICK_TRAVEL = '60%';
export function tick(el, text, animate = true, dir = 0) {
  text = String(text);
  const cur = el.querySelector(':scope > .tick-num:not(.xf-ghost)');
  if (cur && cur.textContent === text) return;
  const span = document.createElement('span');
  span.className = 'tick-num';
  span.textContent = text;
  if (!cur || !animate || duration('fast') <= 0 || typeof span.animate !== 'function') {
    el.textContent = '';
    el.append(span);
    return;
  }
  const d = dir || (Number(text) > Number(cur.textContent) ? 1 : -1);
  for (const g of el.querySelectorAll(':scope > .tick-num.xf-ghost')) g.remove();
  const cs = getComputedStyle(cur);
  const from = { transform: cs.transform, opacity: cs.opacity };
  for (const a of cur.getAnimations()) a.cancel();
  cur.classList.add('xf-ghost');
  cur.setAttribute('aria-hidden', 'true');
  el.classList.add('ticking');
  el.append(span);
  const ms = duration('fast');
  const up = d > 0 ? '-' : '';
  const down = d > 0 ? '' : '-';
  cur.animate([from, { transform: `translateY(${up}${TICK_TRAVEL})`, opacity: 0 }], { duration: ms, easing: easing('leave'), fill: 'forwards' })
    .finished.then(() => cur.remove(), () => cur.remove());
  span.animate([{ transform: `translateY(${down}${TICK_TRAVEL})`, opacity: 0 }, { transform: 'none', opacity: 1 }], { duration: ms, easing: easing('spring') });
}
