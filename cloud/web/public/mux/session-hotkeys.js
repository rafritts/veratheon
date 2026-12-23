// Session hotkeys: a modifier with 1 to 8 opens the session at that place in the list as it
// is shown, across every host: top to bottom in the side panel, left to right in the tabs
// (the same order); with 9, the last one. Which modifier is the
// Session hotkeys setting (Alt, Ctrl, ⌘ or off).
//
// Kept apart from the sidebar so that any way of showing the sessions (a vertical list,
// tabs along an edge) numbers them by the same rule: give it the sessions in the order they
// are shown, and it says which number each has and which session a number opens. Pure: no
// page in it, so the unit tests run it under Node.
//
// The key is matched by where it is on the keyboard (event.code Digit1 to Digit9), not by
// what it types: Option+1 types ¡ on a Mac, and the digits need Shift on some layouts. The
// numeric keypad is left alone: on Windows, Alt with keypad digits types a character by its
// code. AltGr (reported as Ctrl+Alt on Windows) never counts, nor does a key the input
// method is composing with.

export const MODES = ['alt', 'ctrl', 'meta', 'off'];

// The setting's choices on this platform. ⌘ only on a Mac (off one it is the Windows or
// Super key, which the system keeps).
export function hotkeyChoices(mac) {
  return mac
    ? [['alt', '⌥ Option'], ['ctrl', '⌃ Control'], ['meta', '⌘ Command'], ['off', 'Off']]
    : [['alt', 'Alt'], ['ctrl', 'Ctrl'], ['off', 'Off']];
}

// The modifier's KeyboardEvent.key, for each mode.
const MOD_KEY = { alt: 'Alt', ctrl: 'Control', meta: 'Meta' };

// The key in words: "Option+1", "Alt+1", "⌘1".
export function hotkeyName(mode, n, mac) {
  if (mode === 'meta') return `⌘${n}`;
  if (mode === 'alt') return `${mac ? 'Option' : 'Alt'}+${n}`;
  if (mode === 'ctrl') return `Ctrl+${n}`;
  return '';
}

// Exactly this mode's modifier is held: not Shift, not another, and not AltGr.
function onlyModifier(e, mode) {
  if (!MOD_KEY[mode]) return false;
  if (typeof e.getModifierState === 'function' && e.getModifierState('AltGraph')) return false;
  return !!e.altKey === (mode === 'alt') && !!e.ctrlKey === (mode === 'ctrl') &&
    !!e.metaKey === (mode === 'meta') && !e.shiftKey;
}

const composing = (e) => !!e.isComposing || e.keyCode === 229 || e.key === 'Process';

// A keydown that is a session hotkey: { n } (1 to 9), with repeat: true for a key held down
// (swallowed, not acted on again). null for any other key, which goes on as usual.
export function matchHotkey(e, mode) {
  if (!e || mode === 'off' || !MOD_KEY[mode]) return null;
  if (composing(e)) return null;
  const m = /^Digit([1-9])$/.exec(e.code || '');
  if (!m || !onlyModifier(e, mode)) return null;
  return { n: Number(m[1]), repeat: !!e.repeat };
}

// The number shown on the session at this place (0-based) in a list of count: 1 to 8 for
// the first eight, 9 for the last of a longer list, and none for those between.
export function hotkeyNumber(index, count) {
  if (index < 0 || index >= count) return null;
  if (index < 8) return index + 1;
  return index === count - 1 ? 9 : null;
}

// The place (0-based) a number opens in a list of count, or -1 when there is none there.
export function hotkeyIndex(n, count) {
  if (!count || n < 1 || n > 9) return -1;
  if (n === 9) return count - 1;
  return n <= count ? n - 1 : -1;
}

// The session a number opens, from the sessions in the order shown, or null.
export const hotkeyTarget = (n, shown) => shown[hotkeyIndex(n, shown.length)] ?? null;

// The numbers, shown while the modifier is held on its own for a moment, gone when it is let
// go, when another key is pressed, or when the window loses the focus. Using a hotkey keeps
// them. down() is whether the modifier is held now (the list holds its order meanwhile).
//   target  where the keys are heard (window)
//   mode()  the setting
//   show(on)
//   delay   ms the modifier is held before the numbers come
export function watchHotkeyHints({ target, mode, show, delay = 500, doc = target.document }) {
  let timer = 0;
  let shown = false;
  let isDown = false;
  const set = (on) => { if (on !== shown) { shown = on; show(on); } };
  const stop = () => { clearTimeout(timer); timer = 0; isDown = false; set(false); };
  const onDown = (e) => {
    const m = mode();
    if (e.key === MOD_KEY[m] && onlyModifier(e, m)) {
      isDown = true;
      if (!timer && !shown) timer = setTimeout(() => { timer = 0; if (isDown) set(true); }, delay);
      return;
    }
    if (matchHotkey(e, m)) return; // using it: the numbers stay
    stop();
  };
  const onUp = (e) => { if (e.key === MOD_KEY[mode()]) stop(); };
  const onHidden = () => { if (doc?.visibilityState !== 'visible') stop(); };
  target.addEventListener('keydown', onDown, true);
  target.addEventListener('keyup', onUp, true);
  target.addEventListener('blur', stop);
  doc?.addEventListener('visibilitychange', onHidden);
  return {
    down: () => isDown,
    shown: () => shown,
    stop,
    dispose() {
      stop();
      target.removeEventListener('keydown', onDown, true);
      target.removeEventListener('keyup', onUp, true);
      target.removeEventListener('blur', stop);
      doc?.removeEventListener('visibilitychange', onHidden);
    },
  };
}

// The setting's hint for this browser.
//   mac, chromeOS, linux  the platform
//   safari                Safari (not another browser on a Mac)
export function hotkeyHint({ mac = false, chromeOS = false, linux = false, safari = false } = {}) {
  let s = 'With 1 to 8, opens that session in the list, and with 9 the last, instead of sending it to the program. Hold it to see the numbers.';
  if (chromeOS) s += ' A Chromebook keeps Alt+number for its shelf: choose Ctrl.';
  else if (linux) s += ' Veratheon takes these from the browser’s tab keys while it has the focus.';
  else if (mac && safari) s += ' Safari may keep ⌘+number for its tabs (Safari Settings, Tabs).';
  else if (!mac) s += ' Veratheon takes Ctrl+number from the browser’s tab keys while it has the focus.';
  return s;
}
