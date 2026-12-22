// Drafts (GAP-0011): what is kept for each session, when Send can go, and how a draft is sent.
// Pure (no DOM), so the unit tests run it in Node; draft-sheet.js is the sheet around it.
//
// A draft is kept on this device only, one per session by its key (host and tmux id), with
// the session's creation time so a tmux id reused after a restart of tmux is not taken for
// the old session. It never leaves the device until Send.

import { goneKeys } from './session-choice.js';

const KEY = 'tyrant.drafts';

export class DraftStore {
  // storage: a localStorage-like object (getItem, setItem, removeItem).
  constructor(storage) {
    this.storage = storage;
    this.all = {};
    try { this.all = JSON.parse(storage?.getItem(KEY)) || {}; } catch { this.all = {}; }
    if (typeof this.all !== 'object' || Array.isArray(this.all)) this.all = {};
  }

  get(key) { return this.all[key]?.text || ''; }
  has(key) { return !!this.get(key); }

  // Keep text as the draft of a session (created: the session's creation time, if known).
  // Empty text, or only white space, is no draft.
  set(key, text, created) {
    if (!key) return;
    if (!text || !text.trim()) {
      if (!(key in this.all)) return;
      delete this.all[key];
    } else {
      const was = this.all[key];
      this.all[key] = { text, created: created ?? was?.created ?? null };
    }
    this.save();
  }

  delete(key) { this.set(key, ''); }

  // A host's list arrived: drop that host's drafts whose session is not in it, or is another
  // session under the same id (created at another time). Returns the keys dropped.
  prune(hostId, sessions) {
    const gone = goneKeys(this.all, hostId, sessions);
    for (const key of gone) delete this.all[key];
    if (gone.length) this.save();
    return gone;
  }

  save() {
    try {
      if (Object.keys(this.all).length) this.storage?.setItem(KEY, JSON.stringify(this.all));
      else this.storage?.removeItem(KEY);
    } catch {}
  }
}

// The text as it is sent: line endings made one kind, and blank lines and spaces at the end
// dropped (they would only follow the message in the program's prompt).
export function draftToSend(text) {
  return String(text || '').replace(/\r\n?/g, '\n').replace(/\s+$/, '');
}

// Why Send cannot go now, in words for the sheet, or '' when it can. state:
//   text       the draft
//   session    there is a session to send it to
//   ended      the session has ended
//   connected  its connection is open
//   password   the program is asking for a password (echo off)
//   bracketed  the program asked for bracketed paste
//   sending    a send is still going
export function sendBlocker(state) {
  const text = draftToSend(state.text);
  if (!text) return { reason: '', blocked: true };
  const no = (reason) => ({ reason, blocked: true });
  if (state.sending) return no('');
  if (!state.session) return no('No session is open.');
  if (state.ended) return no('This session has ended. The draft is kept here.');
  if (!state.connected) return no('Not connected. The draft is kept; Send works once the session is back.');
  if (state.password) return no('The session is asking for a password. Send works once the prompt is answered.');
  if (text.includes('\n') && !state.bracketed) {
    return no('The program here takes each line break as Enter, so the lines would go one at a time. Make it one line to send it here.');
  }
  return { reason: '', blocked: false };
}

// Wait until the program has taken in what was just pasted: its output answered and then
// went quiet for `quiet` ms, and at least `min` ms have passed; at most `max` ms in all (a
// program that keeps drawing, a spinner, never goes quiet). onOutput(fn) calls fn on each
// piece of output and returns a function that stops it.
export function waitTakenIn(onOutput, { min = 150, quiet = 120, max = 1500, now = () => Date.now() } = {}) {
  return new Promise((resolve) => {
    const start = now();
    let last = 0;
    const stop = onOutput(() => { last = now(); });
    const check = () => {
      const t = now();
      if (t - start >= max || (last && t - start >= min && t - last >= quiet)) {
        stop?.();
        resolve();
        return;
      }
      setTimeout(check, 20);
    };
    setTimeout(check, 20);
  });
}

// Send a draft: the text as one paste, then, once the program has taken it in, Enter. An Enter
// glued to the end of a paste can be swallowed by a coding agent as part of the paste.
// io:
//   paste(text)  paste into the session (the terminal's own paste); false if it could not
//   still()      still the same session (Enter is never pressed in another one)
//   onOutput(fn) see waitTakenIn
//   enter()      press Enter in the session: true, false if it could not, or 'cancelled'
//                when the owner called it off meanwhile (InputHold)
// Returns 'sent', 'not-sent' (nothing went), 'no-enter' (the text went, Enter did not) or
// 'cancelled'.
export async function sendDraft(text, io, timing) {
  if (!io.paste(text)) return 'not-sent';
  await waitTakenIn(io.onOutput, timing);
  if (!io.still()) return 'no-enter';
  const r = io.enter();
  return r === 'cancelled' ? 'cancelled' : r ? 'sent' : 'no-enter';
}

// Input typed while a sent draft waits for its Enter (BUG-0014). Sent at once it would reach
// the program before that Enter and join the message, so it is held, every route alike (keys,
// the inline field, the key bar, a paste, a dropped image), and goes right after the Enter,
// in the order it was typed. app.js puts every input message through take() at the one place
// they are sent; send(payload) sends one for real and says whether it could.
//
// Ctrl+C or a bare Escape while waiting calls the Enter off: what was held goes at once, then
// that key, and the message stays in the program's line unsent (the draft is kept).
//
// If the wait ends without a connection, what was held stays until the same session's screen
// comes back (flush); another session on screen first drops it, after sending it to the old
// one if it still can (app.js). An ended session drops it.
const CANCEL = new Set(['\x03', '\x1b']);

export class InputHold {
  constructor(send) {
    this.send = send;
    this.waiting = false;
    this.cancelled = false;
    this.queue = [];
  }

  // The paste has gone: hold from now on.
  start() {
    this.waiting = true;
    this.cancelled = false;
  }

  // An input message about to go (payload as sent; d: its text, if any). True if it was
  // taken here (it goes later, or has just gone after what was held), false to send it now.
  take(payload, d) {
    if (!this.waiting && !this.queue.length) return false;
    this.queue.push(payload);
    if (this.waiting && CANCEL.has(d)) {
      this.waiting = false;
      this.cancelled = true;
      this.flush();
    }
    return true;
  }

  // The wait is over: Enter through enter() (unless the hold was called off or dropped), then
  // what was held. Returns what sendDraft's enter() returns.
  finish(enter) {
    const was = this.waiting;
    this.waiting = false;
    if (this.cancelled) { this.cancelled = false; return 'cancelled'; }
    const ok = was && !!enter();
    this.flush();
    return ok;
  }

  // Send what was held, in order, as far as it goes. Nothing goes while still waiting.
  flush() {
    while (!this.waiting && this.queue.length && this.send(this.queue[0])) this.queue.shift();
  }

  // Forget it all (another session, or this one ended).
  drop() {
    this.waiting = false;
    this.cancelled = false;
    this.queue = [];
  }
}
