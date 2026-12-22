// Holding output for a moment around a resize (POLISH-0009).
//
// On a size change a full-screen program (a pager, an editor) clears its screen and draws it
// again. The redraw comes in several pieces, and over a real network they can reach the
// browser a frame or more apart, so the cleared or half-drawn screen was painted on its own
// for a frame. The redraw can start before the news of the size change, or come a good while
// after it. So:
//
//   - From the moment this device asks for a size (`begin`), output is held until the size
//     comes (`maxMs` at most: a size asked for may never come).
//   - When the size comes (`size`) and nothing was held, it is applied at once; the next
//     output within `waitMs` is taken for the redraw and held. If output was held, it stays
//     held with the size change queued after it.
//   - A redraw being held is written in one piece, in order with the size change, once
//     nothing more has arrived for `quietMs`, and at the latest `capMs` after it began.
//
// A program that only clears, or never redraws, still shows when the hold ends; one that never
// stops writing is held for `capMs` at most. Outside these moments output is written the moment
// it arrives.
//
// xterm's synchronized output (mode 2026, which it already honours when a program sends it)
// is no help here: begun before the resize, it would keep the resized canvas blank until it
// ended, and these programs do not send it.
//
// Pure (timers only), so it runs under Node too.

export function redrawHold(write, { quietMs = 24, capMs = 120, maxMs = 250, waitMs = 500 } = {}) {
  let ops = null;       // while holding: chunks (Uint8Array) and size changes (functions), in order
  let settling = false; // the redraw is coming in: end on quiet or at the cap
  let awaitUntil = 0;   // a size change was applied: output until then starts a hold
  let maxTimer = 0, capTimer = 0, quietTimer = 0;

  function stop() {
    clearTimeout(maxTimer);
    clearTimeout(capTimer);
    clearTimeout(quietTimer);
    const held = ops || [];
    ops = null;
    settling = false;
    awaitUntil = 0;
    return held;
  }
  function release() {
    let chunks = [];
    const flush = () => { if (chunks.length) write(join(chunks)); chunks = []; };
    for (const op of stop()) {
      if (typeof op === 'function') { flush(); op(); } else chunks.push(op);
    }
    flush();
  }
  function settle() {
    settling = true;
    clearTimeout(maxTimer);
    capTimer = setTimeout(release, capMs);
    quietTimer = setTimeout(release, quietMs);
  }

  return {
    // This device has asked for a size: hold output until it comes.
    begin() {
      if (ops) return;
      stop();
      ops = [];
      maxTimer = setTimeout(release, maxMs);
    },
    // A size change has come from the server; apply() applies it. `resized` says it changes
    // the grid (else there is no redraw to wait for).
    size(apply, resized) {
      if (ops && ops.some((op) => typeof op !== 'function') && resized) {
        // The redraw has started already: keep it, the size change in its place.
        ops.push(apply);
        if (!settling) settle();
        return;
      }
      release();
      apply();
      awaitUntil = resized ? Date.now() + waitMs : 0;
    },
    // Output that has arrived: true when it is held (and will be written later).
    take(chunk) {
      if (!ops && awaitUntil) {
        if (Date.now() < awaitUntil) { ops = []; settle(); }
        awaitUntil = 0;
      }
      if (!ops) return false;
      ops.push(chunk);
      if (settling) {
        clearTimeout(quietTimer);
        quietTimer = setTimeout(release, quietMs);
      }
      return true;
    },
    // Ends any hold now, applying what was held.
    release,
    // Ends any hold, dropping what was held (the view has moved to another connection).
    drop: stop,
  };
}

function join(chunks) {
  if (chunks.length === 1) return chunks[0];
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0));
  let at = 0;
  for (const c of chunks) { out.set(c, at); at += c.length; }
  return out;
}
