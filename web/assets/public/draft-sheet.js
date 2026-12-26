// The draft sheet: a place to write and revise a long or multi-line message for
// the session on screen and send it whole. It is not a way of typing: typing at the cursor
// stays as it is. The sheet is opened on purpose (the key bar's Draft key, the top bar's
// pencil on a desktop, ⌘Enter or Ctrl+Shift+Enter), written in, sent, and it is gone.
//
// On a phone it is a sheet on the bottom edge, above the keyboard. On a wide screen it sits
// at the bottom of the terminal with nothing dimmed, so the session can be read (and scrolled)
// while writing. The draft is kept on the device for each session as it is written
// (draft.js), through closing, switching session, a reload or the page being killed, and
// dropped once sent. It is never logged and goes nowhere before Send.

import { createSheet } from './sheets.js';
import { DraftStore, sendBlocker, sendDraft, draftToSend } from './draft.js';
import { imagePaths, pasteImages } from './attach.js';
import { revealInRow, FILES_POSE } from './edges.js';
import { isMac } from './keys.js';
import { $, narrowMq, toast } from './ui.js';

let ctx = null;
let store = null;
let sheet = null;
let key = null;       // the session the sheet is open for
let sending = false;
let watch = 0;        // while open: Send follows the connection and the program
let openedAt = 0;

const wrap = $('#draft-sheet');
const ta = $('#draft-text');
const sendBtn = $('#draft-send');
const why = $('#draft-why');

const SHORTCUT = isMac ? '⌘Enter' : 'Ctrl+Shift+Enter';

// opts:
//   currentKey()         the session on screen
//   sessionName(key)     its name, for the heading
//   created(key)         its creation time (draft.js keeps it with the draft)
//   state()              { connected, ended, password, bracketed } of the session on screen
//   checkTty()           ask the host for the tty's modes (whether it wants a password)
//   typedAtPrompt()      what is typed at the prompt and not yet sent with Enter, if known
//   paste(text)          the terminal's own paste; false without a connection
//   enter()              press Enter; false without a connection
//   onOutput(fn)         fn on each piece of the session's output; returns a stop function
//   overlayOpen()        something else is open on top (the shortcut leaves it alone)
//   noteFocus(), restoreFocus()  app.js's focus handling around an overlay
export function initDrafts(opts) {
  ctx = opts;
  let storage = null;
  try { storage = window.localStorage; } catch {}
  store = new DraftStore(storage);
  sheet = createSheet({
    wrap,
    sheet: $('#draft-sheet .sheet'),
    scrim: $('#draft-sheet .sheet-scrim'),
    scroller: $('#draft-sheet .sheet-body'),
    handle: $('#draft-sheet .sheet-grab'),
    form: () => (narrowMq.matches ? 'bottom' : 'centre'),
    // On a wide screen it sits under the terminal with nothing dimmed: not a dialog.
    modal: () => narrowMq.matches,
    requestClose: closeDraft,
  });
  $('#draft-btn').title = `Draft a message (${SHORTCUT})`;
  const kbd = $('#draft-kbd');
  if (kbd) { kbd.textContent = isMac ? '⌘↵' : '⌃⇧↵'; kbd.hidden = false; }
  $('#draft-btn').addEventListener('click', () => openDraft({ from: $('#draft-btn') }));
  $('#draft-close').addEventListener('click', () => closeDraft());
  sendBtn.addEventListener('click', () => send());
  // The tap that opened it (the Draft key, on its release) is followed by its click, which
  // lands on the scrim now over the key: that one does not close it.
  wrap.addEventListener('click', (e) => {
    if (e.target.classList.contains('sheet-scrim') && performance.now() - openedAt > 400) closeDraft();
  });
  ta.addEventListener('input', () => { keep(); refresh(); });
  ta.addEventListener('paste', onPaste);
  wrap.addEventListener('keydown', (e) => {
    if (e.isComposing) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeDraft(); return; }
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && !e.altKey) { e.preventDefault(); e.stopPropagation(); send(); }
  });
  // The shortcut, before the terminal or the inline field sees the key.
  window.addEventListener('keydown', (e) => {
    if (e.isComposing || e.repeat || e.altKey || e.key !== 'Enter' || wrap.contains(e.target)) return;
    const hit = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && e.shiftKey && !e.metaKey;
    if (!hit || !ctx.currentKey() || (!sheet.open && ctx.overlayOpen())) return;
    e.preventDefault();
    e.stopPropagation();
    openDraft();
  }, true);
  window.addEventListener('pagehide', keep);
  window.addEventListener('resize', place);
}

export const draftOpen = () => !!sheet?.open;

