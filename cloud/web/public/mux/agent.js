// This device's side of agent control (SPEC-0015).
//
// The page's socket to the session on screen is also how agents reach this device: the host
// sends { t: 'agent', n, op, args, by } and this module does it, as the owner's own tap would,
// then answers { t: 'agent-reply', n, ok, result | error } (n 0 wants no answer). Before each
// answer, and whenever it changes, the page reports its state ({ t: 'agent-state' }: the
// device's name and kind, its grid, input mode, what panel shows, whether the line at the
// cursor holds text not sent), so the host can answer agents from memory.
//
// Each change an agent makes is shown here with its name (agent-ui.js). Rules kept here as
// well as on the host: a show never discards unsaved edits, a draft never types over text not
// sent, and settings are changed only to values their own row in settings.js allows.

import * as settings from './settings.js';
import { agentNote, linkCard, askCard, askDone, dropAll, initAgentUi } from './agent-ui.js';
import { duration, easing } from './motion.js';
import { platformName } from './keys.js';
import { current as currentTheme, forgetPress } from './theme.js';

// One page, one device: an id kept for the tab's life (a reload keeps it).
export function deviceId() {
  try {
    let id = sessionStorage.getItem('tyrant.deviceId');
    if (!id) { id = Math.random().toString(36).slice(2, 12); sessionStorage.setItem('tyrant.deviceId', id); }
    return id;
  } catch { return 'page'; }
}

// ---------------------------------------------------------------- settings, generically

// What a setting accepts, in words, and the value an agent's value stands for (or undefined).
function allowed(def) {
  switch (def.type) {
    case 'toggle': return 'true or false';
    case 'stepper': return `${def.min} to ${def.max}`;
    case 'choice': return `one of: ${def.options.map(([v, l]) => (String(v) === l ? v : `${v} (${l})`)).join(', ')}`;
    case 'slider': return `one of: ${def.stops.map(([v, l]) => (String(v) === l ? v : `${v} (${l})`)).join(', ')}`;
    case 'font': return `one of: ${(window.tyrantTermFont?.choices() || []).map((p) => (p.id === p.name ? p.id : `${p.id} (${p.name})`)).join(', ')}`;
    case 'text': return `text, at most ${def.max || 32} characters`;
    default: return 'set in the settings sheet only';
  }
}
function coerce(def, v) {
  switch (def.type) {
    case 'toggle':
      if (v === true || v === 'true' || v === 'on') return true;
      if (v === false || v === 'false' || v === 'off') return false;
      return undefined;
    case 'stepper': {
      const n = Number(v);
      return Number.isInteger(n) && n >= def.min && n <= def.max ? n : undefined;
    }
    case 'choice': return def.options.find(([x, l]) => String(x) === String(v) || l.toLowerCase() === String(v).toLowerCase())?.[0];
    case 'slider': return def.stops.find(([x, l]) => String(x) === String(v) || l.toLowerCase() === String(v).toLowerCase())?.[0];
    case 'font': {
      const p = (window.tyrantTermFont?.choices() || []).find((x) => x.id === v || x.name.toLowerCase() === String(v).toLowerCase());
      return p?.id;
    }
    case 'text': {
      const s = typeof v === 'string' ? v.trim() : '';
      return s && s.length <= (def.max || 32) && !/[\p{Cc}\p{Cf}]/u.test(s) ? s : undefined;
    }
    default: return undefined;
  }
}
const describe = (def) => ({ key: def.key, label: def.label, hint: def.hint || '', type: def.type, value: settings.get(def.key), allowed: allowed(def) });
const agentSettings = () => settings.SETTINGS;

// ---------------------------------------------------------------- the channel

