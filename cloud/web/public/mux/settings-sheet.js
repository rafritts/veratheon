// The settings sheet: one row per setting in settings.js, drawn from its definitions under
// their groups' headings (settings.js GROUPS), then the host-level sections (Hosts, Agents).
// A jump list names every section: pinned under the title on a phone, down the left side on
// a wide screen. It marks the section in view and scrolls to one when pressed. Changes apply
// through settings.onChange, which app.js listens to.

import * as settings from './settings.js';
import * as motion from './motion.js';
import { createSheet } from './sheets.js';
import { $, el, narrowMq } from './ui.js';
import { segmented } from './press.js';
import { tick } from './flip.js';
import { initSettingsNav, renderNav, jumpTo } from './settings-nav.js';
import { icon } from './icon.js';

let shown = {};          // setting key -> () => whether it applies right now
let note = {};           // setting key -> () => a quiet extra line under the hint, or ''
let disabled = {};       // setting key -> () => whether its switch cannot be used here
let beforeOpen = () => {};
let afterClose = () => {};
let sheet = null;        // its motion (sheets.js)

export function initSettingsSheet(opts) {
  ({ shown = {}, note = {}, disabled = {}, beforeOpen, afterClose } = opts);
  sheet = createSheet({
    wrap: $('#settings-sheet'),
    sheet: $('#settings-sheet .sheet'),
    scrim: $('#settings-sheet .sheet-scrim'),
    scroller: $('#settings-sheet .sheet-body'),
    handle: $('#settings-sheet .sheet-grab'),
    form: () => (narrowMq.matches ? 'bottom' : 'centre'),
    requestClose: closeSettings,
  });
  $('#settings-btn').addEventListener('click', () => openSettings({ from: $('#settings-btn') }));
  settings.onChange((key, value) => {
    if (key === 'fontSize') $('#settings-list .font-sample')?.style.setProperty('--sample-fs', `${value}px`);
    // A switch the page turned back (notifications the browser refused) shows it.
    for (const b of document.querySelectorAll('#settings-list .switch')) if (b.dataset.key === key) b.setAttribute('aria-checked', String(!!value));
  });
  $('#settings-done').addEventListener('click', () => closeSettings());
  $('#settings-close')?.addEventListener('click', () => closeSettings());
  initSettingsNav();
  $('#settings-sheet').addEventListener('click', (e) => { if (e.target.id === 'settings-sheet' || e.target.classList.contains('sheet-scrim')) closeSettings(); });
}

export const settingsOpen = () => !!sheet?.open;

export function openSettings({ from } = {}) {
  beforeOpen();
  fontsOpen = false;
  renderSettingsList();
  $('#settings-sheet .sheet-body').scrollTop = 0;
  sheet.show({ from });
  renderNav({ reset: true });
}
// Scroll the open sheet to a section (its id: 'hosts-section', 'set-group-sessions').
export { jumpTo as settingsJumpTo };
export function closeSettings({ velocity } = {}) {
  if (!sheet.open) return;
  sheet.hide({ velocity });
  $('#settings-sheet').classList.remove('font-picked');
  afterClose();
}

