// The maths of motion (SPEC-0013), with no page in it, so it runs under Node too: a real
// spring, the curves the stylesheet uses, easing functions evaluated in script, velocity from
// pointer samples, and the give of a surface pulled past its limit. motion.js puts these on
// the page.
//
// A spring is described by two numbers, each one thing you can see:
//   response      the time of one swing, in seconds, as if there were no damping: how quick.
//   dampingRatio  1 settles without passing the target; below 1 it passes it a little and
//                 comes back (0.8 is about 1.5 %); above 1 it creeps in: how lively.
// Stiffness and damping (with a mass of 1) follow from these: stiffness = (2π / response)²,
// damping = 4π · dampingRatio / response.

const TAU = Math.PI * 2;

export const springConstants = ({ response, dampingRatio }) => ({
  stiffness: (TAU / response) ** 2,
  damping: (2 * TAU * dampingRatio) / response,
});

// Advance a spring's state by dt seconds, exactly: the closed-form solution of the damped
// oscillator, so the result is the same whether it is reached in one step or a hundred, at
// 30, 60 or 120 frames a second. x is the distance from the target, v the velocity.
export function springStep(x, v, dt, { response, dampingRatio }) {
  const w = TAU / response;
  const z = dampingRatio;
  if (Math.abs(z - 1) < 1e-6) {
    const b = v + w * x;
    const e = Math.exp(-w * dt);
    return [e * (x + b * dt), e * (v - w * b * dt)];
  }
  if (z < 1) {
    const a = z * w;
    const wd = w * Math.sqrt(1 - z * z);
    const B = (v + a * x) / wd;
    const e = Math.exp(-a * dt), c = Math.cos(wd * dt), s = Math.sin(wd * dt);
    return [e * (x * c + B * s), e * ((wd * B - a * x) * c - (a * B + wd * x) * s)];
  }
  const q = w * Math.sqrt(z * z - 1);
  const r1 = -z * w + q, r2 = -z * w - q;
  const c2 = (v - r1 * x) / (r2 - r1), c1 = x - c2;
  const e1 = Math.exp(r1 * dt), e2 = Math.exp(r2 * dt);
  return [c1 * e1 + c2 * e2, r1 * c1 * e1 + r2 * c2 * e2];
}

// A value pulled toward a target. Retarget it at any moment and it carries on from where it
// is, at the speed it has: nothing jumps. It comes to rest, exactly on the target, once it
// is within restDelta of it and slower than restSpeed (both in the value's own units).
export class Spring {
  constructor({ response = 0.35, dampingRatio = 0.82, value = 0, velocity = 0, target = value, restDelta = 0.01, restSpeed = 0.05 } = {}) {
    this.config = { response, dampingRatio };
    this.value = value;
    this.velocity = velocity;
    this.target = target;
    this.restDelta = restDelta;
    this.restSpeed = restSpeed;
    this.settle();
  }

  get atRest() { return this.value === this.target && this.velocity === 0; }

  // Head somewhere else, keeping position and velocity (optionally a new velocity, e.g. the
  // finger's at the moment it lets go).
  retarget(target, velocity = this.velocity) {
    this.target = target;
    this.velocity = velocity;
    this.settle();
  }

  // Put it somewhere at once (a finger holding it).
  jump(value, velocity = 0) {
    this.value = value;
    this.velocity = velocity;
  }

  step(dt) {
    if (this.atRest || dt <= 0) return this.value;
    const [x, v] = springStep(this.value - this.target, this.velocity, dt, this.config);
    this.value = this.target + x;
    this.velocity = v;
    this.settle();
    return this.value;
  }

  settle() {
    if (Math.abs(this.value - this.target) < this.restDelta && Math.abs(this.velocity) < this.restSpeed) {
      this.value = this.target;
      this.velocity = 0;
    }
  }
}

// How long a spring takes to come to rest, moving from 0 to 1 (or from `from` with `velocity`),
// to within `precision`. Found by stepping, which the closed form makes exact.
export function settleTime(config, { from = 0, velocity = 0, precision = 0.001, dt = 1 / 1000, limit = 10 } = {}) {
  let x = from - 1, v = velocity, t = 0, lastOut = 0;
  while (t < limit) {
    [x, v] = springStep(x, v, dt, config);
    t += dt;
    if (Math.abs(x) >= precision) lastOut = t;
    else if (t - lastOut > 0.2 && Math.abs(v) < precision * 10) return lastOut;
  }
  return limit;
}

// How far past 1 a spring from 0 to 1, from rest, goes (0 when it never passes it).
export function overshoot(config, { dt = 1 / 1000, limit = 4 } = {}) {
  let x = -1, v = 0, most = 0;
  for (let t = 0; t < limit; t += dt) {
    [x, v] = springStep(x, v, dt, config);
    if (x > most) most = x;
  }
  return most;
}

// Critically damped, the time of one undamped swing follows from the settle time: a critically
// damped spring from rest is within p of its target after ωt = c, where (1 + c)e^-c = p.
function criticalOmegaTime(precision) {
  let c = 1;
  for (let i = 0; i < 60; i++) c = Math.log((1 + c) / precision);
  return c;
}

// The spring with no bounce that settles in `seconds`: used for show and hide reversed
// part-way, and for the Reduced stop.
export function springForDuration(seconds, precision = 0.001) {
  const w = criticalOmegaTime(precision) / Math.max(seconds, 1e-4);
  return { response: TAU / w, dampingRatio: 1 };
}

// The same spring at the Reduced stop: half the time, and no bounce.
export function reducedSpring(config) {
  return springForDuration(settleTime(config) / 2);
}

