// "Type inline": a hidden native textarea sits on the terminal cursor so the phone keyboard
// can autocorrect, and every change to its value is replayed into the terminal as edits.
//
// The terminal cursor is assumed to sit at the end of `old`; the edit is: move left over the
// unchanged tail, backspace over the removed span, type the inserted text, move right back.
//
// Left, Right and Backspace move by whatever the program's line editor treats as one
// character, and editors disagree about combined characters (measured with tmux):
//
//   text           grapheme (agents)   readline (bash)   code point (zsh)
//   family 👨‍👩‍👧       1                   3                 5
//   flag 🇬🇧          1                   2                 2
//   👍🏽 skin tone     1                   2                 2
//   é (e + U+0301)  1                   1                 2
//   ❤️ (+ VS16)      1                   1                 2
//
// Coding agents (Claude Code; Codex and Ink-based TUIs segment the same way) count grapheme
// clusters. readline counts code points but folds zero-width ones (joiners, combining marks,
// variation selectors) into the character before. zsh's line editor counts plain code points.
// So the diff is computed in the units of the editor on the other end.

export const UNITS = ['grapheme', 'readline', 'codepoint'];

// Mobile/tablet keyboards (especially iOS/iPadOS Smart Punctuation) turn straight quotes into
// curly quotes (" -> “ ”, ' -> ‘ ’) inside native textareas. In a terminal, curly quotes break
// shell/code quoting, and on macOS hosts running Antigravity CLI, U+201C (“) and U+2018 (‘)
// collide with Option+[ / Option+] and accidentally open or switch Agent View.
export function normalizeTerminalPunctuation(str) {
  return String(str || '')
    .replace(/[\u201C\u201D\u201E\u201F]/g, '"')
    .replace(/[\u2018\u2019\u201A\u201B]/g, "'");
}

let segmenter = null;
function graphemes(str) {
  if (typeof Intl === 'undefined' || !Intl.Segmenter) return Array.from(str);
  segmenter ||= new Intl.Segmenter(undefined, { granularity: 'grapheme' });
  return Array.from(segmenter.segment(str), (s) => s.segment);
}

// Characters with no width of their own, as wcwidth() reports them: readline attaches them to
// the character before. (Soft hyphen is Cf but has a width.)
const ZERO_WIDTH = /^(?!­)[\p{Mn}\p{Me}\p{Cf}ᅠ-ᇿ]$/u;
function readlineChars(str) {
  const out = [];
  for (const cp of str) {
    if (out.length && ZERO_WIDTH.test(cp)) out[out.length - 1] += cp;
    else out.push(cp);
  }
  return out;
}

export function splitUnits(str, units = 'grapheme') {
  if (units === 'codepoint') return Array.from(str);
  if (units === 'readline') return readlineChars(str);
  return graphemes(str);
}

