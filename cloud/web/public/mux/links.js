// Links behind words (OSC 8). A program can print "open it here" with an address behind it,
// which xterm keeps as a link id on each cell and the address in its link service. This
// module decides what such an address may do and how it is shown. The parts below the line
// are pure and run under Node; the two accessors at the end reach into xterm's internals.
//
// Only http and https open in a new tab. A file:// address on this machine (no host, or
// "localhost") opens in the files panel like a file name written in the text, with its line
// number if it gives one; one naming another machine does nothing. Every other scheme
// (javascript:, data:, custom ones) does nothing.

const MAX_URI = 4096; // longer is not an address anyone means

// What an address may do: { kind: 'web', url } | { kind: 'file', path, line, col } | null.
export function classifyLink(uri) {
  if (typeof uri !== 'string' || !uri || uri.length > MAX_URI) return null;
  // Control characters and spaces have no place in an address; a URL parser would quietly
  // drop some of them, so the address would not be what it seems.
  if (/[\p{Cc}\p{Cf}\s]/u.test(uri)) return null;
  let u;
  try { u = new URL(uri); } catch { return null; }
  if (u.protocol === 'http:' || u.protocol === 'https:') return u.hostname ? { kind: 'web', url: u.href } : null;
  if (u.protocol !== 'file:') return null;
  const host = u.hostname.toLowerCase();
  if (host && host !== 'localhost') return null;
  let path;
  try { path = decodeURIComponent(u.pathname); } catch { return null; }
  if (!path.startsWith('/') || /[\0\p{Cc}]/u.test(path)) return null;
  let line = null, col = null;
  // A line in the fragment (#L12, #L12C3, #12) or after the name (:12, :12:3).
  const frag = /^#L?(\d{1,7})(?:[C:](\d{1,5}))?$/i.exec(u.hash);
  const tail = /:(\d{1,7})(?::(\d{1,5}))?$/.exec(path);
  if (frag) { line = +frag[1]; col = frag[2] ? +frag[2] : null; }
  else if (tail) { line = +tail[1]; col = tail[2] ? +tail[2] : null; path = path.slice(0, tail.index); }
  if (path.length > 1) path = path.replace(/\/+$/, '');
  if (!line) { line = null; col = null; }
  return { kind: 'file', path, line, col };
}

// An address as text to show: control, format (bidirectional overrides, zero-width) and
// line-breaking characters dropped, at most `max` characters. Set as textContent only.
export function displayAddress(uri, max = 160) {
  const s = String(uri ?? '').replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, '');
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

// What a link shows in its label: the address as the browser would go to it (host name in
// its punycode form, no user name or password in front of it), or for a file the path and line.
export function linkLabel(target, uri) {
  if (target?.kind === 'file') return displayAddress(target.line ? `${target.path}:${target.line}` : target.path);
  if (target?.kind === 'web') {
    try { const u = new URL(target.url); u.username = ''; u.password = ''; return displayAddress(u.href); } catch {}
  }
  return displayAddress(uri);
}

const siteOf = (host) => host.toLowerCase().replace(/^www\./, '').replace(/\.$/, '');

// Dotted names that are file names, not hosts: app.js, notes.md.
const FILE_TLD = /^(js|mjs|cjs|ts|tsx|jsx|md|py|rb|go|rs|sh|json|yaml|yml|toml|txt|css|html|log|lock|c|h|java|kt|swift|png|jpg|gif|svg|pdf|zip|gz|tar|xml|csv|sql|ini|conf|cfg|env|bak|tmp)$/i;

// The site one word names, if it reads as an address: "https://a.example/x", "www.a.example",
// "a.example/path". With a user name in front ("https://bank.example@evil.example"), both
// what it shows (bank.example) and where it goes (evil.example). [] for anything else.
function tokenSites(tok) {
  const w = tok.replace(/^[\s"'`([{<«‹“‘]+|[\s"'`)\]}>»›”’.,;:!?]+$/gu, '');
  if (!w) return [];
  const schemed = /^[a-z][a-z0-9+.-]*:\/\//i.test(w);
  if (/^[a-z][a-z0-9+.-]*:/i.test(w) && !schemed) return [];
  const m = /^(?:[a-z][a-z0-9+.-]*:\/\/)?(?:([^\/\s?#@]*)@)?([^\/\s?#:@]+(?:\.[^\/\s?#:@]+)+)(?::\d+)?(?:[\/?#].*)?$/i.exec(w);
  if (!m) return [];
  const host = m[2];
  const tld = host.split('.').pop();
  // Without a scheme, a dotted word is a host only if its last part reads like a top-level
  // domain, so file names (app.js) and version numbers (1.2.3) don't count.
  if (!schemed && (!/^[\p{L}]{2,24}$/u.test(tld) && !/^xn--[a-z0-9-]+$/i.test(tld) || FILE_TLD.test(tld))) return [];
  const out = [];
  try { out.push(siteOf(new URL(`http://${host}`).hostname)); } catch { return []; }
  // A user name that itself reads like a host is what a reader takes for the site.
  if (m[1] && /\.[\p{L}]{2,}/u.test(m[1])) {
    try { out.push(siteOf(new URL(`http://${m[1].split(':')[0]}`).hostname)); } catch {}
  }
  return out;
}

// Every site some words name: each word that reads as an address, wherever it stands among
// other words or punctuation ("see https://bank.example."). [] for ordinary words.
export function wordsSites(words) {
  const w = String(words ?? '').replace(/[\p{Cf}]/gu, '');
  return [...new Set(w.split(/\s+/).flatMap(tokenSites))];
}

// The first site some words name, or null.
export function wordsSite(words) {
  return wordsSites(words)[0] || null;
}

// Whether a link should be called out before it opens: { shown, real } (hostnames for saying
// so), else null. `parts` are the words of the occurrence that was used, and each piece of it
// as drawn (rows of a wrapped link, runs of one colour): if the whole or any piece on its own
// reads as an address on another site than the link's, it is called out. So is any address
// with a user name or password in front of its host, which only serves to look like another.
export function siteMismatch(parts, url) {
  let u;
  try { u = new URL(url); } catch { return null; }
  const real = siteOf(u.hostname);
  if (u.username || u.password) return { shown: displayAddress(decodeURIComponentSafe(u.username), 60) || 'another name', real };
  const list = Array.isArray(parts) ? parts : [parts];
  for (const p of list) {
    for (const shown of wordsSites(p)) if (shown !== real) return { shown, real };
  }
  return null;
}

function decodeURIComponentSafe(s) {
  try { return decodeURIComponent(s); } catch { return s; }
}

// ---------------------------------------------------------------- xterm internals
// xterm keeps OSC 8 links as a number on each cell (its extended attributes) and the address
// in an internal link service, neither of which its public API offers. Both are read here
// and nowhere else; an xterm upgrade that moves them makes links behind words inert (the
// words stay as plain text) rather than breaking anything.

// The OSC 8 link id of a buffer cell (from line.getCell), or 0.
export function cellLinkId(cell) {
  try { return (cell?.hasExtendedAttrs?.() && cell.extended?.urlId) || 0; } catch { return 0; }
}

// The address behind link id `id`, or null once xterm has let it go.
export function linkUri(term, id) {
  if (!id) return null;
  try {
    const uri = term?._core?._oscLinkService?.getLinkData?.(id)?.uri;
    return typeof uri === 'string' ? uri : null;
  } catch { return null; }
}
