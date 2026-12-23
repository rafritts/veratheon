// Keys: the platform, and the bytes a terminal key sends. Every place that turns a key into
// bytes (the inline field, the key bar, keys typed with nothing focused)
// goes through keySeq, so they all agree.

export const isMac = /Mac|iPhone|iPad|iPod/.test(navigator.platform || '') || /Mac OS X/.test(navigator.userAgent);
export const isLinux = /Linux/.test(navigator.platform || '') && !/Android/.test(navigator.userAgent);

// What kind of device this is, from the browser: the default for its name, which agents use
// to tell devices apart (SPEC-0015, TASTE-0177).
export function platformName(ua = navigator.userAgent, touchPoints = navigator.maxTouchPoints || 0) {
  if (/iPhone|iPod/.test(ua)) return 'iPhone';
  if (/iPad/.test(ua) || (/Macintosh/.test(ua) && touchPoints > 1)) return 'iPad';
  if (/Android/.test(ua)) return /Mobile/.test(ua) ? 'Android phone' : 'Android tablet';
  if (/CrOS/.test(ua)) return 'Chromebook';
  if (/Macintosh|Mac OS X/.test(ua)) return 'Mac';
  if (/Windows/.test(ua)) return 'Windows PC';
  if (/Linux/.test(ua)) return 'Linux PC';
  return 'Browser';
}

// The control character for Ctrl plus a key, or null.
export function ctrlify(ch) {
  if (ch.length !== 1) return null;
  const c = ch.toLowerCase();
  if (c >= 'a' && c <= 'z') return String.fromCharCode(c.charCodeAt(0) - 96);
  const map = { '@': '\x00', ' ': '\x00', '[': '\x1b', '\\': '\x1c', ']': '\x1d', '^': '\x1e', '_': '\x1f', '?': '\x7f', '2': '\x00', '3': '\x1b', '4': '\x1c', '5': '\x1d', '6': '\x1e', '7': '\x1f', '8': '\x7f' };
  return map[c] ?? null;
}

// Ctrl+key typed in one of our fields: the control character to send, or null. Off a Mac,
// Ctrl+V is left alone so it pastes.
export function ctrlChord(e) {
  if (!e.ctrlKey || e.metaKey || e.key.length !== 1) return null;
  if (!isMac && e.key.toLowerCase() === 'v') return null;
  return ctrlify(e.key);
}

const ARROWS = { ArrowUp: 'A', ArrowDown: 'B', ArrowRight: 'C', ArrowLeft: 'D' };
const PLAIN = { Enter: '\r', Backspace: '\x7f', Escape: '\x1b', Tab: '\t', PageUp: '\x1b[5~', PageDown: '\x1b[6~' };

// The bytes for a key (a KeyboardEvent.key name), or null for a key with none here. The
// same bytes the terminal itself sends for that key and modifiers (xterm's keyboard), so a key
// is the same whichever way it was typed. Arrows follow the program's cursor-key mode, like a
// real keyboard: pass term.modes.applicationCursorKeysMode as appCursor. With a modifier
// they carry it (Ctrl+Left is ESC [1;5D, a word left in most line editors).
export function keySeq(key, { shift = false, alt = false, ctrl = false, appCursor = false } = {}) {
  const arrow = ARROWS[key];
  if (arrow) {
    const mods = (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);
    if (mods) return `\x1b[1;${mods + 1}${arrow}`;
    return (appCursor ? '\x1bO' : '\x1b[') + arrow;
  }
  if (key === 'Tab' && shift) return '\x1b[Z';
  if (key === 'Backspace') return (alt ? '\x1b' : '') + (ctrl ? '\b' : '\x7f');
  if (alt && (key === 'Enter' || key === 'Escape')) return '\x1b' + PLAIN[key];
  return PLAIN[key] ?? null;
}
