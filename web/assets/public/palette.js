// Quick switcher / command palette (Cmd+K on macOS, Ctrl+Shift+K or Alt+K elsewhere).
// Fuzzy-filters all sessions across every connected host plus core multiplexer actions.

import { labelsFor } from './labels.js';
import { isMac } from './keys.js';

function scoreMatch(query, haystack) {
  if (!query) return 1;
  const q = query.toLowerCase();
  const h = haystack.toLowerCase();
  const exact = h.indexOf(q);
  if (exact >= 0) return 100 - Math.min(exact, 60);
  // Ordered character subsequence match.
  let qi = 0;
  let gaps = 0;
  let last = -1;
  for (let i = 0; i < h.length && qi < q.length; i++) {
    if (h[i] === q[qi]) {
      if (last >= 0 && i > last + 1) gaps += i - last - 1;
      last = i;
      qi++;
    }
  }
  return qi === q.length ? Math.max(1, 40 - gaps) : 0;
}

export function createPalette({
  getSessions,
  currentKey,
  hostList,
  multiHost,
  selectSession,
  quickNew,
  openNewSheet,
  openFiles,
  openFind,
  toggleTheme,
  openSettings,
  openServer,
  cloudBackUrl,
  noteFocus,
  restoreFocus,
}) {
  const wrap = document.createElement('div');
  wrap.id = 'palette-wrap';
  wrap.className = 'palette-wrap';
  wrap.hidden = true;

  const scrim = document.createElement('div');
  scrim.className = 'palette-scrim';

  const box = document.createElement('div');
  box.className = 'palette';
  box.setAttribute('role', 'dialog');
  box.setAttribute('aria-modal', 'true');
  box.setAttribute('aria-label', 'Quick switcher');

  const head = document.createElement('div');
  head.className = 'palette-head';

  const input = document.createElement('input');
  input.type = 'search';
  input.className = 'palette-input';
  input.placeholder = 'Jump to session or action…';
  input.setAttribute('aria-label', 'Jump to session or action');
  input.setAttribute('autocomplete', 'off');
  input.setAttribute('autocorrect', 'off');
  input.setAttribute('autocapitalize', 'off');
  input.spellcheck = false;

  const hint = document.createElement('kbd');
  hint.className = 'palette-kbd';
  hint.textContent = 'Esc';

  head.append(input, hint);

  const list = document.createElement('ul');
  list.className = 'palette-list';
  list.setAttribute('role', 'listbox');

  const empty = document.createElement('div');
  empty.className = 'palette-empty';
  empty.textContent = 'No matching sessions or actions.';
  empty.hidden = true;

  box.append(head, list, empty);
  wrap.append(scrim, box);
  document.body.append(wrap);

  let opened = false;
  let items = [];
  let active = 0;

  function buildItems(query) {
    const curKey = currentKey();
    const multi = multiHost();
    const hosts = hostList();
    const hostById = new Map(hosts.map((h) => [h.id, h]));
    const out = [];

    for (const s of getSessions()) {
      const lab = labelsFor(s);
      const h = hostById.get(s.hostId);
      const hostName = h?.name || '';
      const searchText = [lab.primary, lab.secondary, s.name, s.path, s.command, s.agent?.name, hostName]
        .filter(Boolean)
        .join(' ');
      const sc = scoreMatch(query, searchText);
      if (!sc) continue;
      const boost = s.attention ? 15 : s.key === curKey ? -5 : 0;
      out.push({
        kind: 'session',
        score: sc + 20 + boost,
        title: lab.primary,
        sub: [lab.secondary, multi ? hostName : ''].filter(Boolean).join(' · '),
        badge: s.attention ? 'waiting' : s.key === curKey ? 'current' : '',
        badgeKind: s.attention ? 'warn' : 'dim',
        run: () => selectSession(s.key),
      });
    }

    const actions = [
      { title: 'New session', sub: 'Start a shell session', kbd: '', run: () => quickNew() },
      { title: 'New session with options…', sub: 'Pick host, directory, or command', kbd: '', run: () => openNewSheet() },
    ];
    if (curKey) {
      actions.push(
        { title: 'Find in terminal', sub: 'Search scrollback and live screen', kbd: isMac ? '⌘F' : 'Ctrl+Shift+F', run: () => openFind() },
        { title: 'Open files', sub: 'Browse files and git diffs for current session', kbd: '', run: () => openFiles(curKey) },
      );
    }
    if (multi) {
      for (const h of hosts) {
        if (h.state !== 'connected' || !h.usable) continue;
        actions.push({
          title: `New session on ${h.name}`,
          sub: 'Start a shell on this host',
          kbd: '',
          run: () => quickNew(h.id),
        });
      }
    }
    actions.push(
      { title: 'Toggle theme', sub: 'Switch between dark and light theme', kbd: '', run: () => toggleTheme() },
      { title: 'Settings', sub: 'Appearance, keys, notifications, hosts, agents', kbd: '', run: () => openSettings() },
      { title: 'Server status', sub: 'Sessions, devices, Tailscale, updates, logs', kbd: '', run: () => openServer() },
    );
    const back = cloudBackUrl();
    if (back) {
      actions.push({ title: 'All machines', sub: 'Return to Veratheon Cloud dashboard', kbd: '', run: () => { location.href = back; } });
    }

    for (const a of actions) {
      const sc = scoreMatch(query, `${a.title} ${a.sub}`);
      if (!sc) continue;
      out.push({
        kind: 'action',
        score: query ? sc : sc - 10,
        title: a.title,
        sub: a.sub,
        badge: a.kbd,
        badgeKind: 'kbd',
        run: a.run,
      });
    }

    out.sort((a, b) => b.score - a.score);
    return out.slice(0, 30);
  }

  function render() {
    items = buildItems(input.value.trim());
    if (active >= items.length) active = Math.max(0, items.length - 1);
    list.textContent = '';
    empty.hidden = items.length > 0;
    items.forEach((item, i) => {
      const li = document.createElement('li');
      li.className = 'palette-item' + (i === active ? ' active' : '');
      li.setAttribute('role', 'option');
      li.setAttribute('aria-selected', String(i === active));

      const left = document.createElement('div');
      left.className = 'palette-text';
      const title = document.createElement('span');
      title.className = 'palette-title';
      title.textContent = item.title;
      left.append(title);
      if (item.sub) {
        const sub = document.createElement('span');
        sub.className = 'palette-sub';
        sub.textContent = item.sub;
        left.append(sub);
      }

      li.append(left);
      if (item.badge) {
        const b = document.createElement('span');
        b.className = `palette-badge ${item.badgeKind}`;
        b.textContent = item.badge;
        li.append(b);
      }

      li.addEventListener('pointerenter', () => setActive(i, false));
      li.addEventListener('click', () => runItem(i));
      list.append(li);
    });
  }

  function setActive(idx, scroll = true) {
    if (!items.length) return;
    active = (idx + items.length) % items.length;
    for (let i = 0; i < list.children.length; i++) {
      const el = list.children[i];
      const on = i === active;
      el.classList.toggle('active', on);
      el.setAttribute('aria-selected', String(on));
      if (on && scroll) el.scrollIntoView({ block: 'nearest' });
    }
  }

  function runItem(idx) {
    const item = items[idx];
    if (!item) return;
    close({ refocus: false });
    item.run();
  }

  function open() {
    if (opened) return;
    noteFocus();
    opened = true;
    wrap.hidden = false;
    input.value = '';
    active = 0;
    render();
    requestAnimationFrame(() => input.focus());
  }

  function close({ refocus = true } = {}) {
    if (!opened) return;
    opened = false;
    wrap.hidden = true;
    if (refocus) restoreFocus();
  }

  function toggle() {
    if (opened) close({ refocus: true });
    else open();
  }

  scrim.addEventListener('click', () => close({ refocus: true }));
  input.addEventListener('input', () => { active = 0; render(); });
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close({ refocus: true });
      return;
    }
    if (e.key === 'ArrowDown' || (e.ctrlKey && e.key.toLowerCase() === 'n')) {
      e.preventDefault();
      setActive(active + 1);
      return;
    }
    if (e.key === 'ArrowUp' || (e.ctrlKey && e.key.toLowerCase() === 'p')) {
      e.preventDefault();
      setActive(active - 1);
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      runItem(active);
    }
  });

  return {
    open,
    close,
    toggle,
    isOpen: () => opened,
  };
}
