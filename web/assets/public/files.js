// Files panel: browse the session's directory, see what git says changed, view
// a file (code highlighted, Markdown rendered, images shown) and make basic edits.
//
// A session here is the app's session key (host and id); sessionUrl(key) gives
// the address of its API on its own host, so a peer's files come straight from that peer.
//
// A side panel beside the terminal on a wide screen, a sheet over it on a phone. Everything
// goes through /api/sessions/<id>/files/*, so a path means the same as it would typed in that
// session. Saves carry the version that was read; the server refuses a save if the file has
// changed since, and the panel then shows what changed and asks what to keep. While a file is
// open and not being edited, it follows changes on disk (polled while the page is visible).

import { renderMarkdown, escapeHtml } from './markdown.js';
import { diffLines, hunks } from './linediff.js';
import { docLinkPath } from './paths.js';
import { scanScreenPaths } from './wrap-links.js';
import { createSheet } from './sheets.js';
import { ask } from './ask.js';
import { narrowMq, store, toastIn } from './ui.js';
import { icon } from './icon.js';
import { segmented, segmentedRect } from './press.js';
import { duration } from './motion.js';
import { panelSlide, folderMotion, pager, saveProgress, bannerIn } from './files-motion.js';
import { KeyedList, crossfade, tick, enter, leave } from './flip.js';

const POLL_FILE_MS = 2000;
const POLL_CHANGES_MS = 5000;
const HIGHLIGHT_MAX = 400 * 1024;      // larger files are shown without colours
const UPLOAD_MAX = 50 * 1024 * 1024;   // matches server MaxUploadBytes
const LINE_H = 20;                     // px, code view line height (matches the CSS)
const CHECK_TTL_FOUND = 120_000;
const CHECK_TTL_MISSING = 15_000;
// A "Loading…" row or note shows only when a read takes longer than this, so a quick read
// never flashes one (a wait, not a motion: the same at every stop of the Motion setting).
const LOADING_SHOW_MS = 150;
// How long the tick on Save shows before the editor gives way to the view (feedback timing).
const SAVED_HOLD_MS = 450;

const PROSE = new Set(['md', 'markdown', 'mdx', 'txt', 'text', 'rst', 'adoc', 'org', '']);
const MARKDOWN = new Set(['md', 'markdown', 'mdx']);
const LANG = Object.assign(Object.create(null), {
  js: 'javascript', mjs: 'javascript', cjs: 'javascript', jsx: 'javascript', ts: 'typescript', mts: 'typescript', cts: 'typescript', tsx: 'typescript',
  json: 'json', jsonc: 'json', json5: 'json', ipynb: 'json', py: 'python', pyi: 'python', sh: 'bash', bash: 'bash', zsh: 'bash', fish: 'bash',
  go: 'go', rs: 'rust', c: 'c', h: 'c', cc: 'cpp', cpp: 'cpp', cxx: 'cpp', hh: 'cpp', hpp: 'cpp', java: 'java', kt: 'kotlin', kts: 'kotlin',
  swift: 'swift', rb: 'ruby', php: 'php', css: 'css', scss: 'scss', less: 'less', html: 'xml', htm: 'xml', xml: 'xml', svg: 'xml', vue: 'xml',
  svelte: 'xml', plist: 'xml', yaml: 'yaml', yml: 'yaml', toml: 'ini', ini: 'ini', cfg: 'ini', conf: 'ini', properties: 'properties',
  sql: 'sql', md: 'markdown', markdown: 'markdown', mdx: 'markdown', diff: 'diff', patch: 'diff', lua: 'lua', pl: 'perl', r: 'r',
  dart: 'dart', ex: 'elixir', exs: 'elixir', erl: 'erlang', hs: 'haskell', ml: 'ocaml', clj: 'clojure', el: 'lisp', vim: 'vim',
  cs: 'csharp', m: 'objectivec', mm: 'objectivec', scala: 'scala', jl: 'julia', graphql: 'graphql', gql: 'graphql', proto: 'protobuf',
  nix: 'nix', ps1: 'powershell', bat: 'dos', cmd: 'dos', cmake: 'cmake', gradle: 'gradle', mk: 'makefile', dockerfile: 'dockerfile',
});
const LANG_VALUES = new Set(Object.values(LANG));
const NAMES = Object.assign(Object.create(null), { makefile: 'makefile', gnumakefile: 'makefile', dockerfile: 'dockerfile', containerfile: 'dockerfile', 'cmakelists.txt': 'cmake', gemfile: 'ruby', rakefile: 'ruby', '.bashrc': 'bash', '.zshrc': 'bash', '.profile': 'bash' });

