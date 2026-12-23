// Motion on the page (SPEC-0013): the one scale, the stop of the Motion setting, the spring
// that drives anything following a finger, and showing and hiding elements that the app
// toggles with `hidden`. The maths is in spring.js.
//
// Everything here obeys the setting. The amount of motion is decided in one place: the root
// element's data-motion (full, reduced, off), which sets --motion in the stylesheet (1, 0.5,
// 0). Durations come from the stylesheet's tokens, never from numbers in script.

import { springForDuration, reducedSpring, parseEasing, easingSlope, springStep, settleTime } from './spring.js';

export { VelocityTracker, project, rubberband } from './spring.js';

export const STOPS = ['off', 'reduced', 'full'];
const STOP_SCALE = { full: 1, reduced: 0.5, off: 0 };

const root = () => document.documentElement;
const token = (name) => getComputedStyle(root()).getPropertyValue(name).trim();
// A plain number from the stylesheet (a share, a factor), or `fallback`.
export const tokenNumber = (name, fallback) => {
  const n = parseFloat(token(name));
  return Number.isFinite(n) ? n : fallback;
};

// ---------------------------------------------------------------- the scale

// The stop of the Motion setting on this page.
export const stop = () => (STOP_SCALE[root().dataset.motion] != null ? root().dataset.motion : 'full');

export function applyStop(value) {
  root().dataset.motion = STOP_SCALE[value] != null ? value : 'full';
}

// The scale every duration is multiplied by: 1, 0.5 or 0, or more where something sets
// --motion itself to play things slowed down (the browser tests do).
export function scale() {
  const n = parseFloat(token('--motion'));
  return Number.isFinite(n) && n >= 0 ? n : STOP_SCALE[stop()];
}

// How much slower than the stop's own speed things play: 1, except where --motion is set
// higher (the browser tests' slowed playback).
const stretch = () => (STOP_SCALE[stop()] ? scale() / STOP_SCALE[stop()] : 1);
// How much slower than the stop's own speed motion is running (slowed playback):
// springTrack stretches its springs' time by this, so a spring fitted to a duration token
// (already slowed) is fitted to duration / timeStretch().
export const timeStretch = stretch;

const toMs = (v) => {
  const n = parseFloat(v);
  return !Number.isFinite(n) ? 0 : /ms$/.test(v) ? n : /s$/.test(v) ? n * 1000 : n;
};

// A duration token, scaled, in ms: duration('medium') is --motion-medium × --motion.
export const duration = (name) => toMs(token(`--motion-${name}`)) * scale();

// An easing token as CSS (arrive, leave, spring).
export const easing = (name) => token(`--ease-${name}`);

// The spring for things following a finger, as the stylesheet sets it, adjusted for the stop:
// at Reduced half the time and no bounce. null at Off: land at once.
//   leaving  the spring for something going away: quicker (its response × --spring-leave,
//            which takes it most of the way in about two thirds of the time) and with no
//            bounce, since what leaves has nothing to settle on
const appSpring = () => ({ response: tokenNumber('--spring-response', 0.35), dampingRatio: tokenNumber('--spring-damping', 0.82) });
export function springConfig({ leaving = false } = {}) {
  const s = stop();
  if (s === 'off') return null;
  const c = s === 'reduced' ? reducedSpring(appSpring()) : appSpring();
  return leaving ? { response: c.response * tokenNumber('--spring-leave', 0.6), dampingRatio: Math.max(1, c.dampingRatio) } : c;
}

// The spring that settles in `ms` (a duration token, already scaled), for motion that is not
// under a finger but should feel like the same material: the app's own spring, its damping
// kept, fitted to that time, so it has the shape of --ease-spring. bounce false (or the
// Reduced stop): no bounce at all, for anything anchored to an edge that must not pass its
// place. null at Off (ms 0): land at once.
export function springFor(ms, { bounce = true } = {}) {
  if (!(ms > 0)) return null;
  if (!bounce || stop() !== 'full') return springForDuration(ms / 1000);
  const base = appSpring();
  return { response: base.response * (ms / 1000) / settleTime(base), dampingRatio: base.dampingRatio };
}

// ---------------------------------------------------------------- springs