// Draw the rows again if the sheet is open and which rows apply, or their notes, have
// changed while it is. Rows that would come out the same are kept as they are, so a switch
// or a choice that caused the refresh keeps moving rather than being drawn anew. Drawn
// again, a row that comes fades in, one that goes fades out where it was, and the rows below
// move to their new places; the sheet's own height changes at once.
let drawn = '';
const layout = () => JSON.stringify(settings.SETTINGS.map((d) => (shown[d.key] && !shown[d.key]() ? null : [d.key, note[d.key]?.() || ''])));
export function refreshSettings() {
  if (!settingsOpen() || layout() === drawn) return;
  const list = $('#settings-list');
  const before = new Map();
  for (const row of rows(list)) before.set(rowKey(row), { top: row.offsetTop, el: row });
  renderSettingsList();
  renderNav();
  if (!motion.scale()) return;
  const seen = new Set();
  const dur = motion.duration('medium');
  for (const row of rows(list)) {
    const key = rowKey(row);
    seen.add(key);
    const was = before.get(key);
    if (!was) {
      row.animate([{ opacity: 0 }, { opacity: 1 }], { duration: dur, easing: motion.easing('arrive') });
    } else if (was.top !== row.offsetTop) {
      row.animate([{ transform: `translateY(${was.top - row.offsetTop}px)` }, { transform: 'none' }], { duration: dur, easing: motion.easing('spring') });
    }
  }
  // Gone: a copy fades out where the row was, over the rows, without taking room.
  for (const [key, was] of before) {
    if (seen.has(key)) continue;
    const ghost = was.el;
    ghost.classList.add('set-row-leaving');
    ghost.style.top = `${was.top}px`;
    list.append(ghost);
    ghost.animate([{ opacity: 1 }, { opacity: 0 }], { duration: motion.duration('fast'), easing: motion.easing('leave'), fill: 'forwards' })
      .finished.then(() => ghost.remove(), () => ghost.remove());
  }
}

// The rows and the groups' headings, each moved as one (offsetTop is from the list: the
// groups themselves are not positioned).
const rows = (list) => list.querySelectorAll(':scope > .set-group > .set-row, :scope > .set-group > .set-group-head');
const rowKey = (row) => (row.classList.contains('set-group-head') ? `group:${row.textContent}` : row.querySelector('.set-label')?.textContent || row.textContent);

// A setting whose group is not in GROUPS goes in the last one.
const groupOf = (def) => (settings.GROUPS.some(([g]) => g === def.group) ? def.group : settings.GROUPS.at(-1)[0]);

function renderSettingsList() {
  const list = $('#settings-list');
  drawn = layout();
  list.textContent = '';
  for (const [gid, name] of settings.GROUPS) {
    const defs = settings.SETTINGS.filter((d) => groupOf(d) === gid && !(shown[d.key] && !shown[d.key]()));
    if (!defs.length) continue; // a group with nothing to show is not drawn
    const group = el('section', 'set-group');
    group.id = `set-group-${gid}`;
    const head = el('h3', 'set-group-head', name);
    head.id = `set-group-${gid}-head`;
    head.tabIndex = -1; // the jump list moves the focus here
    group.setAttribute('aria-labelledby', head.id);
    group.append(head);
    for (const def of defs) group.append(settingRow(def));
    list.append(group);
  }
}

function settingRow(def) {
  const row = el('div', 'set-row' + (def.stack || def.wide || def.type === 'slider' || def.look === 'layout' ? ' stack' : ''));
  const text = el('div', 'set-text');
  text.append(el('div', 'set-label', def.label));
  if (def.hint) text.append(el('div', 'set-hint', def.hint));
  const extra = note[def.key]?.();
  if (extra) text.append(el('div', 'set-hint set-note', extra));
  row.append(text);
  const val = settings.get(def.key);
  if (def.type === 'toggle') {
    const b = el('button', 'switch');
    b.setAttribute('role', 'switch');
    b.setAttribute('aria-checked', String(!!val));
    b.setAttribute('aria-label', def.label);
    b.dataset.key = def.key;
    if (disabled[def.key]?.()) b.disabled = true;
    b.addEventListener('click', () => {
      settings.set(def.key, !settings.get(def.key));
      b.setAttribute('aria-checked', String(!!settings.get(def.key)));
    });
    row.append(b);
  } else if (def.type === 'stepper') {
    const box = el('div', 'stepper');
    const out = el('span', 'stepper-num');
    tick(out, String(val), false);
    const mk = (label, d) => {
      const b = el('button', null, label);
      b.type = 'button';
      b.addEventListener('click', () => { settings.set(def.key, settings.get(def.key) + d); tick(out, settings.get(def.key), true, d); });
      return b;
    };
    box.append(mk('−', -1), out, mk('+', 1));
    row.append(box);
  } else if (def.type === 'choice') {
    const pics = def.look === 'layout';
    const seg = el('div', 'segmented' + (def.stack ? ' stack' : def.wide ? ' wide' : '') + (pics ? ' layout-choices' : ''));
    if (pics) { seg.setAttribute('role', 'radiogroup'); seg.setAttribute('aria-label', def.label); }
    for (const [v, label] of def.options) {
      const b = el('button', v === val ? 'on' : '', pics ? '' : label);
      b.type = 'button';
      if (pics) {
        b.setAttribute('role', 'radio');
        b.setAttribute('aria-checked', String(v === val));
        b.append(layoutPicture(v), el('span', 'lay-name', label));
      }
      b.addEventListener('click', () => {
        settings.set(def.key, v);
        for (const x of seg.querySelectorAll(':scope > button')) {
          x.classList.toggle('on', x === b);
          if (pics) x.setAttribute('aria-checked', String(x === b));
        }
      });
      seg.append(b);
    }
    row.append(seg);
    segmented(seg); // the highlight slides from the old choice to the new
  } else if (def.type === 'slider') {
    row.append(slider(def));
  } else if (def.type === 'text') {
    row.append(textInput(def, val));
  } else if (def.type === 'font') {
    row.classList.add('stack');
    const [toggle, sample, list] = fontPicker(def);
    row.classList.add('font-row');
    const head = el('div', 'font-head');
    head.append(text, toggle);
    row.replaceChildren(head, sample, list);
  }
  return row;
}

