// Whether the line at a session's cursor holds text not sent (SPEC-0015). One rule, used by
// the host (agent-hub.js, the authority: it sees every device's input) and by the page
// (app.js, for its own report), so the two never disagree.
//
// The line is the owner's unless it is known to be clear. It is clear only when the last
// thing typed was a bare Enter (a carriage return on its own, as the Enter key sends it),
// and not when that Enter could have made a new line instead of sending:
//   - after Escape (Alt+Enter, and Shift+Enter in the terminals that send it so),
//   - after a backslash (a shell's line continuation, and the coding agents' "\ Enter"),
//   - a line feed (Ctrl+J, which coding agents take as a new line),
//   - inside a paste (bracketed: everything up to its end is text).
// Anything else, including keys that move the cursor or recall history and bytes sent raw,
// leaves the line the owner's. An agent's own draft makes it the agent's, unless the owner's
// text is already there.
//
// state: { state: 'clean' | 'owner' | 'agent', tail } (tail: the last character seen, so a
// backslash and its Enter in two messages are still seen together). Pure: no clock here.

const PASTE_END = '\x1b[201~';

// The line after `text` was typed. by: 'owner' | 'agent'.
export function nextLine(prev, text, by = 'owner') {
  const was = prev?.state || null;
  const tail0 = prev?.tail || '';
  if (typeof text !== 'string' || !text) return prev || null;
  let state;
  const last = text[text.length - 1];
  const before = text.length > 1 ? text[text.length - 2] : tail0;
  if (last === '\r' && before !== '\\' && before !== '\x1b' && !openPaste(text)) {
    state = 'clean';
  } else {
    state = by === 'agent' ? 'agent' : 'owner';
  }
  // The owner's own text with an agent's draft after it is still the owner's.
  if (state === 'agent' && was === 'owner') state = 'owner';
  return { state, tail: last };
}

// Whether the text leaves a bracketed paste open (its Enter would be inside the paste).
function openPaste(text) {
  const start = text.lastIndexOf('\x1b[200~');
  return start >= 0 && text.indexOf(PASTE_END, start) < 0;
}

// Raw bytes (not text the page typed): the owner's, whatever they hold.
export const rawLine = (prev) => ({ state: 'owner', tail: prev?.tail || '' });