// A value on a spring, drawn on the compositor. Each time it is sent somewhere, the spring's
// whole path is worked out at once and handed to the browser as keyframes (transform and
// opacity only), so it keeps its frames while the page's own thread is busy with terminal
// output. Where it is and how fast it is going are read off the same path at any moment, so
// it can be grabbed by a finger (set), turned round or sent elsewhere mid-flight (to) with no
// jump. What the elements look like at a value is the caller's: render(value) returns
// [[element, { transform, translate, opacity }], ...], the same elements in the same order
// every time.
// At rest, and under a finger, the look is written to the elements' inline style.
//
//   value      where it starts
//   precision  how close counts as arrived, in the value's units (default half a pixel)
export function springTrack({ value = 0, render, precision = 0.5 }) {
  let held = value;       // the value when nothing is running
  let run = null;         // { from, v0, target, t0, s, config, ms, anims, onRest }

  const paint = (v) => {
    for (const [el, look] of render(v)) {
      if (look.transform != null) el.style.transform = look.transform;
      if (look.opacity != null) el.style.opacity = look.opacity;
      if (look.translate != null) el.style.translate = look.translate;
    }
  };
  // [value, velocity in units per real second] at timeline time t.
  const at = (t) => {
    if (!run) return [held, 0];
    const e = Math.max(0, t - run.t0);
    if (e >= run.ms) return [run.target, 0];
    const [x, v] = springStep(run.from - run.target, run.v0, e / 1000 / run.s, run.config);
    return [run.target + x, v / run.s];
  };
  const halt = () => {
    if (!run) return;
    const [v] = at(now());
    for (const a of run.anims) a.cancel();
    run = null;
    held = v;
    paint(v);
  };

  const track = {
    get value() { return at(now())[0]; },
    get velocity() { return at(now())[1]; },
    get target() { return run ? run.target : held; },
    get running() { return !!run; },
    // Held: here at once, not moving (a finger has it). Called once a frame while a finger
    // drags, so it does no more than write the look (transform and opacity, inline).
    set(v) {
      if (run) { for (const a of run.anims) a.cancel(); run = null; }
      held = v;
      paint(v);
      return track;
    },
    // Head for target, carrying on from where it is. velocity (units per second, real time)
    // replaces the speed it has, e.g. a finger's on release. config: a spring, or null to
    // land at once (the default is the stop's own spring; springConfig({ leaving: true }) for
    // something going away). onRest is called once it has arrived, unless sent elsewhere
    // first.
    to(target, { velocity, config = springConfig(), onRest } = {}) {
      const t = now();
      const [p, v] = at(t);
      if (run) for (const a of run.anims) a.cancel();
      run = null;
      const s = stretch();
      const v0 = (velocity ?? v) * s;   // in the spring's own time (stretched when slowed down)
      if (!config || typeof document.body?.animate !== 'function' ||
          (Math.abs(p - target) < precision && Math.abs(v0) < precision * 2)) {
        held = target;
        paint(target);
        onRest?.();
        return track;
      }
      // The path, one point per 120th of a second of the spring's time.
      const step = 1 / 120;
      const pts = [p];
      let x = p - target, vel = v0, e = 0;
      while (e < 3) {
        [x, vel] = springStep(x, vel, step, config);
        e += step;
        pts.push(target + x);
        if (Math.abs(x) < precision && Math.abs(vel) < precision * 2) break;
      }
      pts[pts.length - 1] = target;
      const ms = e * 1000 * s;
      const looks = pts.map((pv) => render(pv));
      const anims = looks[0].map(([el], i) => {
        const frames = looks.map((l, k) => ({ ...l[i][1], offset: k / (pts.length - 1) }));
        const a = el.animate(frames, { duration: ms, easing: 'linear', fill: 'both' });
        a.startTime = t;
        return a;
      });
      const mine = { from: p, v0, target, t0: t, s, config, ms, anims, onRest };
      run = mine;
      held = target;
      paint(target);   // underneath the animation: what shows once it ends
      anims[0]?.finished.then(() => {
        if (run !== mine) return;
        for (const a of anims) a.cancel();
        run = null;
        onRest?.();
      }, () => {});
      return track;
    },
    // Stop where it is now (its look stays).
    stop() { halt(); return track; },
  };
  paint(value);
  return track;
}

// ---------------------------------------------------------------- show and hide