// The Font setting: the chosen font's name on a button, a sample of terminal text drawn in
// the font on screen, at the font size, and behind the button a choice per font, each name
// drawn in its own face (a picture of the name, made with the pack, so the sheet downloads no
// font; a pack without one shows its name in the interface font). The choices are put away
// each time the sheet opens: the font is rarely changed, and they are most of the sheet's
// height. Picking one changes the terminal behind the sheet as soon as the font has come
// (app.js chooseTermFont); the sample and the button change with it.
let fontsOpen = false;
const SAMPLE = [
  [['~/code/veratheon', 's-path'], [' \ue0a0 main', 's-branch'], [' ❯ ', 's-ok'], ['npm test', null]],
  [['0O', 's-num'], [' ', null], ['1lI', 's-num'], [' {[(|)]} ', null], ['≠ → ', 's-dim'], ['┌─┐▁▃▅▇ ', null], ['bold', 's-bold'], [' ', null], ['italic', 's-it']],
];
function fontPicker(def) {
  const tf = window.veratheonTermFont;
  const sample = el('div', 'font-sample');
  sample.setAttribute('aria-hidden', 'true');
  sample.style.setProperty('--sample-fs', `${settings.get('fontSize')}px`);
  for (const line of SAMPLE) {
    const ln = el('div');
    for (const [t, c] of line) ln.append(c ? el('span', c, t) : document.createTextNode(t));
    sample.append(ln);
  }
  const list = el('div', 'font-choices');
  list.id = 'font-choices';
  list.setAttribute('role', 'radiogroup');
  list.setAttribute('aria-label', def.label);
  list.hidden = !fontsOpen;
  const chosen = tf.resolve(settings.get(def.key)).id;
  const toggle = el('button', 'font-toggle');
  toggle.type = 'button';
  toggle.setAttribute('aria-controls', list.id);
  toggle.setAttribute('aria-expanded', String(fontsOpen));
  const current = el('span', 'font-current', tf.choices().find((p) => p.id === chosen)?.name || chosen);
  toggle.append(current, el('span', 'font-chev', null));
  toggle.lastChild.append(icon('disclosure', { size: 12 }));
  toggle.setAttribute('aria-label', `Font: ${current.textContent}. Choose another`);
  toggle.addEventListener('click', () => showFonts(toggle, list, !fontsOpen));
  for (const pack of tf.choices()) {
    const b = el('button', 'font-choice' + (pack.id === chosen ? ' on' : ''));
    b.type = 'button';
    b.dataset.font = pack.id;
    b.setAttribute('role', 'radio');
    b.setAttribute('aria-checked', String(pack.id === chosen));
    b.setAttribute('aria-label', pack.name);
    const name = el('span', 'font-name', pack.name);
    if (pack.preview) {
      name.classList.add('pic');
      name.style.setProperty('--pic', `url("${pack.preview}")`);
    } else if (!pack.family) {
      name.classList.add('system');
    }
    b.append(name, el('span', 'font-wait', 'Loading…'));
    b.addEventListener('click', () => {
      $('#settings-sheet').classList.add('font-picked');
      settings.set(def.key, pack.id);
      for (const x of list.children) {
        x.classList.toggle('on', x === b);
        x.setAttribute('aria-checked', String(x === b));
      }
      current.textContent = pack.name;
      toggle.setAttribute('aria-label', `Font: ${pack.name}. Choose another`);
    });
    list.append(b);
  }
  return [toggle, sample, list];
}

