// Copy and paste.
//
// Copy: the scrollback rows and the live screen (live.js) are page text, so long-press,
// drag, double-click, the native menu and Cmd+C all work as they do on any page, across
// both. The shortcuts also work while the caret is in the inline field or the terminal: Cmd+C on a
// Mac, Ctrl+Shift+C, and elsewhere Ctrl+C when something is selected. Ctrl+C with nothing
// selected is always an interrupt.
// Paste: Cmd/Ctrl+V, Ctrl+Shift+V, right-click > Paste, middle-click on Linux and the Paste
// key all hand their text to `paste` (app.js), which puts it where typed text would go. A
// paste with no text but an image (a screenshot) goes to attach.js instead, which sends it
// to the host and pastes its path.

import { joinRows } from './live.js';
import { $, isTouch, toast } from './ui.js';
import { createSheet } from './sheets.js';
import { isMac, isLinux } from './keys.js';
import { attachImages, pasteImages, pickImages, onlyAddress } from './attach.js';

let term = null;
let scroller = null;
let paste = (text) => {};
let focusForMode = () => {};
let noteFocus = () => {};
let restoreFocus = () => {};

const editableEl = (a) => !!a && (a.tagName === 'TEXTAREA' || a.tagName === 'INPUT' || a.isContentEditable);

// Selected terminal text: a page selection in the scrollback or live screen, or xterm's own
// (Shift-drag, or Option-drag on a Mac, in a program that reads the mouse).
export function termSelection() {
  const text = pageSelectionText();
  if (text) return text;
  return term.hasSelection() ? term.getSelection() : '';
}
// The page selection within the terminal, rebuilt from its rows so soft-wrapped lines come
// out as one line (live.js joinRows); '' if the selection isn't in the terminal.
function pageSelectionText() {
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed || !sel.rangeCount) return '';
  const range = sel.getRangeAt(0);
  if (!scroller.contains(range.commonAncestorContainer)) return '';
  const rows = [...scroller.querySelectorAll('#history .hr, #live-text .hr')].filter((r) => range.intersectsNode(r));
  if (!rows.length) return sel.toString();
  return joinRows(rows.map((row) => {
    const r = document.createRange();
    r.selectNodeContents(row);
    if (row.contains(range.startContainer)) r.setStart(range.startContainer, range.startOffset);
    if (row.contains(range.endContainer)) r.setEnd(range.endContainer, range.endOffset);
    return { text: r.toString(), cont: row.classList.contains('w') };
  }));
}
function clearTermSelection() {
  term.clearSelection();
  const sel = window.getSelection();
  if (sel && !sel.isCollapsed && scroller.contains(sel.anchorNode)) sel.removeAllRanges();
}

export async function copyText(text) {
  if (window.isSecureContext && navigator.clipboard?.writeText) {
    try { await navigator.clipboard.writeText(text); return true; } catch {}
  }
  // No clipboard API (plain http) or refused: copy through a field, inside the key press.
  const prev = document.activeElement;
  const ta = Object.assign(document.createElement('textarea'), { value: text });
  ta.style.cssText = 'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0';
  document.body.append(ta);
  ta.select();
  let ok = false;
  try { ok = document.execCommand('copy'); } catch {}
  ta.remove();
  prev?.focus?.({ preventScroll: true });
  return ok;
}

// The copy shortcuts. Capture phase on window: runs before xterm or the inline field see the key.
function onCopyKey(e) {
  if (e.defaultPrevented || e.isComposing) return;
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (k !== 'c' || e.altKey) return;
  const a = document.activeElement;
  if (editableEl(a) && a !== term.textarea && a.selectionStart !== a.selectionEnd) return; // a field's own text
  const cmdC = isMac && e.metaKey && !e.ctrlKey;
  const ctrlShiftC = e.ctrlKey && e.shiftKey && !e.metaKey;
  const ctrlC = !isMac && e.ctrlKey && !e.shiftKey && !e.metaKey;
  if (!(cmdC || ctrlShiftC || ctrlC)) return;
  const text = termSelection();
  if (!text) return; // Ctrl+C with nothing selected: an interrupt, as always
  e.preventDefault();
  e.stopPropagation();
  copyText(text).then((ok) => { if (!ok) toast('Could not copy: the browser refused.'); else if (ctrlC) toast('Copied'); });
  if (ctrlC) clearTermSelection(); // so the next Ctrl+C interrupts
}

// ---- the Paste key, and the paste chip
//
// The Paste key reads the clipboard. Where the browser refuses (permission dismissed, or no
// clipboard API on plain http), a field opens to long-press and Paste into: the platform's
// own paste, which always works.

const pasteChip = $('#paste-chip');
const pasteCatch = $('#paste-catch');
// It rises from the bottom edge it sits on, drops back out faster, and can be dragged down
// to put it away, like a sheet (sheets.js). The terminal's edge clips it as it goes.
const pasteSheet = createSheet({
  wrap: pasteChip,
  sheet: pasteChip,
  form: () => 'bottom',
  noDrag: '#paste-chip-close',
  modal: () => false, // a chip over the terminal, not a dialog: Tab is not kept in it
  requestClose: (o) => closePasteChip(o),
});
export async function doPaste() {
  const got = await readClipboard();
  if (got == null) { openPasteChip(); return; }
  if (got.images.length) attachImages(got.images); else paste(got.text);
}
// The clipboard as { text, images }: its text if it has any, else its images; null if the
// browser won't say. read() can see images (and shows the same prompt or Paste button as
// readText); where it is missing, or fails for a reason other than being refused, readText.
async function readClipboard() {
  const cb = navigator.clipboard;
  if (cb?.read) {
    try {
      let text = '';
      const images = [];
      for (const item of await cb.read()) {
        if (item.types.includes('text/plain')) text += await (await item.getType('text/plain')).text();
        const type = item.types.includes('image/png') ? 'image/png' : item.types.find((t) => t.startsWith('image/'));
        if (type) {
          const blob = await item.getType(type);
          images.push(new File([blob], 'clipboard', { type: blob.type || type }));
        }
      }
      return text && !(images.length && onlyAddress(text)) ? { text, images: [] } : { text: '', images };
    } catch (e) {
      if (e?.name === 'NotAllowedError') return null;
    }
  }
  try { return { text: await cb.readText(), images: [] }; } catch { return null; }
}
function openPasteChip() {
  noteFocus();
  pasteCatch.value = '';
  pasteSheet.show();
  pasteCatch.focus({ preventScroll: true });
}
function closePasteChip({ velocity } = {}) {
  if (!pasteSheet.open) return;
  pasteSheet.hide({ velocity });
  pasteCatch.value = '';
  restoreFocus();
}