// Which units the program in the pane edits in. `agent` and `command` are what the session
// list reports (a detected agent, and the pane's foreground command).
export function editorUnits({ agent, command } = {}) {
  if (agent) return 'grapheme';
  const cmd = String(command || '').replace(/^-/, '').replace(/^.*\//, '');
  if (cmd === 'zsh') return 'codepoint';
  if (cmd === 'bash' || cmd === 'sh') return 'readline';
  return 'grapheme';
}

// What identifies the program in the pane, from a session-list row: an agent, else the
// foreground command. A change means another program is reading the line now.
export function editorKey(row) {
  if (!row) return null;
  return row.agent ? `agent:${row.agent.id}` : `cmd:${String(row.command || '').replace(/^-/, '')}`;
}

// Whether the program the list last reported (`key`, seen at time `asOf`) can be trusted for
// a line that began at `lineAt` (ms). An agent stays put when Enter submits a prompt. A
// shell may have started something with the Enter that began the line, so only a report
// taken a second or more into the line counts.
export function editorKnown(key, asOf, lineAt, settleMs = 1000) {
  if (!key) return false;
  return key.startsWith('agent:') || asOf >= lineAt + settleMs;
}

export function diffEdit(oldStr, newStr, units = 'grapheme') {
  const a = splitUnits(oldStr, units);
  const b = splitUnits(newStr, units);
  let p = 0;
  while (p < a.length && p < b.length && a[p] === b[p]) p++;
  let s = 0;
  while (s < a.length - p && s < b.length - p && a[a.length - 1 - s] === b[b.length - 1 - s]) s++;
  return {
    left: s,
    del: a.length - p - s,
    ins: b.slice(p, b.length - s).join(''),
    right: s,
  };
}

export function editToKeys({ left, del, ins, right }, keys = { left: '\x1b[D', right: '\x1b[C', bs: '\x7f' }) {
  if (!del && !ins) return '';
  return keys.left.repeat(left) + keys.bs.repeat(del) + ins + keys.right.repeat(right);
}

// The keys for an edit when the program on the other end may not be the one we think (the
// session list is a poll behind: a program may have just started or exited). If `sure`, the
// given units are trusted. If not, the edit is sent only when every kind of line editor would
// read the keys the same way, which is true of almost every edit (anything not moving over or
// deleting a combined character); otherwise null, and the caller drops the edit rather than
// risk landing it in the wrong place.
export function planEdit(oldStr, newStr, units = 'grapheme', sure = true) {
  const keys = editToKeys(diffEdit(oldStr, newStr, units));
  if (sure) return keys;
  for (const u of UNITS) if (editToKeys(diffEdit(oldStr, newStr, u)) !== keys) return null;
  return keys;
}

// ---------------------------------------------------------------- no line editor (GAP-0010)
//
// A program with no line editor of its own (a plain `read`, `cat`, a y/n prompt) leaves the
// line to the terminal's line discipline (canonical mode): the erase character deletes the
// last character, and nothing moves the cursor; arrows would arrive as escape codes. There a
// correction backspaces to its first change and types the rest of the line again. The host
// reports the tty's modes (tty.js); TtyWatch below keeps the latest report.

// The keys for an edit with no cursor moves: `erase` (the tty's erase character) back to the
// first change, then the new text and the old tail. Null when it cannot be done: no erase
// character, or (without iutf8, where erase removes one byte) erasing anything not ASCII.
export function planTailEdit(oldStr, newStr, { erase = '\x7f', units = 'codepoint', utf8 = true } = {}) {
  const { left, del, ins } = diffEdit(oldStr, newStr, units);
  if (!del && !ins) return '';
  const a = splitUnits(oldStr, units);
  const gone = a.slice(a.length - left - del).join('');
  if (gone && !erase) return null;
  if (!utf8 && /[^\x00-\x7f]/.test(gone)) return null;
  return erase.repeat(left + del) + ins + a.slice(a.length - left).join('');
}

// The keys for an edit, given what is known of the tty (TtyWatch.view):
//   'editor'  a line editor reads the line: as planEdit, arrows and all.
//   'none'    the line discipline does, or vi (below): no arrows; Backspace counts code
//             points, or tty.units.
//   'unknown' not yet known for this line: no arrows, and only an edit every kind of editor
//             would read the same way (else null: drop it rather than misplace it).
//   null      the host could not read the modes: as planEdit.
export function planLineEdit(oldStr, newStr, { units = 'grapheme', sure = true, tty = null } = {}) {
  if (!tty || tty.kind === 'editor') return planEdit(oldStr, newStr, units, sure);
  if (tty.kind === 'none') return planTailEdit(oldStr, newStr, { erase: tty.erase, utf8: tty.utf8, units: tty.units });
  const keys = planTailEdit(oldStr, newStr, { units: 'codepoint' });
  for (const u of UNITS) if (planTailEdit(oldStr, newStr, { units: u }) !== keys) return null;
  return keys;
}

// The vi family reads keys raw, like a line editor, but a Left arrow in insert mode is not
// safe there: in vi and in vim's compatible mode (`vim -u NONE`) it ends insert mode, and in
// vim it breaks the insert in two for undo and repeat (GAP-0013). Backspace over what was
// just typed works in all of them, so they are treated as having no line editor: a correction
// erases back to its first change and types the rest again. vim, like readline, takes a
// combining mark with the character before. (vi is often vim under another name; tmux
// reports the program as it is running.)
const VI = /^(vi|vim|nvim|view|vimdiff|ex|nvi|rvim|rview)$/;
export const isVi = (cmd) => VI.test(String(cmd || '').replace(/^.*\//, ''));

// The latest report of the tty's modes for the session on screen. ask() makes a request to
// send (with when it was sent), reply() takes the answer. A report counts for a line only if
// it was asked for once the line had begun (`since`, a little after the key that began it, so
// the program has had time to switch).
export class TtyWatch {
  constructor() {
    this.reset();
  }

  // A new connection. `keep`: to the same session, so the last report still stands.
  reset({ keep = false } = {}) {
    this.n = 0;
    this.asked = new Map();
    this.answered = false;
    if (!keep) this.last = null; // { at, canon, echo, erase, utf8 }
  }

  ask(now) {
    const n = ++this.n;
    this.asked.set(n, now);
    if (this.asked.size > 20) this.asked.delete(this.asked.keys().next().value);
    return { t: 'tty', n };
  }

  reply(msg) {
    const at = this.asked.get(msg.n);
    if (at == null) return false;
    this.asked.delete(msg.n);
    this.answered = true;
    if (this.last && this.last.at > at) return false;
    this.last = msg.unknown ? { at, unknown: true } : {
      at, canon: !!msg.canon, echo: !!msg.echo, utf8: msg.utf8 !== false,
      erase: typeof msg.erase === 'string' ? msg.erase : '\x7f',
      vi: isVi(msg.cmd), // the foreground program, as of the same moment
    };
    return true;
  }

  // Echo off in canonical mode: a password prompt, by the latest report.
  get password() {
    return !!this.last && !this.last.unknown && this.last.canon && !this.last.echo;
  }

  view(now, since) {
    if (!this.answered) return { kind: 'unknown' };
    const l = this.last;
    if (!l || l.unknown) return null; // the host could not read it
    if (l.at < since) return { kind: 'unknown' };
    if (l.canon) return { kind: 'none', erase: l.erase, utf8: l.utf8 };
    return l.vi ? { kind: 'none', erase: l.erase || '\x7f', utf8: true, units: 'readline' } : { kind: 'editor' };
  }
}