// The choices shown or put away. Shown, they fade in where they go; put away, they fade out
// where they were, over what comes up. Either way everything below moves to its new place
// (by transform, on the spring), and the sheet's own height changes at once.
function showFonts(toggle, list, open) {
  fontsOpen = open;
  toggle.setAttribute('aria-expanded', String(open));
  const main = $('#settings-sheet .settings-main');
  const below = [...rows($('#settings-list')), ...main.children, $('#settings-sheet .sheet-actions')].filter((n) => n.id !== 'settings-list' && (toggle.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_FOLLOWING) && !n.contains(list) && !list.contains(n));
  const before = new Map(below.map((n) => [n, n.getBoundingClientRect().top]));
  const row = list.parentElement;
  if (!open && motion.scale()) {
    // Put away: a copy fades out where it was, without taking room.
    const ghost = list.cloneNode(true);
    ghost.removeAttribute('id');
    ghost.setAttribute('aria-hidden', 'true');
    ghost.classList.add('font-choices-leaving');
    ghost.style.top = `${list.offsetTop}px`;
    row.append(ghost);
    ghost.animate([{ opacity: 1 }, { opacity: 0 }], { duration: motion.duration('fast'), easing: motion.easing('leave'), fill: 'forwards' })
      .finished.then(() => ghost.remove(), () => ghost.remove());
  }
  list.hidden = !open;
  renderNav();
  if (!motion.scale()) return;
  if (open) list.animate([{ opacity: 0 }, { opacity: 1 }], { duration: motion.duration('medium'), easing: motion.easing('arrive') });
  for (const [n, top] of before) {
    const dy = top - n.getBoundingClientRect().top;
    if (Math.abs(dy) > 0.5) n.animate([{ transform: `translateY(${dy}px)` }, { transform: 'none' }], { duration: motion.duration('medium'), easing: motion.easing('spring') });
  }
}

// A font that takes a moment to come shows it on its choice (app.js, after 150 ms); null when
// it has come.
export function fontLoading(id) {
  for (const b of document.querySelectorAll('#settings-list .font-choice[data-font]')) b.classList.toggle('loading', b.dataset.font === id);
}

// A line of text (the device's name): saved as it is typed, if it is one; empty goes back to
// the default.
function textInput(def, val) {
  const input = el('input', 'set-text-input');
  input.type = 'text';
  input.value = val;
  input.maxLength = def.max || 32;
  input.setAttribute('aria-label', def.label);
  input.autocomplete = 'off';
  input.spellcheck = false;
  input.addEventListener('change', () => {
    const v = input.value.trim().replace(/[\p{Cc}\p{Cf}]/gu, '');
    settings.set(def.key, v); // empty: back to the default (see get)
    if (!v) input.value = settings.get(def.key);
  });
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') input.blur(); });
  return input;
}

// A small picture of the window with the sessions in a place (the Sessions setting): the
// terminal, and the side panel or the tab strip where that choice puts it.
function layoutPicture(place) {
  const pic = el('span', `lay-pic lay-${place}`);
  pic.setAttribute('aria-hidden', 'true');
  const sessions = el('span', 'lay-sessions');
  for (let i = 0; i < 3; i++) sessions.append(el('i', i === 0 ? 'on' : ''));
  pic.append(sessions, el('span', 'lay-term'));
  return pic;
}