// hooks, from app.js: what the page can do and what it shows.
//   send(obj)                  over the session's socket; false if not connected
//   currentKey()               the session on screen
//   grid()                     { cols, rows } this device's screen fits
//   mode()                     'inline' | 'raw'
//   setAutocorrect(value)      'on' | 'off' as the top-bar switch, for the session on screen;
//                              'auto': that session follows the Autocorrect setting again
//   sessionChoice()            true if the session on screen has the switch's own choice
//   unsent()                   true if the line at the cursor holds text typed here, not sent
//   sending()                  true while a message the owner sent here waits for its Enter
//   typeDraft(text)            type text at the cursor, marked as the agent's; false if it could not
//   files                      the files panel (files.js)
//   textView                   { open(), close(), isOpen() }
//   scrollback, term           the terminal and its scrollback (history.js)
//   knowsHost(hostId)          whether this device can reach that host
//   focusSession(hostId, sid)  switch to a session; false if this device does not know its host
//   setKeys(keys)              the agent's keys on the key bar
export function createAgentChannel(hooks) {
  initAgentUi(hooks.uiHost);
  const id = deviceId();
  let last = '';

  function state() {
    const g = hooks.grid();
    const panel = hooks.textView.isOpen() ? { kind: 'text' } : hooks.files.state();
    // The theme in use, and the choice when it follows the device ("light (system)").
    const choice = String(settings.get('theme') || 'system');
    const theme = choice === 'system' ? `${currentTheme()} (system)` : currentTheme();
    return {
      device: { id, name: String(settings.get('deviceName') || platformName()), kind: platformName() },
      state: { cols: g.cols, rows: g.rows, theme, mode: hooks.mode(), autocorrect: settings.get('autocorrect'), acSession: hooks.sessionChoice(), visible: document.visibilityState === 'visible', panel, unsent: hooks.unsent() },
    };
  }
  // Sent when it differs from what the host last had (or always, after a new connection).
  function report(force = false) {
    const s = JSON.stringify(state());
    if (!force && s === last) return;
    if (hooks.send({ t: 'agent-state', ...JSON.parse(s) })) last = s;
  }
  // Reported on what changes it, not by measuring all the time: a page whose owner never uses
  // agents does no work for them. Once an agent has acted here, a cheap look each second as
  // well catches what has no event (a panel's line, the theme following the device).
  let watching = false;
  const soon = () => queueMicrotask(() => report());
  document.addEventListener('visibilitychange', soon);
  window.addEventListener('resize', soon);
  settings.onChange(soon);
  const watch = () => { if (!watching) { watching = true; setInterval(() => report(), 1000); } };

  const reply = (n, ok, body) => {
    report(true);
    if (n) hooks.send({ t: 'agent-reply', n, ok, ...(ok ? { result: body ?? null } : { error: String(body) }) });
  };

  const refuse = (msg) => { throw Object.assign(new Error(msg), { refusal: true }); };

  // Done once the panel has what it was asked for (a file read), so the state reported with the
  // answer is what the owner sees.
  async function show(a, key) {
    const f = hooks.files;
    if (a.kind !== 'output' && f.dirty) refuse('The owner has unsaved edits in the files panel; nothing was shown.');
    // Anything that covers the terminal or takes the keyboard waits until the owner is not in
    // the middle of something here: their keys must keep going where they meant them.
    if (a.kind !== 'output' && a.kind !== 'close') {
      const busy = hooks.busy();
      if (busy) refuse(`Not now: ${busy}. Nothing was shown; to tell them, use notify op=toast or notify op=attention.`);
    }
    if (a.kind === 'output') {
      if (hooks.textView.isOpen()) hooks.textView.close();
      if (a.to === 'bottom') { hooks.scrollback.toBottom(); return { found: true }; }
      return findOutput(a.find);
    }
    if (a.kind === 'text') { hooks.textView.open(); return null; }
    if (a.kind === 'close') {
      if (hooks.textView.isOpen()) hooks.textView.close();
      if (f.isOpen) f.close();
      return null;
    }
    if (hooks.textView.isOpen()) hooks.textView.close();
    if (a.kind === 'file') await f.open(key, { path: a.path, line: a.line || null, endLine: a.endLine || null, want: a.mode === 'view' ? null : a.mode });
    else if (a.kind === 'diff') await f.open(key, { path: a.path, diff: true });
    else if (a.kind === 'changes') await f.open(key, { tab: 'changes' });
    else if (a.kind === 'folder') {
      await f.open(key, { tab: 'browse', root: a.path });
      // The folder is read after the panel opens: answer once it shows (or soon, regardless).
      for (let i = 0; i < 40 && f.state()?.path !== a.path; i++) await new Promise((r) => setTimeout(r, 50));
    }
    else refuse(`This page cannot show "${a.kind}"; it may be out of date (reload it).`);
    return null;
  }

  // The latest line holding the text, scrolled to and marked for a moment.
  function findOutput(text) {
    const { term, scrollback } = hooks;
    const buf = term.buffer.normal;
    for (let y = buf.length - 1; y >= 0; y--) {
      const line = buf.getLine(y);
      if (!line || !line.translateToString(true).includes(text)) continue;
      let top = scrollback.scrollToLine(y);
      if (top == null && y >= buf.baseY) top = term.element.offsetTop + (y - buf.baseY) * (scrollback.ch || 16);
      if (top != null) mark(top, scrollback.ch || 16);
      return { found: true, line: buf.length - y };
    }
    return { found: false };
  }
  function mark(top, h) {
    const m = document.createElement('div');
    m.className = 'agent-find';
    m.style.top = `${top}px`;
    m.style.height = `${h}px`;
    hooks.scrollback.scroller.append(m);
    const ms = Math.max(duration('slow'), 1) * 6;
    if (typeof m.animate !== 'function' || !duration('slow')) { setTimeout(() => m.remove(), 2000); return; }
    m.animate([{ opacity: 0 }, { opacity: 1, offset: 0.1 }, { opacity: 1, offset: 0.7 }, { opacity: 0 }], { duration: ms, easing: easing('arrive') })
      .finished.then(() => m.remove(), () => m.remove());
  }

  function setting(a) {
    if (a.op === 'list') return agentSettings().map(describe);
    const def = agentSettings().find((d) => d.key === a.key);
    if (!def) refuse(`There is no setting "${a.key}". Settings: ${agentSettings().map((d) => d.key).join(', ')}.`);
    if (a.op === 'get') return describe(def);
    const v = coerce(def, a.value);
    if (v === undefined) refuse(`${def.label} (${def.key}) takes ${allowed(def)}.`);
    if (def.key === 'autocorrect') notWhileTyping('autocorrect');
    forgetPress(); // the agent's change cross-fades, not a reveal from the owner's last tap
    settings.set(def.key, v);
    return describe(def);
  }

  // Autocorrect decides where the next keys go: not changed under the owner's fingers.
  function notWhileTyping(what) {
    const busy = hooks.busy();
    if (busy) refuse(`Not now: ${busy}, and changing ${what} would change where their next keys go. Nothing changed; tell them with notify op=toast instead.`);
  }

  async function handle(msg) {
    const { n = 0, op, args = {}, by } = msg;
    if (op !== 'state') watch();
    const who = by?.agent || 'An agent';
    let result = null;
    try {
      const key = hooks.currentKey();
      switch (op) {
        case 'show': result = await show(args, key); break;
        case 'setting': result = setting(args); break;
        case 'input-mode': notWhileTyping('autocorrect'); hooks.setAutocorrect(args.value === 'on' || args.value === 'off' ? args.value : 'auto'); result = { mode: hooks.mode() }; break;
        case 'draft': {
          if (hooks.password()) refuse('The session is at a password prompt; nothing was typed.');
          if (hooks.unsent()) refuse('There is text on the line at the cursor that the owner has not sent; nothing was typed.');
          // Its keys would be held until after the owner's Enter, and reach the host late.
          if (hooks.sending()) refuse('A message the owner sent is still going in; nothing was typed.');
          const typed = hooks.typeDraft(String(args.text || ''));
          if (typed === 'cursor') refuse('With autocorrect on, this device cannot tell where the cursor is in what is running there, so nothing was typed. Try again at a shell prompt, or use notify op=link copy=... for the owner to paste.');
          if (!typed) refuse('The device is not connected to the session right now; nothing was typed.');
          break;
        }
        case 'keys': hooks.setKeys(Array.isArray(args.keys) ? args.keys : []); break;
        case 'toast': agentNote(who, String(args.text || ''), { message: true }); break;
        case 'link': linkCard({ url: args.url, copy: args.copy, label: args.label }, who); break;
        case 'focus':
          // Answer first: switching closes this session's connection, which carries the reply.
          if (!hooks.knowsHost(args.host)) refuse('This device does not know that host; it cannot switch to the session.');
          {
            // Checked at the moment of switching: keys the owner is typing must not land in
            // another session.
            const busy = hooks.busy();
            if (busy) refuse(`Not now: ${busy}, and switching would send their keys to another session. Nothing changed; to point them at it, use notify op=attention session=... or notify op=toast.`);
          }
          reply(n, true, null);
          if (by?.what) agentNote(who, by.what);
          hooks.focusSession(args.host, args.sid);
          return;
        case 'ask': askCard(args, who, (askId, choice) => hooks.send({ t: 'agent-answer', id: askId, choice })); break;
        case 'ask-done': askDone(args.id, args.label); break;
        case 'note': case 'state': break;
        case 'agents-off': dropAll(); hooks.setKeys([]); break;
        default: refuse(`This page does not know "${op}"; it may be out of date (reload it).`);
      }
    } catch (e) {
      if (!e.refusal) console.error(e);
      reply(n, false, e.refusal ? e.message : `The device failed: ${e.message}`);
      return;
    }
    // Shown here as the agent's doing (a message speaks for itself; a question is its own card).
    if (by?.what && op !== 'toast' && op !== 'ask' && op !== 'link') agentNote(who, by.what);
    reply(n, true, result);
  }

  return {
    handle,
    // A new socket: the host knows nothing of this page yet.
    connected() { last = ''; report(true); },
    report,
  };
}
