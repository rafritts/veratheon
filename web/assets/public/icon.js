// Interface icons by meaning (SPEC-0014; the meanings and their symbols are in
// icons/ICONS.md). The server puts every icon into the page as a <symbol id="i-<meaning>">
// (icons.js), so an icon is a reference to it: no path data here, no request, nothing late.
// Markup writes the same thing by hand:
//   <svg class="icon" width="18" height="18" aria-hidden="true"><use href="#i-settings"/></svg>
// An icon is decoration: the control it sits in carries the name (aria-label, title).

const NS = 'http://www.w3.org/2000/svg';

export function icon(meaning, { size = 18, cls = '' } = {}) {
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('class', cls ? `icon ${cls}` : 'icon');
  svg.setAttribute('width', size);
  svg.setAttribute('height', size);
  svg.setAttribute('aria-hidden', 'true');
  const use = document.createElementNS(NS, 'use');
  use.setAttribute('href', `#i-${meaning}`);
  svg.append(use);
  return svg;
}

// The same, as markup, for code that builds HTML in strings.
export function iconMarkup(meaning, { size = 18, cls = '' } = {}) {
  return `<svg class="${cls ? `icon ${cls}` : 'icon'}" width="${size}" height="${size}" aria-hidden="true"><use href="#i-${meaning}"/></svg>`;
}