// A slider with a few stops (the Motion setting): a track, a dot per stop, a thumb, and the
// stops' names under them. Drag the thumb, or anywhere along it, and it follows the finger,
// the setting changing as it passes each stop; let go, or tap a stop, and the thumb settles
// on it at the speed of the motion just chosen. Arrow keys, Home and End move it too.
function slider(def) {
  const stops = def.stops;
  const last = stops.length - 1;
  const box = el('div', 'stop-slider');
  box.tabIndex = 0;
  box.setAttribute('role', 'slider');
  box.setAttribute('aria-label', def.label);
  box.setAttribute('aria-valuemin', '0');
  box.setAttribute('aria-valuemax', String(last));
  const track = el('div', 'stop-slider-track');
  track.append(el('div', 'stop-slider-fill'));
  for (let i = 0; i <= last; i++) {
    const dot = el('i', 'stop-slider-stop');
    dot.style.left = `${(i / last) * 100}%`;
    track.append(dot);
  }
  const rail = el('div', 'stop-slider-rail');
  rail.append(el('div', 'stop-slider-thumb'));
  const names = el('div', 'stop-slider-names');
  names.setAttribute('aria-hidden', 'true');
  for (const [, label] of stops) names.append(el('span', null, label));
  box.append(track, rail, names);

  const index = () => Math.max(0, stops.findIndex(([v]) => v === settings.get(def.key)));
  const place = (t) => box.style.setProperty('--t', String(t));
  function show(i) {
    place(i / last);
    box.setAttribute('aria-valuenow', String(i));
    box.setAttribute('aria-valuetext', stops[i][1]);
    names.childNodes.forEach((n, j) => n.classList.toggle('on', j === i));
  }
  // The setting first, so the thumb then moves at the speed it has just been given.
  function choose(i) {
    i = Math.max(0, Math.min(last, i));
    if (stops[i][0] !== settings.get(def.key)) settings.set(def.key, stops[i][0]);
    show(i);
  }
  show(index());

  // Where along the track a pointer is: 0 at the first stop's centre, 1 at the last's.
  const at = (clientX) => {
    const r = track.getBoundingClientRect();
    return r.width ? Math.max(0, Math.min(1, (clientX - r.left) / r.width)) : 0;
  };
  let drag = null; // { id, x0, dragging }
  box.addEventListener('pointerdown', (e) => {
    if (e.button > 0 || drag) return;
    drag = { id: e.pointerId, x0: e.clientX, dragging: false };
    box.setPointerCapture(e.pointerId);
    box.classList.add('pressed');
  });
  box.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    if (!drag.dragging && Math.abs(e.clientX - drag.x0) < 6) return;
    drag.dragging = true;
    box.classList.add('dragging');
    const t = at(e.clientX);
    place(t); // the thumb stays under the finger, at every stop of the setting
    const i = Math.round(t * last);
    if (stops[i][0] !== settings.get(def.key)) {
      settings.set(def.key, stops[i][0]);
      box.setAttribute('aria-valuenow', String(i));
      box.setAttribute('aria-valuetext', stops[i][1]);
      names.childNodes.forEach((n, j) => n.classList.toggle('on', j === i));
    }
  });
  const end = (e, commit) => {
    if (!drag || e.pointerId !== drag.id) return;
    const wasDrag = drag.dragging;
    drag = null;
    box.classList.remove('pressed', 'dragging');
    if (commit) choose(Math.round(at(e.clientX) * last));
    else if (wasDrag) show(index());
  };
  box.addEventListener('pointerup', (e) => end(e, true));
  box.addEventListener('pointercancel', (e) => end(e, false));
  box.addEventListener('keydown', (e) => {
    const i = index();
    const to = { ArrowLeft: i - 1, ArrowDown: i - 1, PageDown: i - 1, ArrowRight: i + 1, ArrowUp: i + 1, PageUp: i + 1, Home: 0, End: last }[e.key];
    if (to == null) return;
    e.preventDefault();
    choose(to);
  });
  return box;
}