// ---- right-click and middle-click paste
//
// Desktop right-click on the terminal: on a selection, the native menu offers Copy. Anywhere
// else a small field slips under the pointer (as xterm does), so the native menu offers Paste.
// On Linux the middle button pastes the primary selection into whatever is under it; the
// same field catches that (xterm did the same), so it goes where typing goes too.

const ctxPaste = Object.assign(document.createElement('textarea'), { tabIndex: -1 });
ctxPaste.setAttribute('aria-hidden', 'true');
ctxPaste.style.cssText = 'position:fixed;width:20px;height:20px;opacity:0;z-index:1000;resize:none;border:0;padding:0;display:none';
function ctxPasteUnder(e) {
  const middle = e.button === 1 && isLinux;
  if (!(e.button === 2 || middle) || !e.target.closest('#history, #live-text') || isTouch()) return;
  if (!middle && termSelection()) return;
  if (middle && e.type === 'mousedown') e.preventDefault(); // keep the field focused through the release
  ctxPaste.style.left = `${e.clientX - 10}px`;
  ctxPaste.style.top = `${e.clientY - 10}px`;
  ctxPaste.style.display = 'block';
  ctxPaste.value = '';
  ctxPaste.focus({ preventScroll: true });
}
function ctxPasteDone() {
  if (ctxPaste.style.display === 'none') return;
  ctxPaste.style.display = 'none';
  focusForMode();
}

// paste(text): where pasted text goes. focusForMode, noteFocus, restoreFocus: app.js's focus
// handling, for the fields that briefly take the caret.
export function initClipboard(opts) {
  ({ term, scroller, paste, focusForMode, noteFocus, restoreFocus } = opts);

  window.addEventListener('keydown', onCopyKey, true);
  // Every copy of terminal text (menu, Cmd+C, iOS callout) goes through the row rebuild.
  document.addEventListener('copy', (e) => {
    const a = document.activeElement;
    if (editableEl(a) && a.selectionStart !== a.selectionEnd) return; // a field's own text
    const text = pageSelectionText();
    if (!text || !e.clipboardData) return;
    e.clipboardData.setData('text/plain', text);
    e.preventDefault();
  });
  // Ctrl+V (and Ctrl+Shift+V) paste in the terminal off a Mac, rather than sending ^V.
  term.attachCustomKeyEventHandler((e) =>
    !(e.type === 'keydown' && !isMac && e.ctrlKey && !e.altKey && !e.metaKey && e.key.toLowerCase() === 'v'));

  pasteCatch.addEventListener('paste', (e) => {
    const text = e.clipboardData?.getData('text/plain');
    if (text == null) return; // let it land in the field; 'input' picks it up
    e.preventDefault();
    closePasteChip();
    paste(text);
  });
  pasteCatch.addEventListener('input', () => {
    const text = pasteCatch.value;
    if (!text) return;
    closePasteChip();
    paste(text);
  });
  pasteCatch.addEventListener('keydown', (e) => { if (e.key === 'Escape') { e.preventDefault(); closePasteChip(); } });
  $('#paste-chip-close').addEventListener('click', closePasteChip);
  // A phone may offer no Paste at all for a clipboard holding only an image; the photo
  // library (where screenshots are) always works.
  $('#paste-chip-image').addEventListener('click', () => { pickImages(); closePasteChip(); });

  // An image pasted into any of the terminal's fields (the terminal's own, the inline field,
  // the paste chip, the right-click field) is sent to the host instead (attach.js). Capture
  // phase, so it is taken before xterm or the field's own handler, which only know text.
  document.addEventListener('paste', (e) => {
    const t = e.target;
    if (!(t instanceof Element) || !(t.closest('#term, #paste-chip') || t === ctxPaste)) return;
    const images = pasteImages(e.clipboardData);
    if (!images.length) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    if (t === pasteCatch) closePasteChip();
    if (t === ctxPaste) ctxPasteDone();
    attachImages(images);
  }, true);

  document.body.append(ctxPaste);
  scroller.addEventListener('mousedown', ctxPasteUnder);
  scroller.addEventListener('contextmenu', ctxPasteUnder);
  scroller.addEventListener('auxclick', ctxPasteUnder);
  ctxPaste.addEventListener('paste', (e) => {
    const text = e.clipboardData?.getData('text/plain');
    e.preventDefault();
    ctxPasteDone();
    if (text != null) paste(text);
  });
  ctxPaste.addEventListener('input', () => { // pasted without a paste event
    const text = ctxPaste.value;
    if (!text) return;
    ctxPaste.value = '';
    ctxPasteDone();
    paste(text);
  });
  ctxPaste.addEventListener('blur', () => { ctxPaste.style.display = 'none'; });
  ctxPaste.addEventListener('keydown', () => ctxPasteDone()); // the key lands where keys go
}
