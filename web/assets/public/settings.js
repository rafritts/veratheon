// Per-device settings, stored in localStorage. Adding a setting is one entry in SETTINGS;
// the settings sheet is generated from this list and changes apply live via onChange.

import { platformName, isMac, isLinux } from './keys.js';
import { hotkeyChoices, hotkeyHint } from './session-hotkeys.js';

const ua = navigator.userAgent;
const chromeOS = /CrOS/.test(ua);
const safari = /Safari\//.test(ua) && !/Chrome|Chromium|Edg|OPR|Firefox|FxiOS|CriOS|EdgiOS/.test(ua);

const KEY = 'tyrant.settings';

// The sheet's groups, in the order it shows them; each setting names its own. A group with no
// setting to show is not drawn. The sheet's jump list adds the two host-level sections
// (Hosts, Agents) after these.
export const GROUPS = [
  ['typing', 'Typing'],
  ['appearance', 'Appearance'],
  ['sessions', 'Sessions'],
  ['attention', 'Attention'],
  ['device', 'This device'],
];

// In the sheet's order: by group, the most changed first.
export const SETTINGS = [
  {
    group: 'typing', key: 'autocorrect', type: 'choice', default: 'auto', wide: true,
    options: [['auto', 'Auto'], ['on', 'On'], ['off', 'Off']],
    label: 'Autocorrect',
    hint: 'Auto: on while you type to a coding agent on an on-screen keyboard. The top bar’s switch sets one session.',
  },
  {
    // SPEC-0012. System follows the device, live; the sidebar's sun or moon sets Light or Dark.
    // motion-boot.js applies it before the first paint, theme.js after.
    group: 'appearance', key: 'theme', type: 'choice', default: 'system',
    options: [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']],
    label: 'Theme',
    hint: 'System follows this device.',
  },
  {
    group: 'appearance', key: 'fontSize', type: 'stepper', min: 8, max: 28,
    default: () => (window.innerWidth < 600 ? 12 : 14),
    label: 'Font size',
  },
  {
    // The terminal's font (term-font.js): a pack's id, or 'system'. A pack this host does not
    // have is drawn in the default, and the choice kept.
    group: 'appearance', key: 'termFont', type: 'font', label: 'Font',
    default: () => window.tyrantTermFont?.list.default || 'system',
  },
  {
    // SPEC-0013. Until it is moved, a device that asks for reduced motion starts at Off; once
    // stored, the choice stands. motion-boot.js applies it before the first paint.
    group: 'appearance', key: 'motion', type: 'slider', label: 'Motion',
    stops: [['off', 'Off'], ['reduced', 'Reduced'], ['full', 'Full']],
    default: () => (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'off' : 'full'),
    hint: 'Reduced: the same motion, quicker and with no bounce. Off: every change happens at once.',
  },
  {
    // A light tick under the finger (press.js); shown only where the device can give one.
    group: 'appearance', key: 'haptics', type: 'toggle', default: true,
    label: 'Haptics',
    hint: 'A light tick under your finger for the key bar, switches, and confirming a close.',
  },
  {
    // Where the session list is (places.js): the side panel at either side, or a strip of
    // tabs along the top or bottom. The sheet draws each choice as a small picture of the
    // layout. motion-boot.js applies it before the first paint.
    group: 'sessions', key: 'sessionsPosition', type: 'choice', default: 'left', look: 'layout',
    options: [['left', 'Left'], ['right', 'Right'], ['top', 'Top'], ['bottom', 'Bottom']],
    label: 'Sessions',
    hint: 'Where the sessions are: a side panel, or a row of tabs along the top or bottom.',
  },
  {
    // GAP-0007. Shown only with more than one host; one host's list looks the same either way.
    group: 'sessions', key: 'sessionList', type: 'choice', default: 'grouped',
    options: [['grouped', 'By host'], ['flat', 'One list']],
    label: 'Session order',
    hint: 'One list: every host’s sessions together, those that want you first.',
  },
  {
    // Alt+1 … (session-hotkeys.js). Shown only where a keyboard with modifier keys is known
    // to be there (app.js).
    group: 'sessions', key: 'sessionKeys', type: 'choice', default: 'alt', wide: true,
    options: hotkeyChoices(isMac),
    label: 'Session hotkeys',
    hint: hotkeyHint({ mac: isMac, chromeOS, linux: isLinux && !chromeOS, safari }),
  },
  {
    group: 'sessions', key: 'statusBar', type: 'toggle', default: false,
    label: 'Show tmux status bar',
    hint: "A one-line strip under the terminal with the session's own status line.",
  },
  {
    group: 'sessions', key: 'sizing', type: 'choice', default: 'follow', stack: true,
    options: [['follow', "Resize to the device I'm using"], ['never', 'Never resize from this device']],
    label: 'When open on several devices',
    hint: 'A session has one size. Never: this device fits whatever size it has.',
  },
  {
    // notify.js. Off until turned on here: the browser asks permission only from a tap. Kept
    // to this browser, as the permission and the subscription are.
    group: 'attention', key: 'notify', type: 'toggle', default: false, local: true,
    label: 'Notifications',
    hint: 'When a session wants you and you are not looking, even with Veratheon closed.',
  },
  {
    group: 'attention', key: 'attentionTitle', type: 'toggle', default: true,
    label: 'Flash the tab title',
    hint: 'When an agent stops or a session rings, and you are not looking at it.',
  },
  {
    // SPEC-0015: what agents and the owner call this device ("show it on the iPhone").
    group: 'device', key: 'deviceName', type: 'text', max: 32,
    default: () => platformName(),
    // Kept to this browser: two browsers on one machine share a synced record (device-sync.js).
    local: true,
    label: 'Device name',
    hint: 'What agents call this device. Kept in this browser only.',
  },
];

const byKey = new Map(SETTINGS.map((s) => [s.key, s]));
const listeners = new Set();
let values = {};
try { values = JSON.parse(localStorage.getItem(KEY)) || {}; } catch { values = {}; }
// Settings that no longer exist (inlineTyping: typing is always inline with autocorrect on).
const RETIRED = ['inlineTyping'];
if (RETIRED.some((k) => k in values)) {
  for (const k of RETIRED) delete values[k];
  try { localStorage.setItem(KEY, JSON.stringify(values)); } catch {}
}

export function get(key) {
  // An empty text setting (a device name cleared) means its default.
  if (key in values && values[key] !== '' && values[key] !== undefined) return values[key];
  const d = byKey.get(key)?.default;
  return typeof d === 'function' ? d() : d;
}

// When each value was chosen (device-sync.js): the newer of two wins when this device's
// settings meet the copy kept on the hosts. A value kept from before has none (0).
const AT_KEY = 'tyrant.settingsAt';
let times = {};
try { times = JSON.parse(localStorage.getItem(AT_KEY)) || {}; } catch { times = {}; }

function store(key, value, at) {
  const def = byKey.get(key);
  if (def?.type === 'stepper') value = Math.max(def.min, Math.min(def.max, Number(value) || 0));
  if (values[key] === value && (times[key] || 0) >= at) return false;
  const changed = values[key] !== value;
  values[key] = value;
  times[key] = at;
  try { localStorage.setItem(KEY, JSON.stringify(values)); localStorage.setItem(AT_KEY, JSON.stringify(times)); } catch {}
  if (changed) for (const fn of listeners) fn(key, value);
  return true;
}

export function set(key, value) {
  const def = byKey.get(key);
  if (def?.type === 'stepper') value = Math.max(def.min, Math.min(def.max, Number(value) || 0));
  if (values[key] === value) return;
  store(key, value, Date.now());
  for (const fn of stampListeners) fn(key);
}

// The settings that follow the device from host to host, as { key: { v, at } }, only those
// this device has chosen.
export const syncable = (key) => byKey.has(key) && !byKey.get(key).local;
export function stamped() {
  const out = {};
  for (const [k, v] of Object.entries(values)) if (syncable(k)) out[k] = { v, at: times[k] || 0 };
  return out;
}

// A value chosen on this device at another host's address: taken as it is, with its time.
// A value from elsewhere is taken only if this page would offer it (another build may have
// other choices).
function valid(def, v) {
  switch (def.type) {
    case 'toggle': return typeof v === 'boolean';
    case 'stepper': return typeof v === 'number' && Number.isFinite(v);
    case 'choice': return def.options.some(([o]) => o === v);
    case 'slider': return def.stops.some(([o]) => o === v);
    default: return typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean';
  }
}
export function applyRemote(key, value, at) {
  if (!syncable(key) || !valid(byKey.get(key), value) || !Number.isFinite(at)) return false;
  return store(key, value, at);
}

// fn(key): this device chose a new value here (not one that came from a host).
const stampListeners = new Set();
export function onLocalChange(fn) {
  stampListeners.add(fn);
  return () => stampListeners.delete(fn);
}

export function onChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