// The spring as a CSS easing curve: its path from 0 to 1, from rest, sampled at even steps
// over its settle time. The stylesheet's --ease-spring is this string for its spring.
export function springEasing(config, steps = 32) {
  const T = settleTime(config);
  const pts = [0];
  let x = -1, v = 0;
  const dt = T / steps;
  for (let i = 1; i < steps; i++) {
    [x, v] = springStep(x, v, dt, config);
    pts.push(Math.round((1 + x) * 1000) / 1000);
  }
  pts.push(1);
  return `linear(${pts.join(', ')})`;
}

// ---------------------------------------------------------------- easing functions

// A CSS cubic-bezier as a function of time (0..1) to progress, solved by Newton's method
// with bisection to fall back on, as browsers do.
export function cubicBezier(x1, y1, x2, y2) {
  const cx = 3 * x1, bx = 3 * (x2 - x1) - cx, ax = 1 - cx - bx;
  const cy = 3 * y1, by = 3 * (y2 - y1) - cy, ay = 1 - cy - by;
  const sx = (t) => ((ax * t + bx) * t + cx) * t;
  const sy = (t) => ((ay * t + by) * t + cy) * t;
  const dx = (t) => (3 * ax * t + 2 * bx) * t + cx;
  const solve = (x) => {
    let t = x;
    for (let i = 0; i < 8; i++) {
      const e = sx(t) - x;
      if (Math.abs(e) < 1e-7) return t;
      const d = dx(t);
      if (Math.abs(d) < 1e-6) break;
      t -= e / d;
    }
    let lo = 0, hi = 1;
    t = x;
    while (lo < hi) {
      const e = sx(t);
      if (Math.abs(e - x) < 1e-7) return t;
      if (x > e) lo = t; else hi = t;
      if (hi - lo < 1e-9) return t;
      t = (lo + hi) / 2;
    }
    return t;
  };
  return (x) => (x <= 0 ? 0 : x >= 1 ? 1 : sy(solve(x)));
}

// A CSS linear() curve with evenly spaced points (the form springEasing writes).
function linearPoints(points) {
  return (x) => {
    if (x <= 0) return points[0];
    if (x >= 1) return points[points.length - 1];
    const f = x * (points.length - 1);
    const i = Math.floor(f);
    return points[i] + (points[i + 1] - points[i]) * (f - i);
  };
}

const KEYWORDS = {
  linear: [0, 0, 1, 1], ease: [0.25, 0.1, 0.25, 1], 'ease-in': [0.42, 0, 1, 1],
  'ease-out': [0, 0, 0.58, 1], 'ease-in-out': [0.42, 0, 0.58, 1],
};

// A CSS easing value (a keyword, cubic-bezier() or linear() of evenly spaced points) as a
// function, so script can tell where a running CSS motion is and how fast it is going.
export function parseEasing(css) {
  const s = String(css || '').trim();
  if (KEYWORDS[s]) return cubicBezier(...KEYWORDS[s]);
  let m = /^cubic-bezier\(([^)]*)\)$/.exec(s);
  if (m) {
    const n = m[1].split(',').map(Number);
    if (n.length === 4 && n.every(Number.isFinite)) return cubicBezier(...n);
  }
  m = /^linear\(([^)]*)\)$/.exec(s);
  if (m) {
    const n = m[1].split(',').map((p) => Number(p.trim().split(/\s+/)[0]));
    if (n.length >= 2 && n.every(Number.isFinite)) return linearPoints(n);
  }
  return cubicBezier(...KEYWORDS.ease);
}

// The slope of an easing function at x (progress per unit of time), by a small difference.
export function easingSlope(fn, x, h = 1e-3) {
  const a = Math.max(0, x - h), b = Math.min(1, x + h);
  return b > a ? (fn(b) - fn(a)) / (b - a) : 0;
}

// ---------------------------------------------------------------- the finger

// The velocity of a finger, from its recent positions: a least-squares line through the
// samples of the last `window` ms, so one jittery event does not decide a fling. A finger
// that has stopped before letting go has no velocity.
export class VelocityTracker {
  constructor({ window = 100, stale = 60 } = {}) {
    this.window = window;
    this.stale = stale;
    this.samples = [];
  }

  reset() { this.samples.length = 0; }

  // time in ms (an event's timeStamp), value in px.
  add(time, value) {
    const s = this.samples;
    if (s.length && time < s[s.length - 1][0]) this.reset();
    s.push([time, value]);
    while (s.length > 2 && time - s[0][0] > this.window) s.shift();
  }

  // px per second, as at `now` (ms, defaults to the last sample's time).
  velocity(now) {
    const s = this.samples;
    if (s.length < 2) return 0;
    const last = s[s.length - 1][0];
    if (now != null && now - last > this.stale) return 0;
    let n = 0, mt = 0, mv = 0;
    for (const [t, v] of s) { if (last - t <= this.window) { n++; mt += t; mv += v; } }
    if (n < 2) return 0;
    mt /= n; mv /= n;
    let num = 0, den = 0;
    for (const [t, v] of s) {
      if (last - t > this.window) continue;
      num += (t - mt) * (v - mv);
      den += (t - mt) * (t - mt);
    }
    return den > 0 ? (num / den) * 1000 : 0;
  }
}

// Where a flick would come to rest if left to slow down by itself: a release is judged by
// where it was heading, not only by where the finger stopped. velocity in px/s.
export function project(velocity, decelerationRate = 0.998) {
  return ((velocity / 1000) * decelerationRate) / (1 - decelerationRate);
}

// A surface pulled `offset` px past its limit gives less and less: it moves this far. Never
// more than `dimension`; about half the pull to begin with.
export function rubberband(offset, dimension, constant = 0.55) {
  if (!offset || dimension <= 0) return 0;
  const a = Math.abs(offset);
  return Math.sign(offset) * (1 - 1 / ((a * constant) / dimension + 1)) * dimension;
}