// An element that the app shows and hides with `hidden` moves in after it is shown and out
// before it is hidden. Its progress runs from 0 (hidden, at `from`) to 1 (shown, as styled).
// Interrupted part-way it turns round from where it is, at the speed it has, on a spring;
// called again and again, it heads for the latest state, once. Only transform and opacity
// move, on the compositor.
//
//   from    the hidden pose: { x, y (px), scale, opacity } (default: a fade with a slight scale)
//   arrive  the duration token for showing (default 'medium'); leave, for hiding ('fast')
//   origin  transform-origin while it moves
//   ease    the curve for showing. By default the stylesheet's rule: 'spring' when the pose
//           moves or grows (it travels into its place), 'arrive' when it only fades. Hiding
//           takes 'leave' when it moves (it goes somewhere), 'arrive' when it only fades.
//   instant there at once, whatever the stop (e.g. reset before the element is next shown)
//   onDone  called when it has arrived (or, hiding, once it is hidden)

const DEFAULT_FROM = { x: 0, y: 0, scale: 0.98, opacity: 0 };
const live = new WeakMap(); // element -> { target, anim, model, opts }

export const show = (el, opts) => setShown(el, true, opts);
export const hide = (el, opts) => setShown(el, false, opts);
export const shown = (el) => (live.has(el) ? live.get(el).target === 1 : !el.hidden);

// The pose at progress p.
export function pose(p, from = DEFAULT_FROM) {
  const f = { ...DEFAULT_FROM, ...from };
  const q = 1 - p;
  const parts = [];
  if (f.x || f.y) parts.push(`translate(${(f.x * q).toFixed(2)}px, ${(f.y * q).toFixed(2)}px)`);
  if (f.scale !== 1) parts.push(`scale(${(1 + (f.scale - 1) * q).toFixed(4)})`);
  return {
    transform: parts.length ? parts.join(' ') : 'none',
    opacity: Math.min(1, Math.max(0, f.opacity + (1 - f.opacity) * p)).toFixed(3),
  };
}

const now = () => document.timeline?.currentTime ?? performance.now();

// Where a model is at time t: [progress, progress per ms].
function sample(model, t) {
  const e = Math.max(0, t - model.t0);
  if (model.kind === 'curve') {
    const u = Math.min(1, e / model.dur);
    const span = model.p1 - model.p0;
    return [model.p0 + span * model.ease(u), u >= 1 ? 0 : (span * easingSlope(model.ease, u)) / model.dur];
  }
  const [x, v] = springStep(model.p0 - model.p1, model.v0 * 1000, e / 1000, model.config);
  return e >= model.dur ? [model.p1, 0] : [model.p1 + x, v / 1000];
}

function setShown(el, on, opts = {}) {
  const target = on ? 1 : 0;
  const st = live.get(el);
  if (st && st.target === target) return;                    // already heading there
  if (!st && el.hidden === !on) return;                        // already there, at rest
  const from = { ...DEFAULT_FROM, ...(opts.from || st?.opts.from) };
  const t = now();
  const dur = opts.instant ? 0 : duration(on ? (opts.arrive || 'medium') : (opts.leave || 'fast'));
  st?.anim.cancel();
  if (dur <= 0 || typeof el.animate !== 'function') {          // Off: at once
    live.delete(el);
    el.hidden = !on;
    opts.onDone?.();
    return;
  }
  let model, keyframes;
  if (st) {
    // Turned round part-way: a spring from here, at this speed, with no bounce.
    const [p, v] = sample(st.model, t);
    const config = springForDuration(dur / 1000);
    model = { kind: 'spring', p0: p, v0: v, p1: target, t0: t, config };
    keyframes = springKeyframes(model, from);
    model.dur = keyframes.dur;
  } else {
    const travels = !!(from.x || from.y || from.scale !== 1);
    const ease = easing(on ? (opts.ease || (travels ? 'spring' : 'arrive')) : (travels ? 'leave' : 'arrive'));
    model = { kind: 'curve', p0: 1 - target, p1: target, t0: t, dur, ease: parseEasing(ease), css: ease };
    keyframes = [pose(model.p0, from), pose(model.p1, from)];
    keyframes.dur = dur;
  }
  if (on) el.hidden = false;
  if (opts.origin) el.style.transformOrigin = opts.origin;
  const anim = el.animate(keyframes, {
    duration: keyframes.dur,
    easing: model.kind === 'curve' ? model.css : 'linear',
    fill: 'both',
  });
  anim.startTime = t;
  const state = { target, anim, model, opts: { ...opts, from } };
  live.set(el, state);
  anim.finished.then(() => {
    if (live.get(el) !== state) return;
    live.delete(el);
    if (!on) el.hidden = true;
    anim.cancel();
    if (opts.origin) el.style.transformOrigin = '';
    opts.onDone?.();
  }, () => {});
}

