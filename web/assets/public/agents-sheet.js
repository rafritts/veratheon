// The Agents section of the settings sheet (SPEC-0015): each host's switches, for agent
// control and for agents typing in its terminals, and what agents did there lately. The
// switches live on the host and only the owner's pages can change them: agents have no way
// to. The log never holds what an agent typed.

import { $, el } from './ui.js';
import { show } from './motion.js';
import { hostList, multiHost, ago } from './hosts.js';

const SHOWN = 8; // actions listed per host

async function hostState(h) {
  try {
    const r = await h.api('/api/host/agents', { timeout: 4000 });
    return r.ok ? await r.json() : null;
  } catch { return null; }
}

// A switch row: its words, and a switch that PUTs { [field]: on } to the host, going back
// if the host refuses.
function switchRow(h, label, hint, field, on, after = () => {}, disabled = false) {
  const line = el('div', 'set-row');
  const text = el('div', 'set-text');
  const name = multiHost() ? `${label} on ${h.name}` : label;
  const hintEl = el('div', 'set-hint', hint);
  text.append(el('div', 'set-label', name), hintEl);
  const sw = el('button', 'switch');
  sw.setAttribute('role', 'switch');
  sw.setAttribute('aria-label', name);
  sw.setAttribute('aria-checked', String(!!on));
  if (disabled) {
    sw.disabled = true;
    line.classList.add('set-row-inert');
  } else {
    sw.addEventListener('click', async () => {
      const want = sw.getAttribute('aria-checked') !== 'true';
      sw.setAttribute('aria-checked', String(want));
      after(want);
      try {
        const r = await h.api('/api/host/agents', { method: 'PUT', json: { [field]: want } });
        if (!r.ok) throw new Error();
      } catch { sw.setAttribute('aria-checked', String(!want)); after(!want); }
    });
  }
  line.append(text, sw);
  return { line, sw, hintEl };
}

const TERMINALS = 'Let agents type in my terminals';
const TERMINALS_HINT = 'Agents can start sessions running commands, type into your other sessions and read them, and type drafts at your prompt. What they type runs as you, outside their own sandbox.';

function row(h, st) {
  const box = el('div', 'agents-host');
  const canManage = !!(h.local || h.cloudManaged);
  const peerNote = canManage ? '' : ' Open this host directly or via veratheon.com to change switches.';
  // The second switch, under the first: it has no effect while agent control is off, and
  // looks so.
  let terms = null;
  const applies = (on) => {
    if (!terms) return;
    terms.sw.disabled = !canManage || !on;
    terms.line.classList.toggle('set-row-inert', !canManage || !on);
    terms.hintEl.textContent = (on ? TERMINALS_HINT : `${TERMINALS_HINT} No effect while agent control is off.`) + peerNote;
  };
  const main = switchRow(h, 'Let agents control this app',
    'Agents can open files, change these settings, start sessions, put keys on the key bar and ask you questions, each shown as theirs. They cannot close a session or answer for you. Programs running as you on this computer are not stopped by this switch.' + peerNote,
    'enabled', st.enabled, applies, !canManage);
  box.append(main.line);
  terms = switchRow(h, TERMINALS, TERMINALS_HINT + peerNote, 'terminals', !!st.terminals, () => {}, !canManage);
  terms.line.classList.add('agents-terminals');
  box.append(terms.line);
  applies(!!st.enabled);
  const log = st.log || [];
  const list = el('ul', 'agents-log');
  list.setAttribute('aria-label', 'Recent agent actions');
  if (!log.length) list.append(el('li', 'agents-log-empty', 'No agent has done anything here yet.'));
  for (const a of log.slice(0, SHOWN)) {
    const li = el('li');
    li.append(el('span', 'agents-log-what', `${a.agent} ${a.action}`), el('span', 'agents-log-when', `${a.session ? `${a.session} · ` : ''}${ago(a.at)}`));
    list.append(li);
  }
  box.append(list);
  return box;
}

async function render() {
  const box = $('#agents-list');
  const hosts = hostList().filter((h) => h.local || h.state === 'connected');
  const states = await Promise.all(hosts.map(hostState));
  box.textContent = '';
  hosts.forEach((h, i) => { if (states[i]) box.append(row(h, states[i])); });
  if (!box.childElementCount) box.append(el('p', 'set-hint', 'No host answered.'));
  const sec = $('#agents-section');
  if (sec.hidden) show(sec, { from: { y: 0, scale: 1, opacity: 0 } });
}

export function initAgentsSheet() {
  $('#settings-btn').addEventListener('click', () => { render(); });
}