export function openDraft({ from } = {}) {
  const k = ctx.currentKey();
  if (!k) return;
  if (sheet.open && key === k) { focusText(); return; }
  if (!sheet.open) { ctx.noteFocus(); openedAt = performance.now(); }
  key = k;
  ta.value = store.get(k);
  const to = $('#draft-to');
  const sname = ctx.sessionName(k);
  to.textContent = sname || '';
  to.hidden = !sname;
  place();
  sheet.show({ from });
  focusText({ end: true });
  refresh();
  ctx.checkTty();
  clearInterval(watch);
  let n = 0;
  watch = setInterval(() => { if (++n % 4 === 0) ctx.checkTty(); refresh(); }, 300);
}

function closeDraft({ velocity, refocus = true } = {}) {
  if (!sheet.open) return;
  keep();
  clearInterval(watch);
  sheet.hide({ velocity });
  if (refocus) ctx.restoreFocus();
}

// Another session on screen: the sheet was for the one before, so it closes (its draft is
// kept), and the marks show whether the new one has a draft.
export function draftSessionChanged(k) {
  if (sheet.open && key !== k) closeDraft({ refocus: false });
  revealInRow($('#draft-btn'), !!k, FILES_POSE, document.visibilityState === 'visible');
  mark();
}

// A host's list came: its sessions that are gone take their drafts with them. The one being
// written stays while the sheet is open.
export function pruneDrafts(hostId, sessions) {
  const open = sheet.open ? key : null;
  const was = open && store.all[open];
  store.prune(hostId, sessions);
  if (was && !store.all[open]) { store.all[open] = was; store.save(); }
  mark();
}

function focusText({ end = false } = {}) {
  ta.focus({ preventScroll: true });
  if (end) ta.setSelectionRange(ta.value.length, ta.value.length);
}

function keep() {
  if (key && sheet.open) store.set(key, ta.value, ctx.created(key));
  mark();
}

// A quiet dot on what opens the sheet when the session on screen has a draft.
function mark() {
  const has = store.has(ctx.currentKey());
  for (const el of [$('#draft-btn'), $('#draft-key')]) {
    el.classList.toggle('has-draft', has);
    el.setAttribute('aria-label', has ? 'Draft a message (a draft is waiting)' : 'Draft a message');
  }
}

// Send follows the session: what stops it, in words.
function refresh() {
  if (!sheet.open) return;
  const here = key === ctx.currentKey();
  const b = sendBlocker({ text: ta.value, session: here, sending, ...(here ? ctx.state() : {}) });
  sendBtn.disabled = b.blocked;
  let note = b.reason;
  if (!note && !b.blocked) {
    const typed = ctx.typedAtPrompt();
    if (typed) note = `“${typed.length > 40 ? `${typed.slice(0, 40)}…` : typed}” is already typed at the prompt; the message goes after it.`;
  }
  if (why.textContent !== note) why.textContent = note;
  why.hidden = !note;
}

// On a wide screen it sits over the terminal, not the sidebar or the files panel beside it.
function place() {
  const r = $('#term-wrap').getBoundingClientRect();
  wrap.style.setProperty('--draft-left', `${Math.round(r.left)}px`);
  wrap.style.setProperty('--draft-right', `${Math.round(window.innerWidth - r.right)}px`);
}

async function send() {
  if (sending || !sheet.open) return;
  refresh();
  if (sendBtn.disabled) return;
  const k = key;
  const text = draftToSend(ta.value);
  sending = true;
  keep();
  const result = await sendDraft(text, {
    paste: (t) => {
      if (!ctx.paste(t)) return false;
      closeDraft(); // the program has it: the sheet goes while Enter waits its moment
      return true;
    },
    enter: () => ctx.enter(),
    still: () => ctx.currentKey() === k,
    onOutput: ctx.onOutput,
  });
  sending = false;
  if (result === 'sent') {
    store.delete(k);
    if (key === k && !sheet.open) ta.value = '';
    mark();
  } else if (result === 'cancelled') {
    toast('Enter was not pressed, so the message was not sent. The draft is kept.', 5000);
  } else if (result === 'no-enter') {
    toast('The message went to the program, but Enter could not be pressed after it. The draft is kept.', 6000);
  } else {
    refresh();
  }
}

// An image pasted into the draft goes to the session's host, as any pasted image does
// (attach.js), and its path is put where it was pasted.
async function onPaste(e) {
  const images = pasteImages(e.clipboardData);
  if (!images.length) return;
  e.preventDefault();
  const k = key;
  const [from, to] = [ta.selectionStart, ta.selectionEnd];
  let paths;
  try { paths = await imagePaths(images); } catch (err) { toast(err.message, 5000); return; }
  const insert = `${paths.join(' ')} `;
  if (sheet.open && key === k) {
    ta.setRangeText(insert, from, to, 'end');
    keep();
    refresh();
  } else {
    const had = store.get(k);
    store.set(k, had.slice(0, from) + insert + had.slice(to), ctx.created(k));
    mark();
  }
}