const extOf = (name) => { const n = name.toLowerCase(); const i = n.lastIndexOf('.'); return i > 0 ? n.slice(i + 1) : ''; };
const langFor = (name) => NAMES[name.toLowerCase()] || LANG[extOf(name)] || null;
const enc = encodeURIComponent;
const fmtSize = (n) => (n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB` : `${(n / 1048576).toFixed(1)} MB`);
const splitPath = (p) => { const i = p.lastIndexOf('/'); return i < 0 ? ['', p] : [p.slice(0, i + 1), p.slice(i + 1)]; };

// ---------------------------------------------------------------- syntax highlighting

const hljsUrl = (rel) => new URL(`./vendor/hljs/${rel}`, import.meta.url).href;
let hljsP = null;
const langP = new Map();
async function highlighter(lang) {
  if (!lang) return null;
  if (!hljsP) {
    hljsP = import(hljsUrl('core.js')).then((m) => m.default).catch((err) => { hljsP = null; throw err; });
  }
  const hljs = await hljsP;
  if (!langP.has(lang)) {
    const p = import(hljsUrl(`lang/${lang}.js`))
      .then((m) => { hljs.registerLanguage(lang, m.default); })
      .catch((err) => { langP.delete(lang); throw err; });
    langP.set(lang, p);
  }
  await langP.get(lang);
  return hljs;
}
// hljs escapes the source itself and only adds <span class="hljs-…"> around it.
async function highlight(text, lang) {
  try {
    const hljs = await highlighter(lang);
    return hljs ? hljs.highlight(text, { language: lang, ignoreIllegals: true }).value : null;
  } catch { return null; }
}

function h(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === 'class') e.className = v;
    else if (k === 'html') e.innerHTML = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) e.append(c);
  return e;
}
const btn = (label, onclick, cls = 'fbtn', attrs = {}) => h('button', { type: 'button', class: cls, onclick, ...attrs }, label);
// An icon-only button: icon.js draws the icon (by meaning), the label names it.
const iconBtn = (meaning, size, label, onclick, cls = '') => h('button', { type: 'button', class: `ficon ${cls}`, 'aria-label': label, title: label, onclick }, icon(meaning, { size }));

// ---------------------------------------------------------------- the panel

//   followers()   (wide screens) the elements that ride the terminal's right edge while the
//                 panel slides in and out beside it
//   onRoomChange  the terminal's room changed: it is resized now, once (opening, when the panel
//                 has settled; closing, as it starts; after dragging the panel's edge)
//   side()        'right', or 'left' with the sessions at the right (places.js): the side of
//                 the terminal it sits on, slides from and is dragged by the inner edge of
export function createFilesPanel({ host, sessionUrl, sessionHeaders = () => ({}), sessionPath = () => '', toast: appToast = () => {}, onOpenChange = () => {}, followers = () => [], onRoomChange = () => {}, side = () => 'right' }) {
  const root = h('section', { id: 'files', class: 'files', 'aria-label': 'Files', tabindex: '-1', hidden: true });
  const resize = h('div', { class: 'files-resize', 'aria-hidden': 'true' });
  const bar = h('header', { class: 'files-bar' });
  const tools = h('div', { class: 'files-tools' });
  const body = h('div', { class: 'files-body' });
  const note = h('div', { class: 'ftoast', role: 'status', hidden: true });
  const grab = h('div', { class: 'files-grab', 'aria-hidden': 'true' });
  const uploadInput = h('input', { type: 'file', multiple: true, hidden: true, 'aria-hidden': 'true', tabindex: '-1' });
  let uploadDir = '';
  uploadInput.addEventListener('change', async () => {
    const list = [...(uploadInput.files || [])];
    const dir = uploadDir;
    uploadInput.value = '';
    if (!list.length || !dir) return;
    await uploadFiles(dir, list);
  });
  root.append(resize, grab, bar, tools, body, note, uploadInput);
  // On a phone the panel is a sheet over the app, with a scrim behind it: it rises from the
  // bottom, drops back out faster, and can be dragged down by its bar (never by its body,
  // which scrolls and selects). Beside the terminal on a wide screen it has no motion of its
  // own here (sheets.js form 'none').
  const scrim = h('div', { class: 'files-scrim', hidden: true });
  host.append(scrim, root);
  let imgBlobUrl = null;
  const clearImgBlob = () => {
    if (imgBlobUrl) { URL.revokeObjectURL(imgBlobUrl); imgBlobUrl = null; }
  };
  const sheet = createSheet({
    wrap: root,
    sheet: root,
    scrim,
    form: () => (narrowMq.matches ? 'bottom' : 'none'),
    dragFrom: [grab, bar],
    noDrag: 'input, textarea',
    handle: grab,
    requestClose: () => close(),
    onHidden: () => { clearImgBlob(); body.textContent = ''; },
  });
  scrim.addEventListener('click', () => close());

  // Beside the terminal on a wide screen it slides in from the right, the terminal resized
  // once (files-motion.js). Each time it opens, one of the two moves it: the sheet on a phone,
  // the slide on a wide screen; a phone turned wide while it is open keeps it in place.
  const slide = panelSlide({ root, followers, onRoomChange, side, wide: () => !narrowMq.matches, onHidden: () => { clearImgBlob(); body.textContent = ''; } });
  let mover = null;
  narrowMq.addEventListener?.('change', () => {
    slide.settle();
    // Open beside the terminal and now on a phone: the sheet has it from here.
    if (mover === slide && slide.open && narrowMq.matches) { mover = sheet; sheet.show(); }
  });
  const pages = pager({ root, parts: () => [tools, body] });
  // Cross-fade the body's content (or the tools') unless a page is sliding, which moves it anyway.
  // The old content itself fades out over the new (flip.js), keeping its scroll position.
  const swapIn = (box, change, { animate = true, ...opts } = {}) =>
    crossfade(box, change, animate && !pages.moving && isOpen(), { move: true, ghost: 'files-xfade', ...opts });
  // A small part of the panel (the title, a status letter) cross-fades from how it looked.
  const fadeOver = (el, change, opts) => crossfade(el, change, isOpen() && !pages.moving, opts);

  // Messages show in the panel while it is open (on a phone it covers the app's own).
  function toast(text, ms = 3000) {
    if (!isOpen()) return appToast(text, ms);
    toastIn(note, text, ms);
  }

  const st = {
    sid: null,
    view: 'browse',        // browse | changes | file
    tree: null,            // { root, cwd, entries, open: Map(path -> entries | 'loading' | Error) }
    changes: null,         // last /changes reply
    file: null,            // { path, data, mode, line, col, ... }
    timer: 0,
    gen: 0,
  };

  const filesUrl = (sid, op, q = '') => `${sessionUrl(sid)}/files/${op}${q}`;
  const api = (op, q = '') => filesUrl(st.sid, op, q);
  async function getJSON(url, sid = st.sid) {
    const headers = sessionHeaders(sid);
    const init = { cache: 'no-store', credentials: 'omit' };
    if (headers && Object.keys(headers).length) init.headers = headers;
    const r = await fetch(url, init);
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw Object.assign(new Error(d.error || `HTTP ${r.status}`), { status: r.status, data: d });
    return d;
  }
  async function postJSON(url, payload, sid = st.sid) {
    const headers = { 'Content-Type': 'application/json', ...sessionHeaders(sid) };
    const r = await fetch(url, { method: 'POST', credentials: 'omit', headers, body: JSON.stringify(payload) });
    const d = await r.json().catch(() => ({}));
    return { ok: r.ok, status: r.status, data: d };
  }

  // ---------------------------------------------------------------- open / close

  const isOpen = () => !!mover?.open;
  const dirty = () => !!st.file?.conflict || (st.file?.mode === 'edit' && !!st.file.ta && st.file.ta.value !== st.file.data.text);
  // Leaving a file with unsaved edits asks first, in Veratheon's own dialog (ask.js). The
  // answer comes later, so the leave is refused now and `retry` does it again once the owner
  // has said Discard. Returns whether it may go ahead now.
  let discarding = false;
  function confirmLeave(retry) {
    if (discarding || !dirty()) return true;
    askDiscard(() => {
      discarding = true;
      try { retry?.(); } finally { discarding = false; }
    });
    return false;
  }
  function askDiscard(then) {
    const f = st.file;
    ask({
      title: 'Discard your changes?',
      text: `Your changes to ${f.data.name} have not been saved.`,
      ok: 'Discard',
      danger: true,
    }).then((yes) => { if (yes && st.file === f) then(); });
  }

  function show(sid) {
    if (sid !== st.sid) { st.sid = sid; st.tree = null; st.changes = null; }
    if (!isOpen()) {
      mover = narrowMq.matches ? sheet : slide;
      mover.show();
      document.activeElement?.blur?.(); // a phone keyboard goes away
      onOpenChange(true);
    }
  }

  function close() {
    if (!confirmLeave(close)) return false;
    stopPoll();
    st.file = null;
    st.view = st.view === 'file' ? (st.lastList || 'browse') : st.view;
    pages.finish();
    mover?.hide();      // its content goes once it is out of sight
    onOpenChange(false);
    return true;
  }

  // Open the panel for a session: its file browser, or a file in it.
  async function open(sid, target) {
    if (isOpen() && st.view === 'file' && !confirmLeave(() => open(sid, target))) return;
    const was = isOpen() && !slide.moving && st.sid === sid;
    show(sid);
    if (target?.path) return openFile(target.path, target);
    if (target?.tab) st.view = target.tab;
    if (st.view === 'file') st.view = st.lastList || 'browse';
    if (target?.root) st.tree = null;
    renderList({ how: was ? 'fade' : 'none', root: target?.root });
  }

  function toggle(sid) { if (isOpen() && st.sid === sid) close(); else open(sid); }

  // The app switched sessions: follow it unless a file is being edited.
  function sessionChanged(sid) {
    if (!isOpen() || sid === st.sid) return;
    if (st.file?.mode === 'edit') return;
    if (!sid) { close(); return; }
    stopPoll();
    st.file = null;
    st.sid = sid; st.tree = null; st.changes = null;
    if (st.view === 'file') st.view = st.lastList || 'browse';
    renderList();
  }

  // ---------------------------------------------------------------- polling

  function stopPoll() { clearTimeout(st.timer); st.timer = 0; }
  function poll(fn, ms) {
    stopPoll();
    const gen = st.gen;
    const tick = async () => {
      if (gen !== st.gen || !isOpen()) return;
      if (document.visibilityState === 'visible') { try { await fn(); } catch {} }
      if (gen === st.gen && isOpen()) st.timer = setTimeout(tick, ms);
    };
    st.timer = setTimeout(tick, ms);
  }
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible' || !isOpen()) return;
    if (st.view === 'file' && st.file) checkDisk();
    else if (st.view === 'changes') loadChanges(true);
  });

  // ---------------------------------------------------------------- header

  // The bar keeps its buttons; the title cross-fades when it changes (drifting a little the way
  // the page goes), and the back button fades in and out with the file view.
  const backBtn = iconBtn('back', 18, 'Back to files', () => goBack(), 'files-back');
  backBtn.hidden = true;
  const titleBox = h('div', { class: 'files-title list' });
  bar.append(backBtn, titleBox, iconBtn('close', 18, 'Close files', () => close(), 'files-close'));
  let barName = null;
  function setBar({ back, title, sub, subTitle, dir = 0 }) {
    const animate = isOpen() && !slide.moving && barName != null && !!root.offsetParent;
    const fill = () => {
      titleBox.className = 'files-title' + (back ? '' : ' list');
      titleBox.textContent = '';
      titleBox.append(h('span', { class: 'files-name' }, title));
      if (sub) titleBox.append(h('span', { class: 'files-sub', title: subTitle || sub }, h('bdi', {}, sub)));
    };
    const name = `${back ? 1 : 0}\n${title}`;
    if (animate && name !== barName) fadeOver(titleBox, fill, { dx: 10 * dir }); else fill();
    barName = name;
    if (!!back === !backBtn.hidden) return;
    if (back) { backBtn.hidden = false; enter(backBtn, animate); }
    else if (animate) fadeOver(backBtn, () => { backBtn.hidden = true; });
    else backBtn.hidden = true;
  }

  // Browse and Changes. The control is drawn again whenever the count changes; its highlight
  // slides on from the one it replaces, and the count ticks up or down (fading in when it
  // appears, out when it goes).
  let shownCount = null;
  function listTabs() {
    const was = segmentedRect(tools); // the highlight slides on from the control this replaces
    const had = !!tools.querySelector('.fseg');
    tools.textContent = '';
    tools.hidden = false;
    const n = st.changes?.files?.length || 0;
    const prev = had && shownCount != null ? shownCount : n;
    const count = n || prev ? h('span', { class: 'fcount' }) : null;
    if (count) tick(count, String(prev || n), false);
    const seg = h('div', { class: 'fseg', role: 'tablist' },
      btn('Browse', () => { if (st.view !== 'browse') { st.view = 'browse'; renderList(); } }, 'fseg-b' + (st.view === 'browse' ? ' on' : ''), { role: 'tab', 'aria-selected': String(st.view === 'browse') }),
      btn(h('span', {}, 'Changes', count), () => { if (st.view !== 'changes') { st.view = 'changes'; renderList(); } }, 'fseg-b' + (st.view === 'changes' ? ' on' : ''), { role: 'tab', 'aria-selected': String(st.view === 'changes') }));
    tools.append(seg);
    segmented(seg, { from: was });
    shownCount = n;
    if (!count || prev === n) return;
    if (prev && n) { tick(count, String(n), isOpen()); return; }
    if (n) { enter(count, isOpen()); return; }
    // Gone: it fades out, then leaves the button.
    count.setAttribute('aria-hidden', 'true');
    leave(count, isOpen());
  }

  // ---------------------------------------------------------------- lists

  // how: 'fade' (cross-fade from what is there), 'back' (slide back from a file), 'none'.
  // root: a folder to show as the tree's root.
  function renderList({ how = 'fade', scroll = 0, root: rootPath = null } = {}) {
    const go = how === 'back' ? pages.begin('push', -1) : null;
    const draw = () => {
      st.gen++;
      stopPoll();
      st.file = null;
      st.lastList = st.view;
      setBar({ title: 'Files', dir: how === 'back' ? -1 : 0 });
      listTabs();
      body.textContent = '';
      body.scrollTop = 0;
      if (st.view === 'changes') renderChanges(); else renderBrowse(rootPath);
      if (scroll) body.scrollTop = scroll;
    };
    if (how === 'fade') swapIn(body, draw); else draw();
    go?.();
  }

  // "Loading…" in the body, only if the wait is long enough to see.
  function loadingSoon(gen, box = body) {
    const t = setTimeout(() => {
      if (gen !== st.gen || box.childNodes.length) return;
      const n = h('p', { class: 'fnote' }, 'Loading…');
      box.append(n);
      enter(n);
    }, LOADING_SHOW_MS);
    return () => clearTimeout(t);
  }
  // The body's content replaced, cross-fading from what was there.
  const replaceBody = (...nodes) => swapIn(body, () => { body.textContent = ''; body.append(...nodes.filter(Boolean)); });

  // ----- browse: a lazy tree, one directory per request

  async function loadDir(path) {
    const q = path ? `?path=${enc(path)}` : '';
    return getJSON(api('list', q));
  }
  const treeOf = (d, open) => ({ root: d.path, display: d.display, parent: d.parent, cwd: d.cwd, cwdDisplay: d.cwdDisplay, entries: d.entries, truncated: d.truncated, open });

  async function renderBrowse(rootPath) {
    const gen = st.gen;
    if (st.tree && !rootPath) { drawTree(); return; }
    const done = loadingSoon(gen);
    let d;
    try {
      d = await loadDir(rootPath || st.tree?.root || '');
    } catch (e) {
      done();
      if (gen !== st.gen) return;
      replaceBody(h('p', { class: 'fnote' }, `Could not list the folder: ${e.message}`));
      return;
    }
    done();
    if (gen !== st.gen) return;
    st.tree = treeOf(d, st.tree && !rootPath ? st.tree.open : new Map());
    if (body.childNodes.length) swapIn(body, () => { body.textContent = ''; drawTree(); });
    else enter(drawTree(), isOpen());
  }

  // The tree from st.tree, into the body.
  let fm = null; // folders opening and closing in this tree (files-motion.js)
  function drawTree() {
    const t = st.tree;
    const wrap = h('div', { class: 'ftree' });
    const head = h('div', { class: 'ftree-head' },
      h('span', { class: 'ftree-path', title: t.display }, h('bdi', {}, t.display)),
      t.parent ? iconBtn('folder-up', 16, 'Up one folder', () => reroot(t.parent)) : null,
      t.root !== t.cwd ? iconBtn('session-folder', 16, "Back to the session's folder", () => reroot(t.cwd)) : null,
      btn('Upload', () => pickUpload(t.root), 'fbtn ftree-upload', { title: 'Upload files to this folder' }),
      iconBtn('refresh', 16, 'Refresh', () => refreshTree(), 'ftree-refresh'));
    wrap.append(head);
    const list = h('ul', { class: 'ftree-list', role: 'tree' });
    wrap.append(list);
    drawEntries(list, t.root, t.entries, 0);
    if (t.truncated) wrap.append(h('p', { class: 'fnote' }, 'Only the first 3000 entries are shown.'));
    body.append(wrap);
    fm = folderMotion({ tree: wrap, scroller: body });
    return wrap;
  }

  async function downloadFile(path, name) {
    const sid = st.sid;
    if (!sid || !path) return;
    try {
      const hdrs = sessionHeaders(sid);
      const init = { cache: 'no-store', credentials: 'omit' };
      if (hdrs && Object.keys(hdrs).length) init.headers = hdrs;
      const r = await fetch(filesUrl(sid, 'download', `?path=${enc(path)}`), init);
      if (!r.ok) {
        const err = await r.json().catch(() => ({}));
        throw new Error(err.error || `HTTP ${r.status}`);
      }
      const blob = await r.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = name || splitPath(path)[1] || 'download';
      a.rel = 'noopener';
      document.body.append(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch (e) {
      toast(`Could not download: ${e.message}`);
    }
  }

  function pickUpload(dir) {
    uploadDir = dir;
    uploadInput.value = '';
    uploadInput.click();
  }

  async function uploadFiles(dir, files) {
    const sid = st.sid;
    if (!sid) return;
    let uploaded = 0;
    for (const file of files) {
      if (file.size > UPLOAD_MAX) {
        toast(`Could not upload ${file.name}: exceeds ${fmtSize(UPLOAD_MAX)} limit`);
        continue;
      }
      const send = async (overwrite) => {
        const q = `?dir=${enc(dir)}&name=${enc(file.name)}${overwrite ? '&overwrite=1' : ''}`;
        const headers = { 'Content-Type': 'application/octet-stream', ...sessionHeaders(sid) };
        const r = await fetch(filesUrl(sid, 'upload', q), { method: 'POST', credentials: 'omit', headers, body: file });
        const d = await r.json().catch(() => ({}));
        return { ok: r.ok, status: r.status, data: d };
      };
      try {
        let res = await send(false);
        if (res.status === 409 && res.data?.exists) {
          let confirmed = false;
          await ask({
            title: 'Overwrite file?',
            text: `${file.name} already exists in this folder.`,
            ok: 'Overwrite',
            cancel: 'Skip',
            danger: true,
            run: () => { confirmed = true; },
          });
          if (!confirmed) continue;
          res = await send(true);
        }
        if (!res.ok) {
          toast(`Could not upload ${file.name}: ${res.data?.error || `HTTP ${res.status}`}`);
          continue;
        }
        uploaded++;
      } catch (e) {
        toast(`Could not upload ${file.name}: ${e.message}`);
      }
    }
    if (uploaded > 0) {
      toast(uploaded === 1 ? `Uploaded ${files.length === 1 ? files[0].name : '1 file'}` : `Uploaded ${uploaded} files`);
      if (st.view === 'browse') refreshTree();
    }
  }

  // Up, home, or a folder shown as the root: read it, then cross-fade to it.
  async function reroot(path) {
    const gen = ++st.gen;
    let d;
    try { d = await loadDir(path); } catch (e) { if (gen === st.gen) toast(`Could not list the folder: ${e.message}`); return; }
    if (gen !== st.gen || st.view !== 'browse') return;
    st.tree = treeOf(d, new Map());
    swapIn(body, () => { body.textContent = ''; drawTree(); body.scrollTop = 0; });
  }

  // Read again, in place (flip.js's KeyedList, as in the session list): rows that are still
  // there stay put, new ones grow in, gone ones fade out with their open children, and the rows
  // between move to their new places. Open folders are read again too and updated the same way.
  async function refreshTree() {
    const t = st.tree;
    if (!t) return renderList();
    const gen = ++st.gen;
    let d;
    const open = new Map();
    try { d = await loadDir(t.root); } catch (e) { if (gen === st.gen) toast(`Could not list the folder: ${e.message}`); return; }
    await Promise.all([...t.open.keys()].map(async (p) => {
      try { open.set(p, (await loadDir(p)).entries); } catch (e) { if (e.status !== 404) open.set(p, t.open.get(p)); }
    }));
    if (gen !== st.gen || st.view !== 'browse') return;
    st.tree = treeOf(d, open);
    const wrap = body.querySelector(':scope > .ftree');
    const list = wrap?.querySelector(':scope > .ftree-list');
    if (!list || !fm) { swapIn(body, () => { body.textContent = ''; drawTree(); }); return; }
    fm.finishAll();
    for (const sub of wrap.querySelectorAll('.fsub')) fillRest(sub, true);
    updateEntries(list, t.root, d.entries, 0);
    const note = wrap.querySelector(':scope > .fnote');
    if (d.truncated && !note) { const n = h('p', { class: 'fnote' }, 'Only the first 3000 entries are shown.'); wrap.append(n); enter(n); }
    else if (!d.truncated && note) leave(note);
  }

  // A list of the tree as keyed entries: each row's key is its type and path, so a file that
  // becomes a folder is a new row.
  const entryKey = (dir, e) => `${e.type}:${dir.replace(/\/$/, '')}/${e.name}`;
  function treeEntries(dir, entries) {
    if (entries === 'loading') return [{ key: 'note', model: { note: 'Loading…' } }];
    if (entries instanceof Error) return [{ key: 'note', model: { note: entries.message } }];
    const out = entries.map((e) => ({ key: entryKey(dir, e), model: { name: e.name, type: e.type, heavy: !!e.heavy, link: !!e.link, size: e.size ?? null } }));
    if (!out.length) out.push({ key: 'note', model: { note: 'Empty folder' } });
    return out;
  }
  function updateEntries(ul, dir, entries, depth) {
    const kl = new KeyedList(ul, { animate: () => isOpen() && !pages.moving, companion: (el) => el._sub || null, viewport: body });
    const drawn = [];
    for (const li of ul.children) {
      if (li.classList.contains('fsub')) { if (drawn.length) drawn.at(-1).el._sub = li; continue; }
      if (li._model) drawn.push({ key: li._key, el: li, model: li._model });
    }
    kl.adopt(drawn);
    const next = treeEntries(dir, entries);
    kl.update(next, {
      create: (model, key) => treeRow(dir, model, key, depth),
      patch: (el, prev, model, animate) => {
        el._model = model;
        if (!prev) return; // just made, from this model
        if (model.note) { crossfade(el, () => { el.textContent = model.note; }, animate); return; }
        const size = el.querySelector('.fsize');
        if (prev && prev.name === model.name && prev.link === model.link && size) {
          el.classList.toggle('heavy', model.heavy);
          if (prev.size !== model.size) crossfade(size, () => { size.textContent = fmtSize(model.size); }, animate);
          return;
        }
        el.firstChild.replaceWith(treeRow(dir, model, el._key, depth).firstChild);
      },
    });
    // Open folders that stay: their children, in place.
    for (const { key, model } of next) {
      const row = kl.el(key);
      if (model.type !== 'dir' || !row?._sub?.isConnected) continue;
      const full = key.slice(4);
      const kids = st.tree.open.get(full);
      if (Array.isArray(kids) || kids instanceof Error) updateEntries(row._sub.firstElementChild, full, kids, depth + 1);
    }
  }

  // A row of the tree (or the note in place of a folder's children).
  function treeRow(dir, model, key, depth) {
    if (model.note) {
      const li = h('li', { class: 'frow empty', style: `--depth:${depth}` }, model.note);
      return Object.assign(li, { _model: model, _key: key });
    }
    const e = model;
    const full = dir.replace(/\/$/, '') + '/' + e.name;
    const isDir = e.type === 'dir';
    const opened = isDir && st.tree.open.has(full);
    const row = h('li', { class: `frow ${e.type}${e.heavy ? ' heavy' : ''}${opened ? ' open' : ''}`, style: `--depth:${depth}`, role: 'treeitem', 'aria-expanded': isDir ? String(opened) : null, 'data-path': key },
      h('button', { type: 'button', class: 'frow-btn', title: e.name },
        h('span', { class: 'fchev' }, isDir ? icon('disclosure', { size: 12 }) : null),
        h('span', { class: 'fico' }, isDir ? icon('folder', { size: 16 }) : icon('file', { size: 16 })),
        h('span', { class: 'fname' }, e.name),
        e.link ? h('span', { class: 'flink', title: 'Symbolic link' }, e.type === 'broken' ? '↛' : '→') : null,
        e.type === 'file' ? h('span', { class: 'fsize' }, fmtSize(e.size)) : null));
    row.firstChild.addEventListener('click', (ev) => {
      if (isDir) toggleDir(full, ev.currentTarget.parentElement, depth);
      else if (e.type === 'file') openFile(full);
      else toast(e.type === 'broken' ? 'That link points nowhere.' : 'Only regular files can be opened.');
    });
    return Object.assign(row, { _model: model, _key: key });
  }

  function drawEntries(list, dir, entries, depth) {
    for (const { key, model } of treeEntries(dir, entries)) {
      const row = treeRow(dir, model, key, depth);
      list.append(row);
      if (model.type === 'dir' && st.tree.open.has(key.slice(4))) list.append(subList(key.slice(4), st.tree.open.get(key.slice(4)), depth + 1));
    }
  }
  // A folder's children. With `rowH` (a folder just opened), a long list draws only what can be
  // seen at first, with the room for the rest kept, so the frame that starts the motion has
  // little to do; the rest is drawn after the motion, a part at a time (fillRest).
  const LAZY_ROWS = 60;
  function subList(full, kids, depth, rowH = 0) {
    const ul = h('ul', { class: 'ftree-list', role: 'group' });
    const sub = h('li', { class: 'fsub', role: 'none' }, ul);
    if (!rowH || !Array.isArray(kids) || kids.length <= LAZY_ROWS) { drawEntries(ul, full, kids, depth); return sub; }
    const n = Math.ceil(body.clientHeight / rowH) + 8;
    drawEntries(ul, full, kids.slice(0, n), depth);
    ul.append(h('li', { class: 'frow-rest', 'aria-hidden': 'true', style: `height:${(kids.length - n) * rowH}px` }));
    sub._rest = { kids, from: n, full, depth, rowH };
    return sub;
  }
  function fillRest(sub, now = false) {
    const r = sub._rest;
    if (!r || (r.filling && !now)) return;
    r.filling = true;
    const step = () => {
      const rest = sub.firstElementChild?.querySelector(':scope > .frow-rest');
      if (!sub.isConnected || sub.classList.contains('leaving') || !rest) { r.filling = false; return; }
      const part = r.kids.slice(r.from, now ? undefined : r.from + 120);
      r.from += part.length;
      const tmp = document.createElement('ul');
      drawEntries(tmp, r.full, part, r.depth);
      rest.before(...tmp.childNodes);
      if (r.from >= r.kids.length) { rest.remove(); delete sub._rest; return; }
      rest.style.height = `${(r.kids.length - r.from) * r.rowH}px`;
      setTimeout(step, 16);
    };
    step();
  }

  // A folder opens and closes in place: its chevron turns at once, and its children slide out
  // from under it (or back under it) while the rows below make room (files-motion.js). A slow
  // read shows "Loading…" there first, and the children take over from it.
  const pending = new Map(); // folder -> the read in flight
  async function toggleDir(full, row, depth) {
    const t = st.tree;
    const subOf = () => { const n = row.nextElementSibling; return n?.classList.contains('fsub') ? n : null; };
    const setOpen = (on) => { row.classList.toggle('open', on); row.setAttribute('aria-expanded', String(on)); };
    const motion = fm;
    if (t.open.has(full)) {
      const kids = t.open.get(full);
      for (const k of [...t.open.keys()]) if (k === full || k.startsWith(full + '/')) t.open.delete(k);
      pending.delete(full);
      setOpen(false);
      const sub = subOf();
      if (!sub || sub.classList.contains('leaving')) return;
      if (sub.contains(document.activeElement)) row.firstChild.focus({ preventScroll: true });
      sub._entries = kids;
      motion.close(row, sub);
      return;
    }
    setOpen(true);
    // Opened again while its children are still going: they turn round.
    const going = subOf();
    if (going?.classList.contains('leaving') && Array.isArray(going._entries) && motion.revive(going)) {
      t.open.set(full, going._entries);
      motion.open(row, going, { onRest: () => fillRest(going) });
      return;
    }
    t.open.set(full, 'loading');
    const read = {};
    pending.set(full, read);
    let sub = null;
    const slow = setTimeout(() => {
      if (pending.get(full) !== read || !row.isConnected || st.tree !== t) return;
      sub = subList(full, 'loading', depth + 1);
      row.after(sub);
      motion.open(row, sub);
    }, LOADING_SHOW_MS);
    let kids;
    try { kids = (await loadDir(full)).entries; } catch (e) { kids = e; }
    clearTimeout(slow);
    if (pending.get(full) !== read) return;
    pending.delete(full);
    if (st.tree !== t || !t.open.has(full)) return;
    t.open.set(full, kids);
    if (!row.isConnected) return;
    const fresh = subList(full, kids, depth + 1, row.offsetHeight);
    if (sub?.isConnected && !sub.classList.contains('leaving')) {
      // The children take over from "Loading…", which fades out where it is.
      const ul = fresh.firstElementChild;
      const old = sub.firstElementChild;
      sub.prepend(ul);
      old.classList.add('fsub-old');
      old.setAttribute('aria-hidden', 'true');
      sub._rest = fresh._rest;
      leave(old);
      motion.open(row, sub, { onRest: () => fillRest(sub) });
      return;
    }
    row.after(fresh);
    motion.open(row, fresh, { onRest: () => fillRest(fresh) });
  }

  // ----- changes: git status for the session's folder

  async function loadChanges(quiet) {
    const gen = st.gen;
    try {
      const d = await getJSON(api('changes'));
      if (gen !== st.gen || st.view !== 'changes') return;
      const key = JSON.stringify(d);
      if (quiet && key === st.changesKey) return;
      st.changesKey = key;
      st.changes = d;
      drawChanges();
    } catch (e) {
      if (gen !== st.gen || quiet) return;
      replaceBody(h('p', { class: 'fnote' }, `Could not ask git: ${e.message}`));
    }
  }

  function renderChanges() {
    if (st.changes) drawChanges(); else loadingSoon(st.gen);
    st.changesKey = null;
    loadChanges(false);
    poll(() => loadChanges(true), POLL_CHANGES_MS);
  }

  const STATUS = { M: 'modified', A: 'added', D: 'deleted', R: 'renamed', C: 'copied', U: 'conflicted', T: 'type changed', '?': 'new' };
  function statusOf(f) {
    if (f.x === '?' || f.x === '!') return ['new', 'N'];
    if (f.x === 'U' || f.y === 'U' || (f.x === 'A' && f.y === 'A') || (f.x === 'D' && f.y === 'D')) return ['conflicted', 'U'];
    const c = f.y !== ' ' ? f.y : f.x;
    return [STATUS[c] || 'changed', c];
  }

  // Drawn again on each change, in place (flip.js's KeyedList, as in the session list): rows
  // that stay keep their place (a status letter that changes cross-fades), new rows grow in,
  // gone ones fade, and the rest move to their new places. A note in place of the list, or a
  // list in place of a note, cross-fades.
  let changesList = null;
  const changeModel = (f) => { const [word, letter] = statusOf(f); return { rel: f.rel, word, letter }; };
  const changeDraw = {
    create(m, key) {
      const li = h('li', {}, h('button', { type: 'button', class: 'fchange' }, h('span', { class: 'fstat' }), h('span', { class: 'fchange-name' })));
      li.firstChild.addEventListener('click', () => openFile(key, { diff: true, deleted: li._model.word === 'deleted' }));
      changeDraw.fill(li, null, m);
      return li;
    },
    fill(li, prev, m) {
      li._model = m;
      const b = li.firstChild, stat = b.firstChild;
      b.title = `${m.rel} (${m.word})`;
      if (!prev || prev.word !== m.word || prev.letter !== m.letter) Object.assign(stat, { textContent: m.letter, className: `fstat s-${m.word.replace(' ', '-')}`, title: m.word });
      if (!prev || prev.rel !== m.rel) {
        const [dir, name] = splitPath(m.rel);
        b.lastChild.replaceChildren(h('span', { class: 'fname' }, name), dir ? h('span', { class: 'fdir' }, h('bdi', {}, dir)) : null);
      }
    },
    patch(li, prev, m, animate) {
      if (!prev) { li._model = m; return; }
      if (prev.word !== m.word || prev.letter !== m.letter) crossfade(li.firstChild.firstChild, () => changeDraw.fill(li, prev, m), animate);
      else changeDraw.fill(li, prev, m);
    },
  };
  function changesHead(d) {
    return h('div', { class: 'ftree-head' },
      h('span', { class: 'ftree-path', title: d.repoDisplay }, h('bdi', {}, d.repoDisplay)),
      d.branch ? h('span', { class: 'fbranch' }, d.branch) : null,
      iconBtn('refresh', 16, 'Refresh', () => { st.changesKey = null; loadChanges(false); }, 'fchanges-refresh'));
  }
  const TRUNCATED = 'Only the first 1000 changes are listed.';
  function drawChanges() {
    const d = st.changes;
    const top = body.scrollTop;
    listTabs();
    const entries = d.repo ? d.files.map((f) => ({ key: f.path, model: changeModel(f) })) : [];
    const ul = body.querySelector(':scope > .fchanges');
    const animate = () => isOpen() && !pages.moving;
    if (ul && changesList?.box === ul && entries.length) {
      // The list is there: updated in place.
      const head = body.querySelector(':scope > .ftree-head');
      const path = head?.querySelector('.ftree-path');
      if (path && path.title !== d.repoDisplay) crossfade(path, () => { path.title = d.repoDisplay; path.firstChild.textContent = d.repoDisplay; }, animate());
      const branch = head?.querySelector('.fbranch');
      if (branch && d.branch && branch.textContent !== d.branch) crossfade(branch, () => { branch.textContent = d.branch; }, animate());
      else if (branch && !d.branch) leave(branch, animate());
      else if (!branch && d.branch && path) { const b = h('span', { class: 'fbranch' }, d.branch); path.after(b); enter(b, animate()); }
      changesList.update(entries, changeDraw);
      const note = body.querySelector(':scope > .fchanges ~ .fnote');
      if (d.truncated && !note) { const n = h('p', { class: 'fnote' }, TRUNCATED); body.append(n); enter(n, animate()); }
      else if (!d.truncated && note) leave(note, animate());
      return;
    }
    const nodes = [];
    changesList = null;
    if (!d.repo) nodes.push(h('p', { class: 'fnote' }, `${d.display} is not in a git repository.`));
    else {
      nodes.push(changesHead(d));
      if (!d.files.length) nodes.push(h('p', { class: 'fnote' }, 'No changes: the working tree matches the last commit.'));
      else {
        const list = h('ul', { class: 'fchanges' });
        changesList = new KeyedList(list, { animate, viewport: body });
        changesList.update(entries, changeDraw); // the first drawing: no motion
        nodes.push(list);
        if (d.truncated) nodes.push(h('p', { class: 'fnote' }, TRUNCATED));
      }
    }
    const focused = document.activeElement?.classList.contains('fchanges-refresh');
    swapIn(body, () => { body.textContent = ''; body.append(...nodes); body.scrollTop = top; });
    if (focused) body.querySelector('.fchanges-refresh')?.focus({ preventScroll: true });
  }

  const inChanges = (path) => st.changes?.files?.find((f) => f.path === path);

  // ---------------------------------------------------------------- the file view

  // A file opens as a page pushed in from the right (from a list, or from another file by a
  // link in it); back slides it away again.
  // endLine marks a range from line; want: 'source' shows Markdown unrendered, 'edit' opens the
  // editor once the file is read (an agent's show, SPEC-0015).
  async function openFile(path, { line = null, col = null, diff = false, deleted = false, endLine = null, want = null } = {}) {
    if (st.view === 'file' && !confirmLeave(() => openFile(path, { line, col, diff, deleted, endLine, want }))) return;
    if (st.view !== 'file') { st.lastList = st.view; st.listScroll = body.scrollTop; }
    const go = isOpen() && !slide.moving && body.childNodes.length ? pages.begin('push', 1) : null;
    st.gen++;
    stopPoll();
    const gen = st.gen;
    st.view = 'file';
    const [dir, name] = splitPath(path);
    setBar({ back: true, title: name || path, sub: dir, dir: 1 });
    tools.textContent = '';
    tools.hidden = true;
    body.textContent = '';
    body.scrollTop = 0;
    st.file = { path, line, col, endLine, mode: diff ? 'diff' : want === 'source' ? 'code' : null, data: null, deleted };
    go?.();
    if (deleted) { st.file.data = { path, name, display: path, kind: 'missing' }; return drawFile(); }
    const done = loadingSoon(gen);
    let data;
    try {
      data = await getJSON(api('read', `?path=${enc(path)}`));
    } catch (e) {
      done();
      if (gen !== st.gen) return;
      if (e.data?.type === 'dir') { st.view = 'browse'; st.tree = null; renderList({ how: 'fade', root: path }); return; }
      replaceBody(h('p', { class: 'fnote' }, e.status === 404 ? `There is no file at ${path}.` : `Could not open the file: ${e.message}`));
      return;
    }
    done();
    if (gen !== st.gen) return;
    st.file.path = data.path;
    st.file.data = data;
    const [d2, n2] = splitPath(data.display);
    setBar({ back: true, title: n2, sub: d2, subTitle: data.display, dir: 1 });
    if (!st.file.mode) st.file.mode = data.kind === 'text' && MARKDOWN.has(extOf(data.name)) && !line ? 'doc' : 'code';
    // Whether git has it as changed decides if a Diff view is offered.
    const sid = st.sid;
    getJSON(api('changes')).then((c) => {
      if (gen !== st.gen || st.sid !== sid) return;
      const had = !!inChanges(data.path);
      st.changes = c;
      if (st.file?.data === data && st.file.mode !== 'edit' && !st.file.conflict && had !== !!inChanges(data.path)) drawTools();
    }).catch(() => {});
    drawFile();
    poll(checkDisk, POLL_FILE_MS);
    if (want === 'edit' && data.kind === 'text' && data.writable !== false) startEdit();
  }

  function goBack() {
    if (!confirmLeave(goBack)) return;
    st.view = st.lastList || 'browse';
    renderList({ how: 'back', scroll: st.listScroll || 0 });
  }

  // The tools for a file. When what they offer changes (into or out of editing, a Diff view
  // offered), the row cross-fades; its height changes at once. A change of mode only moves the
  // highlight.
  function drawTools() {
    const f = st.file;
    if (f.mode === 'edit') return drawEditTools();
    const was = segmentedRect(tools);
    const d = f.data;
    const md = d.kind === 'text' && MARKDOWN.has(extOf(d.name));
    const canDiff = f.deleted || !!inChanges(f.path);
    const modes = [];
    if (md) modes.push(['doc', 'Document'], ['code', 'Source']);
    else if (canDiff && d.kind !== 'missing') modes.push(['code', 'File']);
    if (canDiff) modes.push(['diff', 'Diff']);
    const parts = [];
    if (modes.length > 1) {
      const seg = h('div', { class: 'fseg' });
      for (const [m, label] of modes) seg.append(btn(label, () => { if (f.mode !== m) { f.mode = m; drawFile(); } }, 'fseg-b' + (f.mode === m ? ' on' : '')));
      parts.push(seg);
    } else if (d.kind === 'text' && typeof d.text === 'string') {
      const n = d.text ? (d.text.endsWith('\n') ? d.text.slice(0, -1).split('\n').length : d.text.split('\n').length) : 0;
      const meta = [`${n} ${n === 1 ? 'line' : 'lines'}`, d.size != null ? fmtSize(d.size) : ''].filter(Boolean).join(' · ');
      if (meta) parts.push(h('span', { class: 'fmeta ffile-meta' }, meta));
    }
    if (d.kind !== 'missing') parts.push(btn('Download', () => downloadFile(f.path, d.name), 'fbtn'));
    if (d.kind === 'text') parts.push(d.writable === false ? h('span', { class: 'fmeta' }, 'Read-only') : btn('Edit', () => startEdit(), 'fbtn primary'));
    const sig = `${modes.map((m) => m[1]).join('|')}/${parts.slice(modes.length > 1 || d.kind === 'text' ? 1 : 0).map((p) => p.textContent).join(',')}`;
    const apply = () => {
      tools.textContent = '';
      tools.dataset.sig = sig;
      tools.hidden = !parts.length;
      if (!parts.length) return;
      if (parts[0].classList.contains('fseg') || parts[0].classList.contains('ffile-meta')) tools.append(parts[0], h('span', { class: 'fspacer' }), ...parts.slice(1));
      else tools.append(h('span', { class: 'fspacer' }), ...parts);
      const seg = tools.querySelector('.fseg');
      if (seg) segmented(seg, { from: was });
    };
    if (tools.dataset.sig !== sig && !tools.hidden && parts.length) swapIn(tools, apply); else apply();
  }

  // The content for the file's mode. Drawn again (another mode, the file changed on disk, back
  // from editing), it cross-fades from what was there, keeping the scroll position when asked.
  function drawFile({ keepScroll = false, scroll = null, how = 'fade' } = {}) {
    const f = st.file;
    const d = f.data;
    const gen = st.gen;
    const pos = scroll || (keepScroll ? scrollPos() : null);
    drawTools();
    const nodes = [];
    let after = null;
    if (f.mode === 'diff') return drawDiff(gen); // what was there stays until the diff comes
    if (d.kind === 'missing') nodes.push(h('p', { class: 'fnote' }, 'This file has been deleted.'));
    else if (d.kind === 'image') {
      // Fetch image bytes via authenticated header so bearer tokens never appear in <img src> or browser cache.
      clearImgBlob();
      const img = h('img', { alt: d.name });
      nodes.push(h('div', { class: 'fimage' }, img), h('p', { class: 'fnote' }, fmtSize(d.size)));
      const rawEndpoint = api('raw', `?path=${enc(d.path)}&v=${enc(d.version)}`);
      const hdrs = sessionHeaders(st.sid);
      after = () => {
        fetch(rawEndpoint, { cache: 'no-store', credentials: 'omit', headers: hdrs })
          .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(`HTTP ${r.status}`))))
          .then((blob) => {
            if (gen !== st.gen || !img.isConnected) return;
            clearImgBlob();
            imgBlobUrl = URL.createObjectURL(blob);
            img.onerror = () => {
              clearImgBlob();
              if (gen !== st.gen || !img.isConnected) return;
              img.closest('.fimage')?.replaceWith(h('p', { class: 'fnote' }, 'Could not load image.'));
            };
            img.src = imgBlobUrl;
            imageIn(img);
          })
          .catch(() => {
            if (gen !== st.gen || !img.isConnected) return;
            img.closest('.fimage')?.replaceWith(h('p', { class: 'fnote' }, 'Could not load image.'));
          });
      };
    } else if (d.kind === 'large') nodes.push(h('p', { class: 'fnote' }, `This file is ${fmtSize(d.size)}, over the ${fmtSize(d.cap)} that can be shown here.`));
    else if (d.kind === 'binary') nodes.push(h('p', { class: 'fnote' }, `This looks like a binary file (or text that is not UTF-8), ${fmtSize(d.size)}. It isn't shown here.`));
    else if (f.mode === 'doc') {
      const doc = h('article', { class: 'fdoc', html: renderMarkdown(d.text) });
      nodes.push(doc);
      // Code blocks get colours too (hljs escapes its input).
      for (const code of doc.querySelectorAll('pre code[data-lang]')) {
        const raw = code.dataset.lang || '';
        const lang = LANG[raw] || (LANG_VALUES.has(raw) ? raw : null);
        if (lang && code.textContent.length <= HIGHLIGHT_MAX) {
          highlight(code.textContent, lang).then((html) => { if (html != null && code.isConnected) { code.innerHTML = html; code.classList.add('hljs'); } });
        }
      }
    } else nodes.push(...drawCode(d.text, langFor(d.name), gen, pos));
    const draw = () => {
      body.textContent = '';
      body.append(...nodes);
      if (pos) setScroll(pos);
    };
    if (how === 'none') draw(); else swapIn(body, draw);
    after?.();
  }

  function drawCode(text, lang, gen, pos) {
    const f = st.file;
    const lines = text.endsWith('\n') ? text.slice(0, -1).split('\n') : text.split('\n');
    const n = lines.length;
    const nums = new Array(n);
    for (let i = 0; i < n; i++) nums[i] = i + 1;
    const code = h('code', {}, text.endsWith('\n') ? text.slice(0, -1) : text);
    const wrap = h('div', { class: 'fcode', style: `--digits:${String(n).length}` },
      h('pre', { class: 'fgutter', 'aria-hidden': 'true' }, nums.join('\n')),
      h('pre', { class: 'ftext' }, code));
    if (f.line) {
      const ln = Math.min(Math.max(1, f.line), n);
      const span = f.endLine ? Math.min(Math.max(f.endLine, ln), n) - ln + 1 : 1;
      // The line's mark (or a range's) fades in once; the scroll to it is at once.
      const mark = h('div', { class: 'fmark', style: `top:${8 + (ln - 1) * LINE_H}px;height:${span * LINE_H}px` });
      wrap.append(mark);
      if (!pos) requestAnimationFrame(() => { body.scrollTop = Math.max(0, 8 + (ln - 1) * LINE_H - body.clientHeight / 3); enter(mark, true, 0, 'medium'); });
    }
    if (lang && text.length <= HIGHLIGHT_MAX) {
      highlight(text.endsWith('\n') ? text.slice(0, -1) : text, lang).then((html) => {
        if (html != null && gen === st.gen && code.isConnected) { code.innerHTML = html; code.classList.add('hljs'); }
      });
    }
    return [wrap];
  }

  // An image shows once it has decoded, fading in, never half drawn.
  function imageIn(img) {
    if (duration('medium') <= 0) return;
    img.style.opacity = '0';
    const shown = () => { img.style.opacity = ''; enter(img, true, 0, 'medium'); };
    (img.decode ? img.decode() : Promise.reject()).then(shown, () => { img.style.opacity = ''; });
  }

  const scrollPos = () => ({ top: body.scrollTop, left: body.scrollLeft });
  const setScroll = (p) => { body.scrollTop = p.top; body.scrollLeft = p.left; };

  async function drawDiff(gen) {
    const f = st.file;
    const done = loadingSoon(gen);
    let d;
    try { d = await getJSON(api('diff', `?path=${enc(f.path)}`)); } catch (e) {
      done();
      if (gen !== st.gen) return;
      replaceBody(h('p', { class: 'fnote' }, `No diff: ${e.message}`));
      return;
    }
    done();
    if (gen !== st.gen || f !== st.file || f.mode !== 'diff') return;
    if (!d.diff.trim()) { replaceBody(h('p', { class: 'fnote' }, 'No differences from the last commit.')); return; }
    const pre = h('pre', { class: 'fdiff' });
    let html = '';
    for (const line of d.diff.split('\n')) {
      const cls = /^(diff |index |--- |\+\+\+ |new file|deleted file|old mode|new mode|similarity|rename |Binary )/.test(line) ? 'm'
        : line.startsWith('@@') ? 'hk' : line.startsWith('+') ? 'add' : line.startsWith('-') ? 'del' : '';
      html += `<span class="dl ${cls}">${escapeHtml(line) || ' '}</span>`;
    }
    pre.innerHTML = html;
    replaceBody(pre, d.truncated ? h('p', { class: 'fnote' }, 'The diff is longer than 1 MB; the rest is not shown.') : null);
  }

  // While open: follow the file on disk. Viewing: redraw in place. Editing: say so.
  async function checkDisk() {
    const f = st.file;
    if (!f?.data?.version || f.mode === 'diff' && !f.data) return;
    const gen = st.gen;
    let d;
    try { d = await getJSON(api('read', `?path=${enc(f.path)}&known=${enc(f.data.version)}`)); } catch (e) {
      if (gen !== st.gen || st.file !== f) return;
      if (e.status === 404 && !f.goneShown) { f.goneShown = true; f.mode === 'edit' ? showEditBanner('This file has been deleted or moved on disk.') : toast('The file was deleted or moved.'); }
      return;
    }
    if (gen !== st.gen || st.file !== f || d.unchanged || d.version === f.data.version) return;
    f.goneShown = false;
    if (f.mode === 'edit') {
      f.diskVersion = d.version;
      f.diskData = d;
      showEditBanner('Changed on disk since you started editing. Saving will show you what changed.');
      return;
    }
    f.data = d;
    if (f.mode === 'diff') { st.gen++; poll(checkDisk, POLL_FILE_MS); drawFile({ keepScroll: true }); return; }
    drawFile({ keepScroll: true });
  }

  // ---------------------------------------------------------------- editing

  function indentUnit(text, name) {
    const lines = text.split('\n', 2000);
    let tabs = 0, spaces = 0, min = 99;
    for (const l of lines) {
      if (l.startsWith('\t')) tabs++;
      else { const m = /^( +)\S/.exec(l); if (m) { spaces++; min = Math.min(min, m[1].length); } }
    }
    if (tabs > spaces) return '\t';
    if (spaces && min >= 2 && min <= 8) return ' '.repeat(min);
    return extOf(name) === 'py' || extOf(name) === 'go' ? (extOf(name) === 'go' ? '\t' : '    ') : '  ';
  }

  // Into editing: the tools and the view cross-fade to the editor, scroll kept. The text field
  // itself never moves or fades: the view fades away over it. how: 'fade', or 'uncover' (the
  // conflict view slides away off it).
  function startEdit(text, { how = 'fade' } = {}) {
    const f = st.file;
    if (!f || f.data.kind !== 'text') return;
    const go = how === 'uncover' ? pages.begin('cover', -1) : null;
    f.conflict = null;
    const pos = f.mode === 'code' ? scrollPos() : null;
    f.prevMode = f.mode === 'edit' ? f.prevMode : f.mode;
    f.mode = 'edit';
    f.baseVersion = f.data.version;
    f.indent = indentUnit(f.data.text, f.data.name);
    if (f.autocorrect == null) f.autocorrect = PROSE.has(extOf(f.data.name));
    const banner = h('div', { class: 'fbanner', hidden: true });
    const ta = h('textarea', { class: 'fedit', wrap: 'off', 'aria-label': `Edit ${f.data.name}` });
    ta.value = text != null ? text : f.data.text;
    applyAutocorrect(ta, f.autocorrect);
    ta.addEventListener('keydown', onEditKey);
    f.ta = ta;
    f.banner = banner;
    const fade = how === 'fade';
    if (fade) swapIn(tools, drawEditTools); else drawEditTools();
    const draw = () => {
      body.textContent = '';
      body.append(h('div', { class: 'feditwrap' }, banner, ta));
      if (pos) { ta.scrollTop = pos.top; ta.scrollLeft = pos.left; }
    };
    if (fade) swapIn(body, draw, { fadeNew: false }); else draw();
    if (!matchMedia('(pointer: coarse)').matches) ta.focus({ preventScroll: true });
    go?.();
  }

  function applyAutocorrect(ta, on) {
    ta.setAttribute('autocorrect', on ? 'on' : 'off');
    ta.setAttribute('autocapitalize', on ? 'sentences' : 'off');
    ta.spellcheck = on;
    ta.setAttribute('autocomplete', 'off');
  }

  function drawEditTools() {
    const f = st.file;
    tools.textContent = '';
    tools.hidden = false;
    tools.dataset.sig = 'edit';
    const ac = h('button', { type: 'button', class: 'ac-btn fac', role: 'switch', 'aria-checked': String(!!f.autocorrect), 'aria-label': 'Autocorrect' },
      h('span', { class: 'ac-label' }, 'Autocorrect'), h('span', { class: 'ac-switch', 'aria-hidden': 'true' }));
    ac.addEventListener('click', () => {
      f.autocorrect = !f.autocorrect;
      ac.setAttribute('aria-checked', String(f.autocorrect));
      if (!f.ta) return;
      const focused = document.activeElement === f.ta;
      applyAutocorrect(f.ta, f.autocorrect);
      // Keyboards read these attributes on focus.
      if (focused) { f.ta.blur(); f.ta.focus({ preventScroll: true }); }
    });
    tools.append(ac, h('span', { class: 'fspacer' }),
      btn('Discard', () => discardEdit(), 'fbtn'),
      h('button', { type: 'button', class: 'fbtn primary fsave', 'data-save': '', onclick: () => saveEdit() },
        h('span', { class: 'fsave-label' }, 'Save'), h('span', { class: 'fsave-tick' }, icon('saved', { size: 18, cls: 'icon-bold' }))));
  }

  function discardEdit() {
    const f = st.file;
    const end = () => endEdit(f.diskData && f.diskData.version !== f.data.version ? f.diskData : null);
    if (dirty()) askDiscard(end); else end();
  }

  // Out of editing, back to the view: it cross-fades in over the editor, scroll kept. how:
  // 'fade', or 'uncover' (the conflict view slides away off it).
  function endEdit(newData, { how = 'fade' } = {}) {
    const f = st.file;
    const go = how === 'uncover' ? pages.begin('cover', -1) : null;
    const pos = f.ta ? { top: f.ta.scrollTop, left: f.ta.scrollLeft } : null;
    f.ta = null;
    f.banner = null;
    f.diskData = null;
    f.conflict = null;
    if (newData) f.data = newData;
    f.mode = f.prevMode || 'code';
    st.gen++;
    drawFile({ scroll: pos && f.mode === 'code' ? pos : null });
    poll(checkDisk, POLL_FILE_MS);
    go?.();
  }

  // The banner over the editor slides down from under the tools as it appears; a change of
  // what it says cross-fades.
  function showEditBanner(text, kind = 'warn') {
    const b = st.file?.banner;
    if (!b) return;
    const cls = `fbanner ${kind}`;
    if (b.hidden) {
      b.textContent = text;
      b.className = cls;
      b.hidden = false;
      bannerIn(b);
    } else if (b.textContent !== text || b.className !== cls) fadeOver(b, () => { b.textContent = text; b.className = cls; });
  }

  // Saving shows on the button: a fill grows across it while the save is on its way, and a
  // tick takes the word's place when it is saved. The editor then gives way to the view, unless
  // more was typed meanwhile (that stays, to be saved again).
  async function saveEdit({ over } = {}) {
    const f = st.file;
    if (!f?.ta || f.saving) return;
    const text = f.ta.value;
    f.saving = true;
    const saveBtn = tools.querySelector('[data-save]');
    const progress = saveBtn ? saveProgress(saveBtn) : null;
    let r;
    try { r = await postJSON(api('save'), { path: f.path, version: over || f.baseVersion, text }); } catch (e) { r = { ok: false, status: 0, data: { error: 'Could not reach the server' } }; }
    f.saving = false;
    if (st.file !== f) return;
    if (r.ok) {
      const data = { ...f.data, text: normalise(text, f.data), version: r.data.version, size: r.data.size };
      f.data = data;
      f.baseVersion = data.version;
      f.diskData = null;
      progress?.done();
      toast(`Saved ${data.name}`, 2000);
      setTimeout(() => {
        if (st.file !== f || f.mode !== 'edit' || !f.ta || f.saving) return;
        if (f.ta.value === text) endEdit(null);
        else drawEditTools();
      }, SAVED_HOLD_MS);
      return;
    }
    progress?.fail();
    if (r.status === 409 && r.data.conflict) return showConflict(text, r.data.current);
    if (f.mode === 'edit' && !f.ta) startEdit(text, { how: 'none' });
    showEditBanner(`Not saved: ${r.data.error || `HTTP ${r.status}`}`, 'bad');
  }

  // What the server will have written, as the client sees text (LF, final newline kept).
  function normalise(text, d) {
    let t = text.replace(/\r\n/g, '\n');
    if (d.finalNewline && t && !t.endsWith('\n')) t += '\n';
    return t;
  }

  // The save was refused: the file changed on disk. What differs comes up over the editor, and
  // asks what to keep; whichever is chosen, it slides away off what comes next.
  function showConflict(mine, theirs) {
    const f = st.file;
    const go = pages.begin('cover', 1);
    f.ta = null;
    f.conflict = { mine, theirs };
    tools.textContent = '';
    tools.hidden = false;
    tools.dataset.sig = 'conflict';
    tools.append(h('span', { class: 'fmeta warn' }, 'Changed on disk'), h('span', { class: 'fspacer' }));
    body.textContent = '';
    const wrap = h('div', { class: 'fconflict' });
    wrap.append(h('p', { class: 'fconflict-text' }, `${f.data.name} was changed on disk while you were editing it, so it was not saved. Lines marked − are on disk now; lines marked + are yours.`));
    const acts = h('div', { class: 'fconflict-actions' },
      btn('Keep mine', async () => { f.mode = 'edit'; startEdit(mine, { how: 'uncover' }); await saveEdit({ over: theirs.version }); }, 'fbtn primary'),
      btn('Take theirs', () => { f.data = theirs; f.mode = 'edit'; endEdit(theirs, { how: 'uncover' }); toast('Your changes were discarded.', 2500); }, 'fbtn'),
      theirs.kind === 'text' ? btn('Keep editing', () => { f.data = theirs; startEdit(mine, { how: 'uncover' }); f.baseVersion = theirs.version; showEditBanner('Saving now will replace what is on disk with your version.'); }, 'fbtn') : null);
    wrap.append(acts);
    if (theirs.kind !== 'text') {
      wrap.append(h('p', { class: 'fnote' }, 'The file on disk is no longer text that can be shown here.'));
    } else {
      const ops = hunks(diffLines(theirs.text.replace(/\n$/, ''), mine.replace(/\n$/, '')), 3);
      const pre = h('pre', { class: 'fdiff' });
      let html = '';
      for (const o of ops) {
        if (o.t === '…') html += `<span class="dl hk">… ${o.n} unchanged line${o.n === 1 ? '' : 's'}</span>`;
        else html += `<span class="dl ${o.t === '+' ? 'add' : o.t === '-' ? 'del' : ''}">${o.t}${escapeHtml(o.s) || ' '}</span>`;
      }
      pre.innerHTML = html || '<span class="dl">No differences in the text.</span>';
      wrap.append(pre);
    }
    body.append(wrap);
    body.scrollTop = 0;
    go();
  }

  function onEditKey(e) {
    const ta = e.currentTarget;
    if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') { e.preventDefault(); saveEdit(); return; }
    if (e.key !== 'Tab' || e.altKey || e.metaKey || e.ctrlKey || e.isComposing) return;
    e.preventDefault();
    const unit = st.file.indent;
    const { selectionStart: a, selectionEnd: b, value: v } = ta;
    const lineStart = v.lastIndexOf('\n', a - 1) + 1;
    if (!e.shiftKey && a === b) { document.execCommand('insertText', false, unit) || ta.setRangeText(unit, a, b, 'end'); return; }
    // A selection (or Shift+Tab): indent or outdent each selected line.
    const end = b > a && v[b - 1] === '\n' ? b - 1 : b;
    const block = v.slice(lineStart, end);
    const out = block.split('\n').map((l) => {
      if (!e.shiftKey) return unit + l;
      if (l.startsWith(unit)) return l.slice(unit.length);
      return l.replace(/^(\t| {1,8})/, (m) => (unit === '\t' ? m.slice(1) : m.slice(Math.min(m.length, unit.length))));
    }).join('\n');
    ta.setSelectionRange(lineStart, end);
    if (!document.execCommand('insertText', false, out)) ta.setRangeText(out, lineStart, end, 'select');
    ta.setSelectionRange(lineStart, lineStart + out.length);
  }

  // ---------------------------------------------------------------- keys, leaving, resizing

  document.addEventListener('keydown', (e) => {
    if (!isOpen() || e.defaultPrevented || e.key !== 'Escape') return;
    if (st.file?.mode === 'edit' || st.file?.conflict) return; // Escape never throws edits away
    if (document.querySelector('.sheet-wrap:not([hidden]):not(.leaving), #menu:not([hidden]):not([inert])')) return;
    e.preventDefault();
    if (st.view === 'file') goBack(); else close();
  });
  window.addEventListener('beforeunload', (e) => { if (dirty()) { e.preventDefault(); e.returnValue = ''; } });

  // Desktop: drag the panel's inner edge (its left, or its right when it is at the left).
  const applyWidth = (w) => host.style.setProperty('--files-w', `${Math.round(w)}px`);
  { const w = Number(store.rawGet('filesWidth')); if (w > 0) applyWidth(w); }
  // The edge follows the pointer with no motion of its own; the terminal's grid is resized once,
  // when it is let go (app.js holds the resize while holdingRoom).
  let dragging = false;
  resize.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || slide.moving) return;
    e.preventDefault();
    resize.setPointerCapture(e.pointerId);
    const r = root.getBoundingClientRect();
    const atLeft = side() === 'left';
    root.classList.add('resizing');
    dragging = true;
    // The terminal keeps 420 px, beside the sidebar's room too (sidebar.js --side-room).
    const sideRoom = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--side-room')) || 0;
    const move = (ev) => applyWidth(Math.max(320, Math.min(window.innerWidth - 420 - sideRoom, atLeft ? ev.clientX - r.left : r.right - ev.clientX)));
    const up = () => {
      root.classList.remove('resizing');
      resize.removeEventListener('pointermove', move);
      dragging = false;
      onRoomChange();
      store.rawSet('filesWidth', String(root.getBoundingClientRect().width));
    };
    resize.addEventListener('pointermove', move);
    resize.addEventListener('pointerup', up, { once: true });
    resize.addEventListener('pointercancel', up, { once: true });
  });

  // Markdown links into the viewer: home (~/), absolute, relative to the document, or to a
  // heading in it.
  body.addEventListener('click', (e) => {
    const a = e.target.closest?.('a[data-path], a[data-anchor]');
    if (!a || !st.file) return;
    e.preventDefault();
    if (a.dataset.anchor != null) {
      const t = body.querySelector(`[data-md-anchor="${CSS.escape(a.dataset.anchor)}"]`);
      if (t) body.scrollTop = t.offsetTop - 8;
      return;
    }
    openFile(docLinkPath(st.file.path, a.dataset.path));
  });

  // ---------------------------------------------------------------- paths seen in the terminal

  const known = new Map(); // `${sid}\n${cwd}\n${path}` -> { type, path, at }
  let checking = false;
  const keyFor = (sid, p) => `${sid}\n${sessionPath(sid)}\n${p}`;

  // 'file' | 'dir' | null (missing) | undefined (not checked yet)
  function lookup(sid, p) {
    const k = known.get(keyFor(sid, p));
    if (!k) return undefined;
    if (Date.now() - k.at > (k.type ? CHECK_TTL_FOUND : CHECK_TTL_MISSING)) { known.delete(keyFor(sid, p)); return undefined; }
    return k.type;
  }

  async function check(sid, paths) {
    const want = [...new Set(paths)].filter((p) => lookup(sid, p) === undefined).slice(0, 100);
    if (!want.length) return false;
    const r = await postJSON(filesUrl(sid, 'check'), { paths: want }, sid);
    if (!r.ok) return false;
    const now = Date.now();
    want.forEach((p, i) => known.set(keyFor(sid, p), { type: r.data.results[i]?.type || null, path: r.data.results[i]?.path, at: now }));
    if (known.size > 5000) for (const k of [...known.keys()].slice(0, 2500)) known.delete(k);
    return true;
  }

  // Ask about the paths on screen, a little after output or resize settles, one request at a time.
  let scanTimer = 0;
  let onCheckedCb = null;
  function watchTerminal(term, currentSid, { onChecked } = {}) {
    onCheckedCb = onChecked || null;
    const scan = async () => {
      scanTimer = 0;
      const sid = currentSid();
      if (!sid || checking || document.visibilityState !== 'visible') return;
      const buf = term.buffer.active;
      const startY = Math.max(0, buf.viewportY - 4);
      const endY = buf.viewportY + term.rows;
      const rows = [];
      let scratch;
      for (let y = startY; y < endY; y++) {
        const line = buf.getLine(y);
        if (!line) continue;
        const cells = [];
        for (let x = 0; x < line.length; x++) {
          scratch = line.getCell(x, scratch);
          const w = scratch.getWidth();
          if (w === 0) continue;
          cells.push({ ch: scratch.getChars() || ' ', row: y, col: x, w });
        }
        rows.push({ row: y, cells, isWrapped: !!line.isWrapped, cols: line.length, text: line.translateToString(true) });
      }
      const cands = scanScreenPaths(rows);
      if (!cands.length) return;
      checking = true;
      let updated = false;
      try { updated = await check(sid, cands); } catch {} finally { checking = false; }
      if (updated) onCheckedCb?.();
    };
    const schedule = () => { clearTimeout(scanTimer); scanTimer = setTimeout(scan, 600); };
    term.onWriteParsed(schedule);
    term.onResize(schedule);
  }

  // A tap or click on a path in the terminal. Returns false when the tap should do what a tap
  // does anyway (every candidate is known not to exist). Supports `cand.fallback` for wrapped
  // paths so the joined path is preferred when it exists on disk, falling back to the single-row
  // path if only that exists.
  function openCandidate(sid, cand) {
    const list = cand.fallback && cand.fallback.path !== cand.path ? [cand, cand.fallback] : [cand];
    const go = (c, t, abs) => {
      if (t === 'dir') open(sid, { tab: 'browse', root: abs });
      else open(sid, { path: abs, line: c.line, col: c.col });
    };
    for (const c of list) {
      const type = lookup(sid, c.path);
      if (type) { go(c, type, known.get(keyFor(sid, c.path)).path); return true; }
    }
    const unknown = list.filter((c) => lookup(sid, c.path) === undefined);
    if (!unknown.length) return false;
    check(sid, unknown.map((c) => c.path)).then((updated) => {
      if (updated) onCheckedCb?.();
      for (const c of list) {
        const t = lookup(sid, c.path);
        if (t) { go(c, t, known.get(keyFor(sid, c.path)).path); return; }
      }
      toast(`No file or folder called ${cand.path} here.`, 2500);
    }).catch(() => {});
    return true;
  }

  return {
    open, close, toggle, sessionChanged, watchTerminal, openCandidate, lookup,
    get isOpen() { return isOpen(); },
    // The panel's edge is being dragged: the terminal's room is changing but not settled.
    get holdingRoom() { return dragging; },
    // Sliding beside the terminal: there at once (the sidebar is about to slide too).
    settleSlide: () => slide.settle(),
    // Covers the terminal (the phone sheet), so terminal key handling should stand back.
    covering: () => isOpen() && narrowMq.matches,
    get dirty() { return dirty(); },
    // What the panel shows, for an agent's status block, or null when closed.
    state() {
      if (!isOpen()) return null;
      const f = st.file;
      if (st.view === 'file' && f) {
        const kind = f.mode === 'diff' ? 'diff' : 'file';
        const mode = f.mode === 'edit' ? 'edit' : f.mode === 'doc' ? 'view' : f.mode === 'code' && f.data && MARKDOWN.has(extOf(f.data.name || '')) ? 'source' : 'view';
        return { kind, path: f.path, line: f.line || 0, endLine: f.endLine || 0, mode, dirty: dirty() };
      }
      return { kind: st.view === 'changes' ? 'changes' : 'folder', path: st.tree?.root || '', dirty: false };
    },
    confirmLeave,
    el: root,
  };
}
