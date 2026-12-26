// Veratheon's own small dialog, in place of the browser's prompt() and confirm():
// a question, an optional field, Cancel and one button that does it. It is a sheet like the
// others (sheets.js): a centred dialog on a wide screen, on the bottom edge of a phone, where
// it can be dragged away. Escape, the scrim and Cancel all say no.
//
//   ask({ title, text, field, ok, danger, from, run, after }) -> Promise
//     title   the question, as the dialog's heading
//     text    a line under it (optional)
//     field   { label, value, placeholder, maxLength, pattern, hint } for a line to fill in
//     ok      the button's words ('OK')
//     danger  the button is red: what it does cannot be taken back
//     from    the control that opened it, for a centred dialog to grow from
//     run(v)  what OK does, given the field's text (or true): may return a promise; an error
//             it throws (or a string it returns) is shown in the dialog, which stays open
//     after() once it has closed, whichever way (to put the focus back, say)
//   It settles to the field's text (or true) when OK went through, and null otherwise.
//
// Only one is open at a time: a second ask while one is open says no to the first.

import { createSheet } from './sheets.js';
import { el, narrowMq } from './ui.js';
import * as motion from './motion.js';

let parts = null;
let current = null; // { resolve, run, after, field }

function build() {
  const wrap = el('div', 'sheet-wrap ask-wrap');
  wrap.id = 'ask';
  wrap.hidden = true;
  const scrim = el('div', 'sheet-scrim');
  const form = el('form', 'sheet ask-sheet');
  form.setAttribute('role', 'dialog');
  form.setAttribute('aria-modal', 'true');
  form.setAttribute('aria-labelledby', 'ask-title');
  form.autocomplete = 'off';
  form.noValidate = true;
  const grab = el('div', 'sheet-grab');
  grab.setAttribute('aria-hidden', 'true');
  const body = el('div', 'sheet-body');
  const title = el('h2');
  title.id = 'ask-title';
  const text = el('p', 'ask-text');
  const code = el('div', 'ask-code');
  code.hidden = true;
  const label = el('label', 'ask-field');
  const labelText = el('span');
  const input = el('input');
  for (const [k, v] of [['autocapitalize', 'off'], ['autocorrect', 'off'], ['spellcheck', 'false'], ['enterkeyhint', 'done']]) input.setAttribute(k, v);
  label.append(labelText, input);
  const hint = el('p', 'ask-hint');
  const error = el('p', 'error');
  error.setAttribute('role', 'alert');
  error.hidden = true;
  const cancel = el('button', 'btn', 'Cancel');
  cancel.type = 'button';
  const ok = el('button', 'btn primary');
  ok.type = 'submit';
  const actions = el('div', 'sheet-actions');
  actions.append(cancel, ok);
  body.append(title, text, code, label, hint, error, actions);
  form.append(grab, body);
  wrap.append(scrim, form);
  document.body.append(wrap);

  const sheet = createSheet({
    wrap, sheet: form, scrim, scroller: body, handle: grab,
    form: () => (narrowMq.matches ? 'bottom' : 'centre'),
    requestClose: () => answer(null),
    onHidden: () => { const a = parts.pendingAfter; parts.pendingAfter = null; a?.(); },
  });
  cancel.addEventListener('click', () => answer(null));
  scrim.addEventListener('click', () => answer(null));
  wrap.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || e.isComposing) return;
    e.preventDefault();
    e.stopPropagation();
    answer(null);
  });
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!current || ok.disabled) return;
    const c = current;
    const value = c.field ? input.value : true;
    showError('');
    let err = '';
    ok.disabled = true;
    try {
      const r = await c.run?.(value);
      if (typeof r === 'string') err = r;
    } catch (x) {
      err = x?.message || String(x);
    } finally {
      ok.disabled = false;
    }
    if (c !== current) return;
    if (err) { showError(err); if (c.field) input.focus(); return; }
    if (c.stay) return;
    answer(value);
  });
  return { wrap, sheet, title, text, code, label, labelText, input, hint, error, ok, cancel, pendingAfter: null };
}

function showError(msg) {
  const e = parts.error;
  if (!msg) { motion.hide(e, { instant: true }); return; }
  e.textContent = msg;
  motion.show(e, { from: { y: -4, scale: 1, opacity: 0 }, arrive: 'fast' });
}

// Close with this answer: the promise settles at once, `after` runs once it is out of sight.
function answer(value) {
  const c = current;
  if (!c) return;
  current = null;
  parts.pendingAfter = c.after || null;
  parts.sheet.hide();
  c.resolve(value);
  // A sheet hidden before it ever showed (no motion) has already run onHidden.
  if (!parts.sheet.open && parts.wrap.hidden && parts.pendingAfter) { const a = parts.pendingAfter; parts.pendingAfter = null; a(); }
}

export function closeAsk() {
  if (current) answer(null);
}

export function ask({ title, text = '', code = '', field = null, ok = 'OK', cancel = 'Cancel', danger = false, stay = false, from = null, run = null, after = null } = {}) {
  parts ||= build();
  if (current) answer(null);
  if (parts.pendingAfter) { const a = parts.pendingAfter; parts.pendingAfter = null; a(); }
  return new Promise((resolve) => {
    current = { resolve, run, after, field, stay };
    const p = parts;
    p.title.textContent = title;
    p.text.textContent = text;
    p.text.hidden = !text;
    p.code.textContent = code;
    p.code.hidden = !code;
    p.label.hidden = !field;
    p.hint.hidden = !field?.hint;
    p.hint.textContent = field?.hint || '';
    if (field) {
      p.labelText.textContent = field.label || '';
      p.input.value = field.value ?? '';
      p.input.placeholder = field.placeholder || '';
      if (field.maxLength) p.input.maxLength = field.maxLength; else p.input.removeAttribute('maxlength');
    }
    p.cancel.textContent = cancel;
    p.ok.textContent = ok;
    p.ok.classList.toggle('danger', !!danger);
    p.ok.disabled = false;
    motion.hide(p.error, { instant: true });
    p.sheet.show({ from });
    // The field to type in; with none, the safe answer (Cancel) has the focus, so Enter or
    // Space by habit does not discard or update anything.
    if (field) { p.input.focus({ preventScroll: true }); p.input.select(); }
    else if (code && !danger) p.ok.focus({ preventScroll: true });
    else p.cancel.focus({ preventScroll: true });
  });
}