// A spring sampled into keyframes, one per 1/60 s, so the browser plays it on the compositor.
function springKeyframes(model, from) {
  const step = 1000 / 60;
  const pts = [];
  let x = model.p0 - model.p1, v = model.v0 * 1000, t = 0;
  pts.push(x);
  while (t < 2000) {
    [x, v] = springStep(x, v, step / 1000, model.config);
    t += step;
    pts.push(x);
    if (Math.abs(x) < 0.001 && Math.abs(v) < 0.01) break;
  }
  pts[pts.length - 1] = 0;
  const frames = pts.map((xi, i) => ({ ...pose(model.p1 + xi, from), offset: i / (pts.length - 1) }));
  frames.dur = t;
  return frames;
}

// ---------------------------------------------------------------- glide

// Move an element's transform to a new place, { x, y (px), sx, sy (scale) }, on the spring,
// played by the browser on the compositor. Called again before it has arrived, it turns
// toward the new place from where it is, at the speed it has: nothing jumps, and only the
// latest place counts. At Full it takes the `arrive` duration token (default 'medium') with
// the spring's own little life; at Reduced half that, with no bounce; at Off it is there at
// once (and with `arrive: null`, at every stop). `from` is where it starts when it is not
// already moving (default: where it was last sent). The resting transform is left on the
// element's style, so a cancelled animation, or an element taken out of the page part-way,
// is never left in a half state.

const glides = new WeakMap(); // element -> { model, anim }, while it moves
const resting = new WeakMap(); // element -> where it was last sent
const KEYS = ['x', 'y', 'sx', 'sy'];
const REST = { x: 0, y: 0, sx: 1, sy: 1 };

export const glideTransform = (p) => {
  const q = { ...REST, ...p };
  return `translate(${q.x.toFixed(2)}px, ${q.y.toFixed(2)}px) scale(${q.sx.toFixed(4)}, ${q.sy.toFixed(4)})`;
};

// Where a glide is at time t: { at, v } per key (v in units per second).
function glideAt(model, t) {
  const e = Math.max(0, t - model.t0) / 1000;
  const at = {}, v = {};
  for (const k of KEYS) {
    if (e * 1000 >= model.dur) { at[k] = model.to[k]; v[k] = 0; continue; }
    const [x, vx] = springStep(model.from[k] - model.to[k], model.v[k], e, model.config);
    at[k] = model.to[k] + x;
    v[k] = vx;
  }
  return { at, v };
}

export function glide(el, to, { arrive = 'medium', from } = {}) {
  to = { ...REST, ...to };
  const t = now();
  const st = glides.get(el);
  let start, vel;
  if (st) ({ at: start, v: vel } = glideAt(st.model, t));
  else { start = { ...REST, ...(from || resting.get(el) || to) }; vel = { x: 0, y: 0, sx: 0, sy: 0 }; }
  st?.anim.cancel();
  glides.delete(el);
  resting.set(el, to);
  el.style.transform = glideTransform(to);
  const ms = arrive ? duration(arrive) : 0;
  const still = KEYS.every((k) => Math.abs(start[k] - to[k]) < 1e-3 && Math.abs(vel[k]) < 1e-3);
  if (ms <= 0 || still || typeof el.animate !== 'function') return;
  const model = { from: start, v: vel, to, t0: t, config: springFor(ms) };
  // Sampled once per 1/60 s until every part has settled.
  const step = 1000 / 60;
  const frames = [];
  let s = { ...start }, sv = { ...vel }, e = 0;
  frames.push(glideTransform(s));
  while (e < 2000) {
    for (const k of KEYS) {
      const [x, v] = springStep(s[k] - to[k], sv[k], step / 1000, model.config);
      s[k] = to[k] + x; sv[k] = v;
    }
    e += step;
    frames.push(glideTransform(s));
    if (KEYS.every((k) => Math.abs(s[k] - to[k]) < (k[0] === 's' ? 1e-4 : 0.05) && Math.abs(sv[k]) < (k[0] === 's' ? 1e-3 : 0.5))) break;
  }
  frames[frames.length - 1] = glideTransform(to);
  model.dur = e;
  const anim = el.animate(frames.map((transform) => ({ transform })), { duration: e, easing: 'linear' });
  anim.startTime = t;
  const state = { model, anim };
  glides.set(el, state);
  anim.finished.then(() => { if (glides.get(el) === state) glides.delete(el); }, () => {});
}
