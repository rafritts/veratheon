// The tab title, and its attention notice.
//
// The server decides when a session wants its owner (internal/mux/attention) and clears it
// once the session is looked at in a visible tab anywhere. Here: the tab title alternating
// between its normal text and the notice, at a calm pace, for as long as any session wants
// you (the one on screen counts only while the tab is hidden).

import * as settings from './settings.js';
import { attentionText } from './labels.js';
import { getHost, connectedCount } from './hosts.js';

const FLASH_MS = 1500;
let baseTitle = 'Veratheon';
let noticeTitle = '';
let flashShown = false;

// sessions: every host's (keyed by host and id). With more than one host connected, the
// notice starts with the host's name, since the same directory can be open on several.
function attentionNotice(sessions, currentKey) {
  const hidden = document.visibilityState !== 'visible';
  const want = sessions.filter((s) => s.attention && (hidden || s.key !== currentKey))
    .sort((a, b) => b.attention.at - a.attention.at);
  if (!want.length) return '';
  const host = connectedCount() > 1 ? getHost(want[0].hostId)?.name : '';
  return `● ${host ? `${host} · ` : ''}${attentionText(want[0])}${want.length > 1 ? ` (+${want.length - 1})` : ''}`;
}

// Background tabs throttle the page's timers (to once a minute after a while in Chrome), so
// the tick comes from a worker, whose timers keep their rate. Without workers, a plain timer.
let tickWorker = null;
let tickTimer = 0;
try {
  tickWorker = new Worker(new URL('./ticker.js', import.meta.url));
  tickWorker.onmessage = flashTick;
  tickWorker.onerror = () => { tickWorker = null; };
} catch { tickWorker = null; }
function setTicker(ms) {
  if (tickWorker) { tickWorker.postMessage(ms); return; }
  clearInterval(tickTimer);
  tickTimer = ms ? setInterval(flashTick, ms) : 0;
}
function flashTick() {
  if (!noticeTitle) return;
  flashShown = !flashShown;
  document.title = flashShown ? noticeTitle : baseTitle;
}

// The title without a notice: the session on screen.
export function setBaseTitle(text) { baseTitle = text; }

export function updateTitle(sessions, currentKey) {
  const notice = settings.get('attentionTitle') ? attentionNotice(sessions, currentKey) : '';
  if (!notice) {
    if (noticeTitle) setTicker(0);
    noticeTitle = '';
    flashShown = false;
    if (document.title !== baseTitle) document.title = baseTitle;
    return;
  }
  if (!noticeTitle) {
    // Start on the notice, so a glance at the tab shows it straight away.
    flashShown = true;
    setTicker(FLASH_MS);
  }
  noticeTitle = notice;
  document.title = flashShown ? noticeTitle : baseTitle;
}
