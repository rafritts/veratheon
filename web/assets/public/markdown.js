// A small Markdown renderer for the file viewer (SPEC-0011). Pure: runs under Node too.
//
// Safety first: every piece of text from the file is escaped, raw HTML in the file is shown
// as text, and links are kept only for http(s) and mailto (opening in a new tab with
// noopener) or for relative paths, which become links into the viewer (data-path). Anything
// else (javascript:, data:, vbscript:, …) is rendered as plain text. Images are not loaded:
// they become links. The output is a string of HTML built only from escaped pieces.
//
// It covers what READMEs, specs and agent notes use: headings, paragraphs, emphasis, code
// spans and fenced or indented code, block quotes, ordered, unordered and task lists (nested
// by indentation), tables, rules, links and bare URLs.

export const escapeHtml = (s) => String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);

// The href to use, or null for a link that must not be one.
export function safeHref(raw) {
  const h = String(raw || '').trim().replace(/^<|>$/g, '');
  if (!h) return null;
  // Control characters and whitespace inside a scheme/URL are a classic bypass: refuse them.
  if (/[\u0000-\u001f\u007f]/.test(h)) return null;
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(h);
  if (scheme) {
    if (/\s/.test(h)) return null;
    return /^(https?|mailto)$/i.test(scheme[1]) ? { href: h, external: true } : null;
  }
  if (h.startsWith('//')) return null;
  if (h.startsWith('#')) return { anchor: h.slice(1) };
  return { path: h.replace(/[?#].*$/, ''), external: false };
}

function linkHtml(href, inner, title) {
  const t = title ? ` title="${escapeHtml(title)}"` : '';
  if (href.external) return `<a href="${escapeHtml(href.href)}" target="_blank" rel="noopener noreferrer"${t}>${inner}</a>`;
  if (href.anchor != null) return `<a href="#" data-anchor="${escapeHtml(slug(href.anchor))}"${t}>${inner}</a>`;
  return `<a href="#" data-path="${escapeHtml(decodeURIComponentSafe(href.path))}"${t}>${inner}</a>`;
}

function decodeURIComponentSafe(s) { try { return decodeURIComponent(s); } catch { return s; } }

export function slug(s) {
  return String(s).toLowerCase().trim().replace(/<[^>]*>/g, '').replace(/[^\p{L}\p{N}\s_-]/gu, '').replace(/\s+/g, '-');
}

const URL_BARE = /\bhttps?:\/\/[^\s\u0000<>"'`]+[^\s\u0000<>"'`.,;:!?)\]]/g;

// Inline Markdown -> HTML. Code spans, links and escapes are lifted out as placeholders
// first, so nothing inside them is touched by the emphasis rules; then the rest is escaped.
export function inline(src, sharedKeep = null) {
  const top = !sharedKeep;
  const keep = sharedKeep || [];
  const rawEsc = [];
  const ph = (html) => `\u0000${keep.push(html) - 1}\u0000`;
  let s = top ? String(src).replace(/\u0000/g, '') : String(src);
  if (top) {
    s = s.replace(/\\([\\`*_{}\[\]()#+\-.!|~<>])/g, (_, c) => {
      const idx = keep.push(escapeHtml(c)) - 1;
      rawEsc[idx] = c;
      return `\u0000${idx}\u0000`;
    });
    s = s.replace(/(`+)([\s\S]*?[^`])\1(?!`)/g, (_, _t, code) => ph(`<code>${escapeHtml(code.replace(/^ (.*) $/, '$1'))}</code>`));
  }
  const restoreRaw = (str) => (str ? str.replace(/\u0000(\d+)\u0000/g, (_, n) => rawEsc[Number(n)] ?? '') : str);
  // Images (not loaded: a link to them, labelled with their alt text) and links.
  s = s.replace(/(!?)\[((?:[^\[\]]|\[[^\[\]]*\])*)\]\(\s*(<[^>]*>|[^\s()]*(?:\([^\s()]*\)[^\s()]*)*)(?:\s+"([^"]*)")?\s*\)/g, (all, bang, label, url, title) => {
    const cleanUrl = restoreRaw(url);
    const cleanTitle = restoreRaw(title);
    const href = safeHref(cleanUrl);
    const text = bang ? `🖼 ${restoreRaw(label) || cleanUrl}` : label;
    const inner = bang ? escapeHtml(text) : inline(text, keep);
    return ph(href ? linkHtml(href, inner, cleanTitle) : inner);
  });
  s = s.replace(/<((?:https?|mailto):[^\s<>]+)>/gi, (_, u) => { const cu = restoreRaw(u); const h = safeHref(cu); return ph(h ? linkHtml(h, escapeHtml(cu)) : escapeHtml(cu)); });
  s = s.replace(URL_BARE, (u) => ph(linkHtml({ href: u, external: true }, escapeHtml(u))));
  s = escapeHtml(s);
  s = s.replace(/\*\*(?=\S)([\s\S]*?\S)\*\*/g, '<strong>$1</strong>')
    .replace(/(^|[^\p{L}\p{N}_])__(?=\S)([\s\S]*?\S)__(?![\p{L}\p{N}_])/gu, '$1<strong>$2</strong>')
    .replace(/\*(?=[^\s*])([^*]*?[^\s*])\*/g, '<em>$1</em>')
    .replace(/(^|[^\p{L}\p{N}_])_(?=[^\s_])([^_]*?[^\s_])_(?![\p{L}\p{N}_])/gu, '$1<em>$2</em>')
    .replace(/~~(?=\S)([\s\S]*?\S)~~/g, '<del>$1</del>')
    .replace(/ {2,}\n|\\\n/g, '<br>');
  if (top) {
    for (let i = 0; i < 4 && s.includes('\u0000'); i++) s = s.replace(/\u0000(\d+)\u0000/g, (_, n) => keep[Number(n)]);
  }
  return s;
}

const FENCE = /^ {0,3}(`{3,}|~{3,})\s*([^\s`]*)[^`]*$/;
const HR = /^ {0,3}([-*_])(?:\s*\1){2,}\s*$/;
const HEADING = /^ {0,3}(#{1,6})(?:\s+(.*?))?(?:\s+#+)?\s*$/;
const LIST = /^( *)([-*+]|\d{1,9}[.)])(\s+|$)(.*)$/;
const QUOTE = /^ {0,3}> ?(.*)$/;
const TABLE_CELL_SEP = /^:?-+:?$/;
const MAX_MD_DEPTH = 32;

function isTableSep(line) {
  const s = String(line || '').trim();
  if (!s || !s.includes('-')) return false;
  const trimmed = s.replace(/^\||\|$/g, '');
  const cells = trimmed.split('|');
  return cells.length > 0 && cells.every((c) => TABLE_CELL_SEP.test(c.trim()));
}

const splitRow = (line) => line.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map((c) => c.trim());

// Markdown -> HTML. `lines` may also be passed by the block-quote and list recursion.
export function renderMarkdown(src) {
  const lines = String(src).replace(/\r\n?/g, '\n').replace(/\t/g, '    ').split('\n');
  return blocks(lines, 0);
}

function blocks(lines, depth = 0) {
  if (depth >= MAX_MD_DEPTH) return `<p>${escapeHtml(lines.join('\n'))}</p>`;
  let out = '';
  let i = 0;
  const blank = (l) => !l || !l.trim();
  while (i < lines.length) {
    const line = lines[i];
    if (blank(line)) { i++; continue; }
    let m;
    if ((m = FENCE.exec(line))) {
      const fence = m[1], lang = m[2].toLowerCase().replace(/[^a-z0-9+#-]/g, '');
      const body = [];
      i++;
      while (i < lines.length && !new RegExp(`^ {0,3}${fence[0] === '`' ? '`' : '~'}{${fence.length},}\\s*$`).test(lines[i])) body.push(lines[i++]);
      i++;
      out += `<pre class="md-code"><code${lang ? ` data-lang="${escapeHtml(lang)}"` : ''}>${escapeHtml(body.join('\n'))}</code></pre>`;
      continue;
    }
    if (/^ {4}/.test(line)) {
      const body = [];
      while (i < lines.length && (/^ {4}/.test(lines[i]) || (blank(lines[i]) && /^ {4}/.test(lines[i + 1] || '')))) body.push(lines[i++].slice(4));
      out += `<pre class="md-code"><code>${escapeHtml(body.join('\n'))}</code></pre>`;
      continue;
    }
    if ((m = HEADING.exec(line))) {
      const n = m[1].length, text = m[2] || '';
      out += `<h${n} data-md-anchor="${escapeHtml(slug(text))}">${inline(text)}</h${n}>`;
      i++;
      continue;
    }
    if (HR.test(line)) { out += '<hr>'; i++; continue; }
    if (QUOTE.test(line)) {
      const body = [];
      while (i < lines.length && !blank(lines[i]) && (m = QUOTE.exec(lines[i]) || [null, lines[i]])) { body.push(m[1]); i++; }
      out += `<blockquote>${blocks(body, depth + 1)}</blockquote>`;
      continue;
    }
    if ((m = LIST.exec(line)) && !HR.test(line)) {
      const [html, next] = list(lines, i, depth + 1);
      out += html;
      i = next;
      continue;
    }
    if (line.includes('|') && isTableSep(lines[i + 1])) {
      const head = splitRow(line);
      const aligns = splitRow(lines[i + 1]).map((c) => (/^:-+:$/.test(c) ? 'center' : /-:$/.test(c) ? 'right' : /^:-/.test(c) ? 'left' : ''));
      const cell = (tag, c, k) => `<${tag}${aligns[k] ? ` style="text-align:${aligns[k]}"` : ''}>${inline(c)}</${tag}>`;
      let t = `<div class="md-table"><table><thead><tr>${head.map((c, k) => cell('th', c, k)).join('')}</tr></thead><tbody>`;
      i += 2;
      while (i < lines.length && !blank(lines[i]) && lines[i].includes('|')) {
        const row = splitRow(lines[i++]);
        t += `<tr>${head.map((_, k) => cell('td', row[k] || '', k)).join('')}</tr>`;
      }
      out += t + '</tbody></table></div>';
      continue;
    }
    // Paragraph (a setext heading when underlined with === or ---).
    const para = [];
    while (i < lines.length && !blank(lines[i]) && !FENCE.test(lines[i]) && !HEADING.test(lines[i]) && !QUOTE.test(lines[i]) &&
      !(para.length && (LIST.test(lines[i]) || HR.test(lines[i])))) {
      if (para.length && /^ {0,3}(=+|-+)\s*$/.test(lines[i])) break;
      para.push(lines[i++]);
    }
    if (para.length && i < lines.length && /^ {0,3}(=+|-+)\s*$/.test(lines[i])) {
      const n = lines[i].trim()[0] === '=' ? 1 : 2;
      const text = para.join(' ');
      out += `<h${n} data-md-anchor="${escapeHtml(slug(text))}">${inline(text)}</h${n}>`;
      i++;
      continue;
    }
    if (!para.length) { out += `<p>${inline(lines[i++])}</p>`; continue; }
    out += `<p>${inline(para.map((l) => l.replace(/^ +/, '')).join('\n'))}</p>`;
  }
  return out;
}

// A list starting at line i, with nested lists by indentation. Returns [html, next index].
function list(lines, i, depth = 0) {
  const first = LIST.exec(lines[i]);
  const indent = first[1].length;
  const ordered = /\d/.test(first[2]);
  const start = ordered ? parseInt(first[2], 10) : 1;
  let html = ordered ? `<ol${start !== 1 ? ` start="${start}"` : ''}>` : '<ul>';
  while (i < lines.length) {
    const m = LIST.exec(lines[i]);
    if (!m || m[1].length !== indent || /\d/.test(m[2]) !== ordered) break;
    const contentIndent = indent + m[2].length + Math.max(1, Math.min(4, m[3].length || 1));
    const body = [m[4]];
    i++;
    let sawBlank = false;
    while (i < lines.length) {
      const l = lines[i];
      if (!l.trim()) {
        // A blank line ends the item unless the next line is indented under it.
        const nx = lines[i + 1] || '';
        if (nx.trim() && nx.search(/\S/) >= contentIndent) { body.push(''); i++; sawBlank = true; continue; }
        break;
      }
      const lead = l.search(/\S/);
      if (lead < contentIndent && (LIST.test(l) || sawBlank)) break;
      if (lead <= indent && LIST.test(l)) break;
      body.push(lead >= contentIndent ? l.slice(contentIndent) : l.trimStart());
      i++;
    }
    let task = '';
    const tm = /^\[([ xX])\]\s+/.exec(body[0]);
    if (tm) { task = `<input type="checkbox" disabled${tm[1] !== ' ' ? ' checked' : ''}> `; body[0] = body[0].slice(tm[0].length); }
    const nested = body.slice(1).some((l) => l.trim());
    const inner = nested ? blocks(body, depth + 1) : inline(body[0]);
    // A single paragraph inside an item renders tight.
    html += `<li${task ? ' class="task"' : ''}>${task}${inner.replace(/^<p>([\s\S]*?)<\/p>/, '$1')}</li>`;
    while (i < lines.length && !lines[i].trim() && LIST.exec(lines[i + 1] || '')?.[1].length === indent) i++;
  }
  return [html + (ordered ? '</ol>' : '</ul>'), i];
}
