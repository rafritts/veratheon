// File paths in terminal text (SPEC-0011). Pure: runs in the browser and under Node.
//
// A candidate is a relative or absolute path, or one starting with ~, ./ or ../, with an
// optional :line or :line:col after it. To stay cheap and quiet, something without a slash
// counts only when it ends in a common file extension. Whether a candidate exists is decided
// by the server (a batched check), never here.

const URL_RE = /\b[a-z][a-z0-9+.-]*:\/\/[^\s<>"'`)\]]+/gi;
const CH = String.raw`[\p{L}\p{N}_.@+\-]`;
const PATH_RE = new RegExp(String.raw`(?<![\p{L}\p{N}_.\/~@+\-])((?:~|\.{1,2})?\/?(?:${CH}+\/)*${CH}*)(?::(\d{1,7})(?::(\d{1,5}))?)?`, 'gu');

export const EXTENSIONS = new Set(('c cc cpp cxx h hh hpp cs go rs java kt kts scala swift m mm py pyi rb php pl lua r jl dart ex exs erl hs ml clj el vim zig ' +
  'js mjs cjs jsx ts mts cts tsx vue svelte astro css scss sass less html htm xml svg json jsonc json5 yaml yml toml ini cfg conf env properties ' +
  'md markdown mdx rst adoc txt text log csv tsv sql graphql gql proto sh bash zsh fish ps1 bat cmd mk cmake gradle tf hcl nix lock ' +
  'diff patch png jpg jpeg gif webp bmp ico avif heic tif tiff exr hdr pdf ipynb dockerfile makefile ' +
  'blend glb gltf obj fbx stl usd usda usdc mp4 mov webm wav mp3 sqlite db parquet wasm').split(' '));

const BARE_NAMES = new Set(['Makefile', 'Dockerfile', 'README', 'LICENSE', 'CHANGELOG', 'Gemfile', 'Rakefile', 'Procfile', 'Justfile', 'Containerfile']);

function accept(p) {
  if (!/[\p{L}]/u.test(p)) return false;                  // 1/2/2025, ./.., ...
  if (p.includes('//') || p.endsWith('/')) return false;
  if (p.includes('/')) return !/^\/?[\p{L}]$/u.test(p);   // a lone "/a" is too little
  if (BARE_NAMES.has(p)) return true;
  const dot = p.lastIndexOf('.');
  if (dot <= 0 && !(dot === 0 && p.length > 1 && EXTENSIONS.has(p.slice(1).toLowerCase()))) return false;
  return EXTENSIONS.has(p.slice(dot + 1).toLowerCase());
}

// All path candidates in a string: [{ index, length, path, line, col }]. `length` covers the
// :line:col suffix too, so tapping the number opens the same place.
export function findPaths(text) {
  const urls = [];
  for (const m of text.matchAll(URL_RE)) urls.push([m.index, m.index + m[0].length]);
  const out = [];
  for (const m of text.matchAll(PATH_RE)) {
    let p = m[1];
    if (!p) continue;
    let line = m[2] ? Number(m[2]) : null, col = m[3] ? Number(m[3]) : null;
    let len = m[0].length;
    // Sentence punctuation after a path ("see src/app.js.") is not part of it.
    const trail = /\.+$/.exec(p);
    if (trail && !line && p.length > trail[0].length && !/^\.+$/.test(p)) {
      const cut = p.slice(0, -trail[0].length);
      if (cut.includes('/') || accept(cut)) { p = cut; len = p.length; }
    }
    // "src/" names a directory: the slash is enough to count.
    const dirSlash = p.length > 1 && p.endsWith('/') && !p.endsWith('//') && text[m.index + m[0].length] !== '/';
    if (!(dirSlash ? /\p{L}/u.test(p) : accept(p))) continue;
    const start = m.index, end = start + len;
    if (urls.some(([a, b]) => start < b && end > a)) continue;
    if (line === 0) line = null;
    out.push({ index: start, length: len, path: p.length > 1 ? p.replace(/\/$/, '') : p, line, col: line ? col : null });
  }
  return out;
}

// The path in a logical line covering cell (row, col); same shape as live.js's urlAt, so the
// live screen can underline it. `cells` lists the line's characters as { ch, row, col, w }.
export function pathAt(cells, row, col) {
  let s = '';
  const at = [];
  for (const c of cells) { for (let i = 0; i < c.ch.length; i++) at.push(c); s += c.ch; }
  for (const m of findPaths(s)) {
    const span = at.slice(m.index, m.index + m.length);
    if (!span.some((c) => c.row === row && col >= c.col && col < c.col + c.w)) continue;
    const segs = new Map();
    for (const c of span) {
      const g = segs.get(c.row);
      if (!g) segs.set(c.row, [c.col, c.col + c.w]);
      else { g[0] = Math.min(g[0], c.col); g[1] = Math.max(g[1], c.col + c.w); }
    }
    return { path: m.path, line: m.line, col: m.col, segments: [...segs].map(([r, [x0, x1]]) => ({ row: r, x0, x1 })) };
  }
  return null;
}

// The candidate under a character index of a plain string (scrollback rows).
export function pathAtIndex(text, i) {
  return findPaths(text).find((m) => i >= m.index && i < m.index + m.length) || null;
}

// Where a link in a viewed document points (BUG-0027): `~` and `~/…` are the home folder,
// left for the server to resolve as it does for paths in the terminal; `/…` is absolute;
// anything else is relative to the document's own folder.
export function docLinkPath(docPath, link) {
  if (link === '~' || link.startsWith('~/') || link.startsWith('/')) return link;
  const i = docPath.lastIndexOf('/');
  return (i < 0 ? '' : docPath.slice(0, i + 1)) + link;
}
