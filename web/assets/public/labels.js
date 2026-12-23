// How a session is named and drawn: its labels, its icon, and the words for what it wants.

import { icon } from './icon.js';

export const SHELLS = new Set(['zsh', 'bash', 'fish', 'sh', 'dash', 'ksh', 'mksh', 'tcsh', 'csh', 'nu', 'xonsh', 'login', 'elvish']);

// ~/workspace/home-finances -> ~/w/home-finances (fish-style)
export function abbrevPath(p) {
  if (!p) return '';
  const parts = p.split('/');
  return parts.map((seg, i) => {
    if (i === parts.length - 1 || seg === '' || seg === '~') return seg;
    return seg.startsWith('.') ? seg.slice(0, 2) : [...seg][0];
  }).join('/');
}
export function baseName(p) {
  if (!p || p === '~' || p === '/') return p || '';
  return p.replace(/\/+$/, '').split('/').pop();
}
export function labelsFor(s) {
  if (s.agent) return { primary: s.title || baseName(s.path) || s.agent.label, secondary: abbrevPath(s.path) };
  const cmd = (s.command || '').replace(/^-/, '');
  return { primary: abbrevPath(s.path) || s.name, secondary: cmd && !SHELLS.has(cmd) ? cmd : '' };
}
// The name the user gave a session ('' for tmux's own numbers).
export const userName = (s) => (/^\d+$/.test(s.name) ? '' : s.name);

export function iconEl(s) {
  const span = document.createElement('span');
  span.className = 'sess-icon';
  if (!s.agent) {
    span.classList.add('shell');
    span.append(icon('shell', { size: 18 }));
    return span;
  }
  span.title = s.agent.label;
  // A mark with room around it in its file is drawn larger, clipped to the box (icons.json).
  if (s.agent.scale) span.style.setProperty('--mark-scale', s.agent.scale);
  // A mark with a version for light backgrounds has both, and the theme shows one (style.css).
  const files = s.agent.iconLight ? [[s.agent.icon, 'mark-dark'], [s.agent.iconLight, 'mark-light']] : [[s.agent.icon, '']];
  for (const [file, cls] of files) {
    const img = new Image();
    img.alt = '';
    img.decoding = 'async';
    if (cls) img.className = cls;
    img.src = new URL(`./icons/agents/${file}`, import.meta.url).href;
    img.onerror = () => {
      span.textContent = s.agent.label[0];
      span.classList.add('mono', `mono-${s.agent.id}`);
    };
    span.append(img);
  }
  return span;
}

export function attentionWords(att) {
  if (att.kind === 'notify') return att.text || 'sent a notification';
  if (att.kind === 'bell') return 'rang the bell';
  return 'is waiting for you';
}
// Which session: an agent's conversation title, or for a shell its name if it was given one
// (directories alone often look alike).
export function attentionText(s) {
  const who = (!s.agent && userName(s)) || labelsFor(s).primary;
  const words = attentionWords(s.attention);
  return s.attention.kind === 'notify' && s.attention.text ? `${who}: ${words}` : `${who} ${words}`;
}
