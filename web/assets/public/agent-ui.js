// What agents put on the owner's screen: the notice that says what an agent did,
// and the cards it offers: a link to open, text to copy, a question to answer.
//
// Everything an agent wrote is set as text (textContent), never as markup, and the server has
// already limited its length and refused control characters. A link card shows the whole
// address it opens, and nothing opens or is copied until the owner taps.
//
// The notice comes in from the top edge it sits under and goes after a few seconds; a new one
// while it shows cross-fades its words in place (like the toast, ui.js). Cards rise from the
// bottom edge, stack up to three, and leave by fading down; their motion is the app's own
// (motion.js), so the Motion setting governs it.

import { el } from './ui.js';
import { show, hide, shown } from './motion.js';
import { crossfade } from './flip.js';
import { haptic } from './press.js';
import { icon } from './icon.js';
import { classifyLink, displayAddress } from './links.js';

const NOTE_MS = 4500;      // how long an attribution stays
const MESSAGE_MS = 7000;   // a message (notify op=toast) is there to be read
const CARDS_MAX = 3;
const NOTE_POSE = { from: { y: -8, scale: 1, opacity: 0 } };
const CARD_POSE = { from: { y: 14, scale: 1, opacity: 0 } };

let noteEl = null;
let cardsEl = null;
let noteTimer = 0;

export function initAgentUi(host) {
  noteEl = el('div', 'agent-note');
  noteEl.id = 'agent-note';
  noteEl.setAttribute('role', 'status');
  noteEl.hidden = true;
  cardsEl = el('div', 'agent-cards');
  cardsEl.id = 'agent-cards';
  host.append(noteEl, cardsEl);
}

// "Claude Code opened server.js:212": who in bold, then what. message: a message from the
// agent rather than a report of what it did (shown longer, its words as written).
export function agentNote(who, what, { message = false } = {}) {
  if (!noteEl || !what) return;
  const fill = () => {
    noteEl.textContent = '';
    const words = el('span', 'agent-note-text');
    words.append(el('b', 'agent-who', who || 'An agent'), document.createTextNode(message ? ': ' : ' '), document.createTextNode(what));
    noteEl.append(words);
    noteEl.classList.toggle('message', message);
  };
  if (shown(noteEl) && !noteEl.hidden) crossfade(noteEl, fill);
  else { fill(); noteEl.style.pointerEvents = ''; show(noteEl, NOTE_POSE); }
  clearTimeout(noteTimer);
  noteTimer = setTimeout(() => { if (shown(noteEl)) hide(noteEl, NOTE_POSE); }, message ? MESSAGE_MS : NOTE_MS);
}

function card(id, who, title) {
  const c = el('div', 'agent-card');
  c.dataset.id = id;
  c.setAttribute('role', 'group');
  const head = el('div', 'agent-card-head');
  head.append(el('b', 'agent-who', who || 'An agent'), document.createTextNode(` ${title}`));
  const close = el('button', 'agent-card-x');
  close.type = 'button';
  close.append(icon('close', { size: 14 }));
  close.setAttribute('aria-label', 'Dismiss');
  close.addEventListener('click', () => dropCard(c));
  head.append(close);
  c.append(head);
  return c;
}

function placeCard(c) {
  for (const old of cardsEl.querySelectorAll(`.agent-card[data-id="${CSS.escape(c.dataset.id)}"]`)) old.remove();
  cardsEl.append(c);
  // Too many: the oldest links go. A question is never pushed off (the host allows few).
  const live = [...cardsEl.children].filter((x) => !x.classList.contains('leaving'));
  let over = live.length - CARDS_MAX;
  for (const x of live) if (over > 0 && !x.classList.contains('ask')) { dropCard(x); over--; }
  c.hidden = true;
  moved();
  show(c, { ...CARD_POSE, onDone: moved }); // still for a moment after it has arrived, too
}

// A question's buttons take no tap for a moment after the card appears or anything moves it,
// so a tap meant for what was there before does not answer it.
const SETTLE_MS = 500;
function moved() {
  const t = performance.now();
  for (const x of cardsEl.children) x.movedAt = t;
}
const settling = (c) => performance.now() - (c.movedAt || 0) < SETTLE_MS;

// Agent control was switched off: every card goes.
export function dropAll() {
  for (const c of [...(cardsEl?.children || [])]) dropCard(c);
}

function dropCard(c, { after = 0 } = {}) {
  if (!c || c.classList.contains('leaving')) return;
  const go = () => {
    c.classList.add('leaving');
    hide(c, { ...CARD_POSE, onDone: () => { c.remove(); moved(); } });
  };
  if (after) setTimeout(go, after); else go();
}

const actions = (...buttons) => { const a = el('div', 'agent-card-actions'); a.append(...buttons); return a; };
function btn(label, cls, fn) {
  const b = el('button', `btn small ${cls || ''}`.trim(), label);
  b.type = 'button';
  b.addEventListener('click', fn);
  return b;
}

// A link (the full address shown, opened only by a tap) or text to copy.
export function linkCard({ url, copy, label }, who) {
  const id = `link-${Date.now()}`;
  const c = card(id, who, url ? 'offers a link' : 'offers text to copy');
  if (label) c.append(el('div', 'agent-card-label', label));
  if (url) {
    const target = classifyLink(url);
    if (!target || target.kind !== 'web') return;
    c.append(el('div', 'agent-card-url', displayAddress(target.url)));
    c.append(actions(
      btn('Dismiss', '', () => dropCard(c)),
      btn('Open', 'primary', () => { window.open(target.url, '_blank', 'noopener,noreferrer'); dropCard(c); }),
    ));
  } else {
    c.append(el('pre', 'agent-card-copy', copy));
    const b = btn('Copy', 'primary', async () => {
      try {
        await navigator.clipboard.writeText(copy);
        b.textContent = 'Copied';
        dropCard(c, { after: 900 });
      } catch { b.textContent = 'Could not copy'; }
    });
    c.append(actions(btn('Dismiss', '', () => dropCard(c)), b));
  }
  placeCard(c);
}

// A question: one button per answer. The answer goes to the host (answer()); the card stays
// until the host says the question is done, here or on another device.
export function askCard({ id, question, options, kind, danger }, who, answer) {
  const c = card(`ask-${id}`, who, kind === 'close' ? 'needs your OK' : 'asks');
  c.classList.add('ask');
  c.append(el('div', 'agent-card-q', question));
  const bs = options.map((o, i) => btn(o, i === danger ? 'danger' : i === 0 ? 'primary' : '', () => {
    if (settling(c)) return;
    haptic();
    for (const x of bs) x.disabled = true;
    bs[i].classList.add('chosen');
    answer(id, i);
  }));
  // The first answer last, where the thumb is (like the app's other sheets: Cancel, then Create).
  c.append(actions(...bs.slice().reverse()));
  placeCard(c);
}

export function askDone(id, label) {
  const c = cardsEl?.querySelector(`.agent-card[data-id="${CSS.escape(`ask-${id}`)}"]`);
  if (!c) return;
  if (label) {
    const q = c.querySelector('.agent-card-actions');
    if (q) crossfade(q, () => { q.textContent = ''; q.append(el('span', 'agent-card-done', `Answered: ${label}`)); });
    dropCard(c, { after: 1200 });
  } else dropCard(c);
}
