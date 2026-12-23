// The notice on the page opened on the machine itself (SPEC-0016, "Can other devices reach
// it"): when the page is on loopback and other devices cannot reach this host, a small chip
// over the top right of the terminal says so, with the command to run. Dismissed, it stays
// dismissed on this browser. The server says only the state and the address
// (GET /api/host/reach, reach.js); the words are here.

import { $, el, store, reveal } from './ui.js';

const LOOPBACK = new Set(['127.0.0.1', 'localhost', '[::1]', '::1']);
const KEY = 'reachNoticeDismissed';
const POSE = { from: { y: -10, scale: 0.96, opacity: 0 }, origin: 'top right' };

// [what, command] for a state that is not reachable, or null.
export function reachNoticeText(r, port) {
  switch (r?.state) {
    case 'none':
      return ['Other devices can’t open Veratheon yet: this host isn’t on Tailscale. To connect it, run', 'veratheon connect'];
    case 'machine-tailscale-not-served':
      return [`Other devices can’t open Veratheon yet: Tailscale runs here but doesn’t serve port ${port}. Run`, `tailscale serve --bg --https=${port} http://127.0.0.1:${port}`];
    case 'built-in-pending':
      if (r.waiting === 'sign-in') return ['Other devices can’t open Veratheon yet: built-in Tailscale is waiting for you to sign in. Run', 'veratheon connect'];
      if (r.waiting === 'approval') return ['Other devices can’t open Veratheon yet: the device is waiting for approval on your tailnet. See', 'veratheon status'];
      if (r.waiting === 'settings') return ['Other devices can’t open Veratheon yet: your tailnet needs a setting turned on. See', 'veratheon status'];
      if (r.waiting === 'starting') return null;
      return ['Other devices can’t open Veratheon yet: built-in Tailscale isn’t running. See', 'veratheon status'];
    default:
      return null;
  }
}

async function check() {
  if (!LOOPBACK.has(location.hostname) || store.get(KEY, false)) return;
  let r;
  try {
    const res = await fetch('/api/host/reach', { cache: 'no-store' });
    if (!res.ok) return;
    r = await res.json();
  } catch { return; }
  const port = Number(location.port) || 8372;
  const text = reachNoticeText(r, port);
  const wrap = $('#term-wrap');
  if (!text || !wrap) return;
  const chip = el('div');
  chip.id = 'reach-chip';
  chip.setAttribute('role', 'status');
  chip.hidden = true;
  const words = el('span', 'reach-words', `${text[0]} `);
  words.append(el('code', null, text[1]));
  const close = el('button');
  close.type = 'button';
  close.setAttribute('aria-label', 'Dismiss');
  close.title = 'Dismiss';
  close.innerHTML = '<svg class="icon" width="14" height="14" aria-hidden="true"><use href="#i-close"/></svg>';
  close.addEventListener('click', () => { store.set(KEY, true); reveal(chip, false, { ...POSE, onDone: () => chip.remove() }); });
  // Clicks here are the chip's: the terminal under it does not take them as its own (the
  // command can be selected and copied). Its touches and mouse-ups are left out by the
  // terminal itself (app.js OVER_TERM); a press here does not take the session's size.
  chip.addEventListener('pointerdown', (e) => e.stopPropagation(), { passive: true });
  chip.append(words, close);
  wrap.append(chip);
  reveal(chip, true, POSE);
}

// After the page has drawn its first screen, so it never holds that up.
if (document.readyState === 'complete') setTimeout(check, 600);
else addEventListener('load', () => setTimeout(check, 600), { once: true });
