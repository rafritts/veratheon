// The page: the terminal, its connection and size, the two ways of typing into it (inline at
// the cursor with autocorrect, or raw), touch and mouse on the terminal, and the wiring
// between the other modules. Owns which session is on screen (currentKey) and the input
// mode (mode).
//
//   hosts.js           the hosts (this one and its peers): every request and socket
//   sessions.js        the session list, drawer, row actions menu, new-session sheet
//   hosts-sheet.js     the hosts section of the settings sheet
//   clipboard.js       copy and paste
//   attach.js          images pasted, dropped or picked: sent to the host, their paths pasted
//   keys.js            platform, and the bytes each key sends
//   title.js           the tab title and its attention notice
//   settings-sheet.js  the settings sheet
//   typing.js          whether autocorrect is on, and so which way typing goes
//   motion.js          the Motion setting's scale, springs, showing and hiding (spring.js: the maths)
//   agent.js           agents' commands to this device and its state for them
//   labels.js, ui.js   session labels and icons; small page helpers

import { Terminal } from './vendor/xterm/lib/xterm.mjs';
import { FitAddon } from './vendor/addon-fit/lib/addon-fit.mjs';
import { WebglAddon } from './vendor/addon-webgl/lib/addon-webgl.mjs';
import { WebLinksAddon } from './vendor/addon-web-links/lib/addon-web-links.mjs';
import { Unicode11Addon } from './vendor/addon-unicode11/lib/addon-unicode11.mjs';
import * as settings from './settings.js';
import { applyStop, duration } from './motion.js';
import { initPress, haptic, hapticsSupported } from './press.js';
import { renderStatus } from './status.js';
import { initTheme, onTheme, terminalTheme, terminalVars, token, bindToggle } from './theme.js';
import { planLineEdit, editorUnits, editorKey, editorKnown, normalizeTerminalPunctuation, TtyWatch } from './inline.js';
import { typingMode, pastesInline, isAuto, agentInCharge, AgentFollower } from './typing.js';
import { SessionChoices } from './session-choice.js';
import { History } from './history.js';
import { LiveText } from './live.js';
import { createFilesPanel } from './files.js';
import { $, store, isTouch, narrowMq, toast, showNotice, hideNotice, reveal, pulseDot, setTip, initTooltips, NOTICE_DELAY } from './ui.js';
import { unreachableTip } from './listmodel.js';
import { labelsFor } from './labels.js';
import { isMac, ctrlify, ctrlChord, keySeq } from './keys.js';
import { initClipboard, isPasteShortcut, termSelection, doPaste, copyText } from './clipboard.js';
import { classifyLink, linkLabel, siteMismatch } from './links.js';
import { initAttach, pickImages } from './attach.js';
import { nextLine, rawLine } from './line-rule.js';
import { updateTitle } from './title.js';
import { createScreenSwitch } from './screen-switch.js';
import { redrawHold } from './redraw-hold.js';
import { createStatusStrip } from './status-strip.js';
import { createSidebar } from './sidebar.js';
import { createPlaces, isStrip, panelSide, filesSide, placeNow } from './places.js';
import { revealInRow, AC_POSE, JUMP_POSE, SIZE_CHIP_POSE, UPDATE_CHIP_POSE, createSurfaceView } from './edges.js';
import { crossfade } from './flip.js';
import { initSettingsSheet, settingsOpen, closeSettings, refreshSettings, fontLoading, settingsJumpTo } from './settings-sheet.js';
import { initHosts, sessionRef, localHost, hostList, connectedCount, startPeerRefresh, refreshPeers, multiHost, onHostsChange, getHost, sessionKey, remoteHostMode, cloudBackUrl, checkAllHostUpdates, updateHostBinary } from './hosts.js';
import { ask } from './ask.js';
import { createAgentChannel } from './agent.js';
import { initHostsSheet } from './hosts-sheet.js';
import { initAgentsSheet } from './agents-sheet.js';
import { initServerPage, serverPageOpen } from './server-page.js';
import { startDeviceSync } from './device-sync.js';
import { initNotify, closeSeen, requestedSession, note as notifyNote, unavailable as notifyUnavailable } from './notify.js';
import {
  initSessions, getSessions, findSession, refreshSessions, schedulePoll, renderSessions, sessionToResume,
  closeDrawer, openDrawer, relayoutList, openDrawerOrFocusList, closeMenu, menuOpen, hotkeySession, quickNew, openNewSheet, newSheetOpen, closeNewSheet,
  syncDrawer, promptLinkHost,
} from './sessions.js';
import { matchHotkey } from './session-hotkeys.js';
import { freshReload, settle as settleReload } from './reload.js';
import { createTerminalFind } from './find.js';
import { createPalette } from './palette.js';

// The build these assets came from: asked for before anything else, so it's the build that
// served this page. Polls compare it with the server's current build. The same answer names
// the serving host, the first of the hosts (hosts.js).
const loadedBuild = initHosts();

const app = $('#app');
const scroller = $('#scroller');
const termWrap = $('#term-wrap');
const jumpBtn = $('#jump-btn');
const inlineInput = $('#inline-input');
const caret = $('#caret');
const statusEl = $('#statusbar');
const keybar = $('#keybar');

// ---------------------------------------------------------------- state
//
// 'inline' = autocorrect on: a native field on the terminal cursor, its edits replayed as keys.
// 'raw' = autocorrect off: keys straight to the terminal. Autocorrect is per device: Auto is
// off with a physical keyboard and, with an on-screen one, on while a coding agent has the
// session's terminal (typing.js). The primary pointer decides the keyboard (touchscreen
// laptops count as desktop), live. The top-bar switch sets it for the session on screen
// (session-choice.js: kept on this device across reloads), until it is switched back to what
// the setting gives or the setting changes.
const media = { coarse: matchMedia('(pointer: coarse)'), fine: matchMedia('(pointer: fine)'), hover: matchMedia('(hover: hover)') };
const physicalKeyboard = () => !media.coarse.matches && media.fine.matches && media.hover.matches;
const acSetting = () => settings.get('autocorrect');
const agentFollower = new AgentFollower();
let acChoices = new SessionChoices(null);
try { acChoices = new SessionChoices(localStorage); } catch {}
const settingMode = () => typingMode(acSetting(), physicalKeyboard(), agentFollower.key === currentKey ? agentFollower.state : null);
// A password prompt (echo off, as the host reports the tty) is always typed raw, so the
// password never sits in the inline field or the keyboard's suggestions.
const ttyWatch = new TtyWatch();
const TTY_SETTLE = 250; // ms after a line begins before the program's modes are trusted
let ttyTimer = 0;
let ttyPassword = false;
let ttyKey = null; // the session ttyWatch's reports are about
// The switch's own choice for the session on screen; before one is open, for the one about
// to be resumed, so the switch does not flip when it opens.
const sessionChoice = () => acChoices.get(currentKey ?? store.get('last', null));
const wantedMode = () => (ttyWatch.password && 'raw') || sessionChoice() || settingMode();
// The top-bar switch only exists where autocorrect can be on: not in Auto with a physical
// keyboard, unless the session has been switched on (then it is there to switch it back).
const acSwitchShown = () => !(isAuto(acSetting()) && physicalKeyboard()) || sessionChoice() === 'inline';
let currentKey = null; // the session on screen: its host and id (hosts.js sessionKey)
let mode = wantedMode();
// The switch set to `next` ('inline' | 'raw') for the session on screen, or null to follow
// the setting again: kept only when it differs from what the setting gives now.
function chooseForSession(next) {
  acChoices.choose(currentKey, next, settingMode(), findSession(currentKey)?.created ?? null);
}

// The connection to the session on screen.
let ws = null;
let wsGen = 0;
let retry = 0;
let retryTimer = null;
let ended = null;
let seeded = false;

// Sizing (see "sizing" and "several devices" below).
let lastSentSize = '';
let resizeTimer = null;
let sizeOwner = true;
let claimNext = false;
let baseCell = null;
let lastClaim = 0;

// Output not yet parsed by xterm, for flow control.
let pendingBytes = 0;
let flowPaused = false;
let seedHold = false; // the next frame is a seed: rebuild the scrollback rows once it's parsed

// ---------------------------------------------------------------- terminal

// The terminal's colours come from the theme (style.css tokens, theme.js): xterm draws with
// their values; the scrollback rows and the status strip name the tokens themselves, so they
// follow a change of theme with nothing rebuilt.
initTheme();
const THEME = terminalVars();

// The terminal font (term-font.js): the stack is kept in style.css (--term-font); the pack
// gives the weights and the line height.
const termFont = window.veratheonTermFont;
const termStack = () => getComputedStyle(document.documentElement).getPropertyValue('--term-font').trim() || 'monospace';
const fontOptions = (pack) => ({ fontFamily: termStack(), lineHeight: pack.lineHeight, fontWeight: pack.weight, fontWeightBold: pack.boldWeight });

const term = new Terminal({
  ...fontOptions(termFont.current),
  fontSize: settings.get('fontSize'),
  theme: terminalTheme(),
  cursorBlink: false,
  scrollback: 1000,
  allowProposedApi: true,
  macOptionIsMeta: true,
  macOptionClickForcesSelection: true, // Option-drag selects even when a program reads the mouse
  drawBoldTextInBrightColors: false,
  minimumContrastRatio: 1,
});
const fit = new FitAddon();
term.loadAddon(fit);
term.loadAddon(new Unicode11Addon());
term.unicode.activeVersion = '11';
term.loadAddon(new WebLinksAddon((ev, uri) => openWebUrl(uri, uri)));
// xterm's touch gestures register non-passive touchstart/touchmove listeners on the document,
// which would make every scroll wait for the main thread. Scrolling here is native (see
// history.js), so those listeners are never installed. xterm creates that handler only while
// open() builds the terminal (6.0 does not create it at all), and nothing adds such a
// listener after, so the filter is only in place for open() (test/browser/touch-listeners).
{
  const add = document.addEventListener;
  document.addEventListener = function (type, fn, opts) {
    if (/^touch/.test(type) && opts && typeof opts === 'object' && opts.passive === false) return;
    return add.call(this, type, fn, opts);
  };
}
try {
  term.open($('#term'));
} finally {
  delete document.addEventListener;
}
// xterm measures the cell once. If the font that actually resolves changes afterwards (a
// font still loading, or installed while open), measure again; scrollback rows follow.
// Glyphs the WebGL renderer drew before a face arrived (an italic face, fetched when italic
// text is first drawn) are dropped and drawn again.
function remeasureFont() {
  const cs = term._core?._charSizeService;
  if (!cs) return;
  const before = `${cs.width}x${cs.height}`;
  cs.measure();
  term.clearTextureAtlas();
  if (`${cs.width}x${cs.height}` !== before) { noteBaseCell(); resizeSoon(0); }
  term.refresh(0, term.rows - 1);
}
document.fonts?.ready.then(remeasureFont);
document.fonts?.addEventListener?.('loadingdone', remeasureFont);
// The icon font (style.css, "Veratheon Nerd Symbols") is fetched only when an icon is first on
// screen, which is after the WebGL renderer has drawn that icon without it and kept the
// drawing. When it arrives, the kept drawings are dropped and the screen drawn again. The
// scrollback and live rows are text and redraw by themselves. Cell size is not affected: the
// font covers only the private use areas, and xterm measures the cell with "W".
for (const face of document.fonts || []) {
  if (face.family.replace(/["']/g, '') !== 'Veratheon Nerd Symbols') continue;
  face.loaded.then(() => {
    term.clearTextureAtlas();
    term.refresh(0, term.rows - 1);
  }, () => {});
}

// The program's terminal is tmux, which already answered any query it sent. xterm.js must
// not answer again, or the replies would arrive at the program as typed input.
{
  const p = term.parser;
  const swallow = () => true;
  for (const id of [
    { final: 'c' }, { prefix: '>', final: 'c' }, { prefix: '=', final: 'c' }, // device attributes
    { final: 'n' }, { prefix: '?', final: 'n' }, // status / cursor position reports
    { intermediates: '$', final: 'p' }, { prefix: '?', intermediates: '$', final: 'p' }, // DECRQM
    { prefix: '>', final: 'q' }, // XTVERSION
    { prefix: '?', final: 'u' }, // keyboard protocol query
  ]) p.registerCsiHandler(id, swallow);
  p.registerDcsHandler({ intermediates: '$', final: 'q' }, swallow); // DECRQSS
  p.registerDcsHandler({ intermediates: '+', final: 'q' }, swallow); // XTGETTCAP
  for (const osc of [4, 10, 11, 12, 52]) p.registerOscHandler(osc, (d) => d.split(';').includes('?'));
}

// WebGL when it works; xterm's DOM renderer otherwise. A lost context falls back to the DOM
// renderer straight away and WebGL is retried a few times.
let renderer = 'dom';
let webglFailures = 0;
function loadWebgl() {
  try {
    const gl = new WebglAddon();
    gl.onContextLoss(() => {
      renderer = 'dom';
      gl.dispose();
      if (++webglFailures < 4) setTimeout(loadWebgl, 1000 * webglFailures);
    });
    term.loadAddon(gl);
    renderer = 'webgl';
  } catch (e) {
    renderer = 'dom';
    console.warn('WebGL renderer unavailable, using DOM renderer', e);
  }
  requestAnimationFrame(() => scrollback?.measure());
}
loadWebgl();

// A change of theme (theme.js) repaints the canvas in the new colours straight away, inside
// the change, so the reveal's new screen never shows the terminal in the old ones. The rows of
// text name the theme's tokens and follow by themselves. The program is told the new colours
// (tellColours), so one that asks for the background gets this device's answer.
onTheme(() => {
  term.options.theme = terminalTheme();
  try { term._core?._renderService?._renderRows?.(0, term.rows - 1); } catch { /* drawn on the next frame */ }
  tellColours();
});
bindToggle($('#theme-btn'));

// The bytes a key sends to the program on screen (keys.js), in its cursor-key mode.
const termKey = (key, mods = {}) => keySeq(key, { ...mods, appCursor: !!term.modes.applicationCursorKeysMode });

// ---------------------------------------------------------------- scrollback (native scroll)

const scrollback = new History({
  term, scroller, el: $('#history'), theme: THEME,
  onPinnedChange: () => updateJump(),
});
// The jump button slides up from its corner and fades in; slides back down as it goes.
function updateJump() { reveal(jumpBtn, !(scrollback.pinned || scrollback.hidden), JUMP_POSE); }
// Switching session cross-fades the old screen out over the new one (screen-switch.js).
const screenSwitch = createScreenSwitch({ term, history: scrollback, wrap: termWrap, scroller });
// The status line strip slides in and out; the session is resized once it has settled.
const strip = createStatusStrip({
  strip: statusEl, main: $('#main'), wrap: termWrap, scroller,
  pinned: () => scrollback.pinned, onSettled: () => resizeSoon(0),
});
// The sidebar on a wide screen (sidebar.js): collapsible and resizable. Made just below.
let sidebar = null;
// Where the sessions are (places.js). Made below, with the sidebar.
let places = null;
// Files panel (files.js): beside the terminal on a wide screen, over it on a phone.
const filesPanel = createFilesPanel({
  host: app,
  sessionUrl: (key) => { const r = sessionRef(key); return r ? r.host.url(r.host.sessionPath(r.sid)) : '/api/sessions/-'; },
  sessionHeaders: (key) => { const r = sessionRef(key); return r ? r.host.authHeaders() : {}; },
  sessionPath: (key) => findSession(key)?.path || '',
  toast: (text, ms) => toast(text, ms),
  onOpenChange: (open) => {
    $('#files-btn').setAttribute('aria-pressed', String(open));
    if (!open) restoreFocus();
    // The sidebar stops where it is going (both move the things on the terminal's edges), and
    // keeps to the width the window holds with the panel open.
    sidebar?.settle();
    sidebar?.apply();
  },
  // On a wide screen the panel slides in beside the terminal: these ride the terminal's edge
  // on its side with it, and the grid is resized once, when the room has settled. Not the
  // switch's fading copy of the old screen: it covers the terminal, which keeps still
  // meanwhile. On the right, the things anchored to the terminal's right edge; on the left
  // (the sessions at the right), those anchored to its left, the screen with them.
  followers: () => document.querySelectorAll(filesSide() === 'left'
    ? '#topbar > :not(.top-actions):not(#side-show-btn):not(#tabs-actions), #term-wrap > :not(#notice):not(.switch-ghost), #notice-body, #statusbar, #keybar'
    : '#topbar .top-actions, #topbar #side-show-btn, #term-wrap > :not(#scroller):not(#notice):not(.switch-ghost), #notice-body'),
  onRoomChange: () => sendResize(),
  side: () => filesSide(),
});
filesPanel.watchTerminal(term, () => currentKey, { onChecked: () => liveText?.updateHover() });
// The sidebar slides in and out from its side on a wide screen: what sits on the terminal's
// edge on that side rides with it (things whose place does not change are left alone), and the
// grid is resized once per settle and once per drag of its edge.
sidebar = createSidebar({
  panel: $('#sidebar'),
  hideBtn: $('#side-hide-btn'),
  showBtn: $('#side-show-btn'),
  isMac,
  narrow: narrowMq,
  followers: () => document.querySelectorAll(panelSide() === 'right'
    ? '#topbar .top-actions, #term-wrap > :not(#scroller):not(#notice):not(.switch-ghost), #notice-body, #files'
    : '#topbar > :not(.top-actions):not(#side-show-btn), #term-wrap > :not(#notice):not(.switch-ghost), #notice-body, #statusbar, #keybar, #files'),
  onRoomChange: () => sendResize(),
  side: () => panelSide(),
  strip: () => isStrip(),
  toggleStrip: () => places.toggleTabs(),
  showStrip: () => places.setTabsCollapsed(false),
  filesOpen: () => filesPanel.isOpen && !filesPanel.covering(),
  drawer: { open: () => openDrawer(), close: () => closeDrawer({ refocus: true }), isOpen: () => app.classList.contains('drawer-open') },
  onHide: () => closeMenu(),
  beforeMove: () => filesPanel.settleSlide(),
  onShowStart: () => relayoutList(),
  onResized: () => relayoutList(),
});
// Where the sessions are (places.js): the side panel at either side, or tabs at the top or
// bottom. Changing it moves things to their new places and fits the terminal once, at the end.
// The new-session button, theme switch and settings: in the sidebar's header, or in the bar
// with the tabs on a wide screen (on a phone they stay in the drawer the bar's toggle opens).
function placeHeadActions() {
  const actions = $('.side-actions');
  const home = isStrip() && !narrowMq.matches ? $('#tabs-actions') : $('.side-head');
  if (actions.parentElement !== home) home.append(actions);
  placeBarBrand();
}
// The app's name (in the sidebar's header, and in the bar with the sessions as tabs): drawn
// smaller where its room is short, as at the sidebar's narrowest, never cut off.
function fitBrand(brand) {
  const word = brand.querySelector('.name-word');
  if (!word || !word.isConnected) return;
  word.style.fontSize = '';
  const cs = getComputedStyle(brand);
  let room = brand.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0);
  if (!room) return;
  const mark = brand.querySelector('.brand-mark');
  if (mark && mark.offsetWidth) {
    const gap = parseFloat(cs.columnGap) || 7;
    room -= mark.offsetWidth + gap + 2;
  }
  if (room <= 0) return;
  const natural = word.getBoundingClientRect().width;
  if (natural <= room + 0.5) return;
  const size = parseFloat(getComputedStyle(word).fontSize) || 14;
  word.style.fontSize = `${Math.floor((size * room / natural) * 10) / 10}px`;
}
const fitBrands = () => document.querySelectorAll('.brand').forEach(fitBrand);
const brandRoom = new ResizeObserver((entries) => { for (const e of entries) fitBrand(e.target); });
document.querySelectorAll('.brand').forEach((b) => brandRoom.observe(b));
// The app's name with the sessions as tabs: after the tabs button on a wide screen; on a
// phone, the first thing in the tab strip, so it scrolls away with the tabs and leaves them
// the bar.
function placeBarBrand() {
  const brand = $('#bar-brand');
  if (narrowMq.matches) {
    if (brand.parentElement !== $('#tabs-scroll')) $('#tabs-scroll').prepend(brand);
  } else if (brand.parentElement !== $('#topbar')) {
    $('#tabs-btn').after(brand);
  }
  fitBrands();
}
places = createPlaces({
  narrow: narrowMq,
  bar: $('#topbar'),
  keys: isMac ? '⌘B' : 'Ctrl+Shift+B',
  sidebarOpen: () => !sidebar.collapsed,
  filesBeside: () => filesPanel.isOpen && !filesPanel.covering(),
  settle: () => { sidebar.settle(); filesPanel.settleSlide(); },
  apply: () => { closeMenu(); placeHeadActions(); syncDrawer(); sidebar.apply(); },
  onTabsChange: () => { renderSessions(); relayoutList(); },
  onSettled: () => { sendResize(); relayoutList(); },
  openDrawer: () => openDrawer(),
});
placeHeadActions();
// Across the breakpoint the tabs may come into view (folded away on a wide screen only).
narrowMq.addEventListener('change', () => { placeHeadActions(); renderSessions(); relayoutList(); });
// The live screen as selectable text over the canvas, so it selects like the scrollback.
const liveText = new LiveText({
  term, history: scrollback, el: $('#live-text'),
  pathKnown: (p) => (currentKey ? filesPanel.lookup(currentKey, p) : null),
  onHover: (link) => hoverNamed(link?.named ? link : null),
});
const termFind = createTerminalFind({
  termWrap,
  scroller,
  historyEl: $('#history'),
  liveEl: $('#live-text'),
  scrollback,
  term,
  onClose: () => focusForMode(),
});
const palette = createPalette({
  getSessions,
  currentKey: () => currentKey,
  hostList,
  multiHost,
  selectSession,
  quickNew,
  openNewSheet,
  openFiles: (key) => { if (key === currentKey) claimSize(); filesPanel.open(key); },
  openFind: () => { if (currentKey) termFind.open(termSelection() || ''); },
  toggleTheme: () => $('#theme-btn')?.click(),
  openSettings: () => $('#settings-btn')?.click(),
  openServer: () => $('#server-btn')?.click(),
  cloudBackUrl,
  noteFocus,
  restoreFocus,
});
jumpBtn.addEventListener('click', () => scrollback.toBottom());
// xterm's own viewport stays at the bottom: the native scroller does the scrolling.
term.onScroll(() => {
  const b = term.buffer.active;
  if (b.viewportY !== b.baseY) term.scrollToBottom();
});
$('#files-btn').addEventListener('click', () => { if (currentKey) filesPanel.toggle(currentKey); });

// ---------------------------------------------------------------- output + flow control

function checkFlow() {
  if (!flowPaused && pendingBytes > 4 << 20) { flowPaused = true; wsSend({ t: 'flow', pause: true }); }
  else if (flowPaused && pendingBytes < 512 << 10) { flowPaused = false; wsSend({ t: 'flow', pause: false }); }
}
// For a moment around a size change, output is held so a program's redraw is painted whole
// (redraw-hold.js).
const redraw = redrawHold((u8) => writeOut(u8));
function writeOut(u8) {
  if (redraw.take(u8)) return;
  const gen = wsGen;
  pendingBytes += u8.length;
  const seed = seedHold;
  seedHold = false;
  term.write(u8, () => {
    if (gen !== wsGen) return;
    pendingBytes = Math.max(0, pendingBytes - u8.length);
    checkFlow();
    if (seed) scrollback.release();
  });
  checkFlow();
}
// Size changes are queued behind earlier output so they land exactly between the bytes
// written for the old size and the bytes written for the new one.
function queueSize(cols, rows, owner) {
  const gen = wsGen;
  term.write('', () => {
    if (gen !== wsGen) return;
    if (term.cols !== cols || term.rows !== rows) term.resize(cols, rows);
    if (owner !== undefined) sizeOwner = owner !== false;
    if (fontAwaitSize) fontSettled();
    fitGrid();
  });
}

// ---------------------------------------------------------------- connection

// The connection dot cross-fades between its colours (stacked layers, style.css) and, while
// reconnecting, breathes out a gentle ring: a loop, played once at Reduced and not at all at
// Off. When the state moves on, the ring finishes the breath it is in and rests. The label
// beside it fades in, cross-fades to a new word, and leaves faster. "reconnecting…" waits a
// moment before it shows, like the notices, so a reconnect that succeeds at once only
// changes the dot's colour.
const connDot = $('#conn-dot');
const connLabel = $('#conn-label');
const LABEL_POSE = { from: { x: -4, scale: 1, opacity: 0 } };
let labelTimer = 0;
function setConn(state, label) {
  const reconnecting = state === 'connecting' && !!label;
  connDot.dataset.state = state;
  pulseDot(connDot, reconnecting);
  clearTimeout(labelTimer);
  if (reconnecting && !connLabel.textContent) { labelTimer = setTimeout(() => showConnLabel(label), NOTICE_DELAY); return; }
  showConnLabel(label);
}
function showConnLabel(label) {
  if (!label) {
    setTip(connLabel, null);
    reveal(connLabel, false, { ...LABEL_POSE, onDone: () => { connLabel.textContent = ''; } });
    return;
  }
  setTip(connLabel, label === 'unreachable' ? unreachableTip(localHost() || { name: 'this host' }) : null);
  if (connLabel.textContent && connLabel.textContent !== label && !connLabel.hidden) crossfade(connLabel, () => { connLabel.textContent = label; });
  else connLabel.textContent = label;
  reveal(connLabel, true, LABEL_POSE);
}

const switchLoader = $('#switch-loader');
const switchLoaderText = $('#switch-loader-text');
const SWITCH_LOADER_DELAY = 140;
const SEED_TIMEOUT_MS = 6000;
let switchLoaderTimer = 0;
let seedWatchdog = 0;

function startSwitchLoader(label, { immediate = false } = {}) {
  clearTimeout(switchLoaderTimer);
  const text = label || 'Switching…';
  switchLoaderText.textContent = text;
  const showNow = () => {
    if (seeded) return;
    termWrap.classList.add('loading');
    reveal(switchLoader, true, { from: { y: 4, scale: 0.96, opacity: 0 } });
  };
  if (immediate) showNow();
  else switchLoaderTimer = setTimeout(showNow, SWITCH_LOADER_DELAY);
}
function hideSwitchLoader() {
  clearTimeout(switchLoaderTimer);
  switchLoaderTimer = 0;
  termWrap.classList.remove('loading');
  reveal(switchLoader, false, { instant: true });
}
function clearSeedWatchdog() {
  clearTimeout(seedWatchdog);
  seedWatchdog = 0;
}

let wsOpening = false;

async function connect() {
  clearTimeout(retryTimer);
  retryTimer = null;
  clearSeedWatchdog();
  const ref = sessionRef(currentKey);
  if (!ref) return;
  if (wsOpening || (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING))) return;
  ended = null;
  hideNotice();
  const gen = ++wsGen;
  redraw.drop();
  const want = wantedSize();
  const sizing = settings.get('sizing') === 'never' ? '&sizing=never' : '';
  const claim = claimNext ? '&claim=hard' : '';
  claimNext = false;
  sizeOwner = true; // until the server says otherwise
  setConn('connecting', retry ? 'reconnecting…' : '');
  if (!seeded && retry > 0) startSwitchLoader('Reconnecting…', { immediate: true });
  wsOpening = true;
  let ticket = '';
  try {
    ticket = await ref.host.wsTicket();
  } catch {
    if (gen === wsGen) {
      wsOpening = false;
      scheduleReconnect(false);
    }
    return;
  }
  if (gen !== wsGen) return;
  wsOpening = false;
  // Straight to the session's own host, wherever the page came from.
  const sock = new WebSocket(ref.host.wsUrl(`/ws?s=${encodeURIComponent(ref.sid)}&cols=${want.cols}&rows=${want.rows}${sizing}${claim}`, ticket));
  sock.binaryType = 'arraybuffer';
  ws = sock;
  // A reconnect to the same session keeps the last report (a password prompt stays one).
  ttyWatch.reset({ keep: ttyKey === currentKey });
  if (ttyKey !== currentKey) ttyPassword = false;
  ttyKey = currentKey;
  lastSentSize = `${want.cols}x${want.rows}`;
  // If a socket hangs before delivering the initial seed (e.g. half-open mobile Tailscale
  // connection), close it so the normal reconnect loop recovers cleanly.
  let gotSeed = false;
  seedWatchdog = setTimeout(() => {
    if (gen === wsGen && ws === sock && !gotSeed) {
      try { sock.close(); } catch {}
    }
  }, SEED_TIMEOUT_MS);

  sock.onopen = () => {
    if (gen !== wsGen) return;
    flowPaused = false;
    // Text typed into the inline field while there was no connection is kept and sent once
    // the session's screen comes (the session is listening by then); otherwise tracking
    // starts on a fresh line.
    flushOnSeed = normalizeTerminalPunctuation(inlineInput.value.replace(/\n/g, '')) !== inlineShadow;
    if (!flushOnSeed) inlineReset();
    // Stay in 'connecting' until the fresh seed arrives so the bar never flashes green
    // while stale pixels or a half-open reconnect are still in flight.
    reportView();
    agent.connected();
  };
  sock.onmessage = (ev) => {
    if (gen !== wsGen) return;
    if (typeof ev.data !== 'string') { writeOut(new Uint8Array(ev.data)); return; }
    let msg;
    try { msg = JSON.parse(ev.data); } catch { return; }
    if (msg.t === 'seed') {
      gotSeed = true;
      retry = 0;
      clearSeedWatchdog();
      hideSwitchLoader();
      setConn('open');
      redraw.release();
      screenSwitch.beforeSeed(); // a switch: the old screen fades out over what is written now
      if (flushOnSeed) { flushOnSeed = false; inlineFlush(); }
      // The seed that follows starts with a full reset, so old content is replaced in
      // one write: no blank frame in between.
      seeded = true;
      seedHold = true;
      scrollback.hold();
      scrollback.setRemoteMeta({
        historyTotal: msg.historyTotal || 0,
        historyLoaded: msg.historyLoaded || 0,
        fetchHistory: async (before, limit) => {
          const r = await ref.host.api(ref.host.sessionPath(ref.sid, `/history?before=${before}&limit=${limit}`), { timeout: 8000 });
          return r.ok ? await r.json() : null;
        },
      });
      queueSize(msg.cols, msg.rows, msg.owner);
      refreshStatus(); // (not on open: the server only listens once the session is attached)
      tellColours();
    } else if (msg.t === 'size') {
      const resized = msg.cols !== term.cols || msg.rows !== term.rows;
      redraw.size(() => queueSize(msg.cols, msg.rows, msg.owner), resized);
    } else if (msg.t === 'tty') {
      if (ttyWatch.reply(msg)) followTty();
    } else if (msg.t === 'status') {
      showStatus(msg);
    } else if (msg.t === 'exit') {
      ended = msg.reason;
    } else if (msg.t === 'agent') {
      agent.handle(msg);
    } else if (msg.t === 'attention') {
      // Attention changed on this session's host (any of its sessions): re-read that host.
      refreshSessions(ref.host.id);
    }
  };
  sock.onclose = () => {
    if (gen !== wsGen) return;
    clearSeedWatchdog();
    redraw.release();
    ws = null;
    if (ended === 'ended' || ended === 'missing') {
      hideSwitchLoader();
      setConn('closed', '');
      showNotice(ended === 'ended' ? 'This session has ended.' : 'That session no longer exists.',
        ['New session', quickNew], ['Sessions', openDrawerOrFocusList]);
      store.set('last', null);
      refreshSessions(ref.host.id);
      return;
    }
    if (ended === 'detached') {
      hideSwitchLoader();
      setConn('closed', 'disconnected');
      showNotice('This view was disconnected from the session.', ['Reconnect', () => connect()], ['Sessions', openDrawerOrFocusList], { delay: NOTICE_DELAY });
      return;
    }
    seeded = false;
    scheduleReconnect(gotSeed);
  };
}

function scheduleReconnect(wasOpen) {
  if (wasOpen) retry = 0;
  retry++;
  const wait = Math.min(8000, 400 * 2 ** Math.min(retry - 1, 5)) * (0.8 + Math.random() * 0.4);
  const offline = navigator.onLine === false;
  setConn(offline ? 'closed' : 'connecting', offline ? 'offline' : 'reconnecting…');
  clearTimeout(retryTimer);
  retryTimer = setTimeout(connect, wait);
}

function disconnect() {
  wsGen++;
  wsOpening = false;
  seeded = false;
  seedHold = false;
  pendingBytes = 0;
  flowPaused = false;
  scrollback.release();
  clearTimeout(retryTimer);
  clearSeedWatchdog();
  if (ws) { try { ws.close(); } catch {} }
  ws = null;
}

function reconnectNow() {
  if (!currentKey || ended) return;
  if (wsOpening || (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING))) return;
  retry = Math.max(retry, 1);
  connect();
}

// The menu's Reconnect: drop the socket and start again. Asked for on this device, so it
// takes the size.
function reconnectFresh() {
  disconnect();
  ended = null;
  retry = 0;
  claimNext = true;
  connect();
}

window.addEventListener('online', reconnectNow);
window.addEventListener('offline', () => setConn('closed', 'offline'));

// The terminal's foreground and background, for tmux to give a program that asks (OSC 10 and
// 11, and whether the background is light or dark). A pane is shared by every device on it;
// the server tells tmux the colours of the device last attached, changed or typed on.
function tellColours() { wsSend({ t: 'colours', fg: token('--term-fg'), bg: token('--bg-term') }); }

function wsSend(obj) {
  if (obj.t === 'in' || obj.t === 'send') {
    scrollback.toBottom(); // typing shows the latest
    if (agentTyping) obj.a = 1; // an agent's draft, not the owner's typing
    else ownerKeyAt = Date.now();
  }
  if (!(ws && ws.readyState === WebSocket.OPEN)) return false;
  ws.send(JSON.stringify(obj));
  const by = obj.a ? 'agent' : 'owner';
  if (obj.t === 'in') line = nextLine(line, obj.d, by);
  else if (obj.t === 'send') line = nextLine(line, `${obj.text || ''}${obj.enter ? '\r' : ''}`, by);
  return true;
}
// Whether this view is on screen: a session looked at in a visible tab no longer wants you
// (the server clears its attention for every device). Repeated while visible, so a device
// that drops off without a word soon stops counting as looking.
function reportView() { wsSend({ t: 'view', visible: document.visibilityState === 'visible' }); }
setInterval(() => { if (document.visibilityState === 'visible') reportView(); }, 20000);
function wsSendBytes(str) {
  if (!(ws && ws.readyState === WebSocket.OPEN)) return false;
  scrollback.toBottom();
  const u8 = new Uint8Array(str.length);
  for (let i = 0; i < str.length; i++) u8[i] = str.charCodeAt(i) & 0xff;
  ownerKeyAt = Date.now();
  ws.send(u8);
  line = rawLine(line);
  return true;
}

// Show another session (by key: its host and id). explicit: the user picked this session (a
// tap), so this device takes the size. The old socket is closed first, whichever host it
// was on: its generation is retired, so nothing it still sends reaches this screen.
// inPlace: chosen for the user while they work in the list (the session they closed was the
// one on screen): the drawer stays open and the focus stays where it is.
function selectSession(key, { explicit = true, inPlace = false } = {}) {
  if (!inPlace) closeDrawer();
  hideNotice();
  if (key === currentKey && ws) { if (explicit) claimSize(); return; }
  // Cross-fade only from a live screen of another session: not at the first load, and not
  // from a session that has ended (its notice is the change of place). A switch whose screen
  // has not come yet still shows the one before, so the fade carries over to the next.
  screenSwitch.arm(!!currentKey && key !== currentKey && !ended && (seeded || screenSwitch.armed));
  claimNext = explicit;
  disconnect();
  currentKey = key;
  termFind.reset();
  ended = null;
  retry = 0;
  seeded = false;
  store.set('last', key);
  const ref = sessionRef(key);
  if (ref) store.set('lastHost', ref.host.id);
  const picked = findSession(key);
  if (picked && document.visibilityState === 'visible') picked.attention = null; // the server clears it on attach
  const switchName = picked ? labelsFor(picked).primary : '';
  startSwitchLoader(switchName ? `Switching to ${switchName}…` : 'Switching…');
  inlineReset();
  line = null; // unknown on the new session until something is sent there
  setAgentKeys([]); // the new session's own come from its host
  renderSessions(true);
  renderBuildBadges();
  applyStatusVisibility(); // before connecting, so the first size asked for leaves its room
  connect();
  followAgent();
  followAutocorrect({ whenIdle: true }); // the new session's own choice
  filesPanel.sessionChanged(key);
  if (!inPlace) restoreFocus();
}

// ---------------------------------------------------------------- sizing
//
// The server owns the grid size: we tell it how much room we have, it sizes the session
// and replies with the pane's real size. We only send when the size has settled (the
// on-screen keyboard animates through many sizes) and only when cols/rows changed.
//
// The on-screen keyboard doesn't count against the room (BUG-0012). The grid keeps the size
// it has with the keyboard down, so a program that draws rows under its prompt (an agent's
// status lines, a list of subagents) never has its prompt pushed off the top of a grid
// that the keyboard made short. While the keyboard is up the live screen is cut off below
// the cursor row instead (clipToCursor), so the row being typed on is what the view shows.

let kbHeight = 0;       // how much of the screen the on-screen keyboard covers (layoutViewport)
let kbAnimating = false;
let kbAnimTimer = 0;
let kbDownRoom = null;  // { w, h } scroller content size recorded while keyboard is closed
let fullViewportW = 0;  // last visualViewport width (reset fullViewportH on orientation/width change)
let fullViewportH = 0;  // tallest viewport height seen at fullViewportW (handles browsers that shrink innerHeight)
let lastVvH = -1;
let lastVvTop = -1;
let lastKbOpen = false;
let vpRaf = 0;

// The scroller's content box: the room, with the keyboard's height given back if asked.
function roomSize({ withKeyboard = false } = {}) {
  const cs = getComputedStyle(scroller);
  const w = scroller.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
  let h = scroller.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom);
  if (!withKeyboard) return { w, h };
  // While the virtual keyboard is open or animating at the same width, keep the exact
  // keyboard-down height so safe-area (--sab) changes and mid-slide heights never drift
  // by 1-2 rows and trigger a spurious tmux resize / SIGWINCH redraw.
  if ((kbHeight > 0 || kbAnimating) && kbDownRoom && Math.abs(kbDownRoom.w - w) <= 2) {
    return { w, h: kbDownRoom.h };
  }
  if (kbHeight === 0 && !kbAnimating && w > 0 && h > 0 && (!fullViewportH || lastVvH >= fullViewportH - 4)) {
    kbDownRoom = { w, h };
  }
  return { w, h: h + kbHeight };
}

// The room is the scroller's content box as it is with the keyboard down; a cell is
// xterm's measured cell.
function wantedSize() {
  noteBaseCell();
  const cell = baseCell; // the size this device asks for is always at its own font size
  if (!cell || !cell.width || !cell.height) return { cols: term.cols, rows: term.rows };
  const { w, h } = roomSize({ withKeyboard: true });
  return { cols: Math.max(10, Math.floor(w / cell.width)), rows: Math.max(4, Math.floor(h / cell.height)) };
}

function sendResize({ settled = false } = {}) {
  // The panel's edge is being dragged, the status strip is moving, or the virtual keyboard
  // is sliding in/out: wait until settled so nothing hitches or fires a spurious SIGWINCH.
  if (filesPanel.holdingRoom || strip.holdingRoom || sidebar?.holdingRoom || places?.holdingRoom) return;
  if (kbAnimating && !settled) return;
  // Another font was just picked: once the picking pauses (endFontSettle).
  if (fontSettling && !settled) return;
  const { cols, rows } = wantedSize();
  if (!seeded && !ws) {
    if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
    return;
  }
  const key = `${cols}x${rows}`;
  if (key === lastSentSize) return;
  if (!wsSend({ t: 'resize', cols, rows })) return;
  lastSentSize = key;
  if (sizeOwner) redraw.begin();
}

function resizeSoon(ms = 150) {
  if (kbAnimating) return;
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(sendResize, ms);
}
new ResizeObserver(() => {
  if (kbAnimating) return;
  resizeSoon();
}).observe(scroller);

function isStandaloneApp() {
  return !!window.matchMedia?.('(display-mode: standalone)').matches ||
    !!window.matchMedia?.('(display-mode: fullscreen)').matches ||
    window.navigator.standalone === true;
}

function hasFocusedInput() {
  const el = document.activeElement;
  return !!(el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.isContentEditable));
}

function isVirtualKeyboardDrop(vvW, vvH) {
  const layoutH = Math.max(window.innerHeight, document.documentElement.clientHeight || 0, app.clientHeight || 0);
  const layoutDiff = layoutH - vvH;
  if (layoutDiff > 140) return layoutDiff;
  // Defense in depth: on browsers/WebViews that still shrink window.innerHeight when a
  // virtual keyboard appears (ignoring interactive-widget=resizes-visual), detect a pure
  // vertical drop (>140px) on a touch device while width is unchanged and an input is focused.
  const coarse = isTouch();
  if (coarse && hasFocusedInput() && fullViewportW && Math.abs(fullViewportW - vvW) <= 2 && fullViewportH - vvH > 140) {
    return fullViewportH - vvH;
  }
  return 0;
}

function markKbAnimating() {
  kbAnimating = true;
  clearTimeout(kbAnimTimer);
  kbAnimTimer = setTimeout(() => {
    kbAnimating = false;
    keyboardChanged();
    if (kbHeight === 0) {
      // Refresh keyboard-down room once the keyboard has fully dismissed.
      kbDownRoom = null;
      roomSize({ withKeyboard: true });
    }
    resizeSoon(60);
  }, 320);
}

// Size the app to the visual viewport so the on-screen keyboard never covers the bars.
function applyViewport() {
  vpRaf = 0;
  const vv = window.visualViewport;
  if (!vv) return;
  const vvW = Math.round(vv.width);
  const vvH = Math.round(vv.height);
  const vvTop = Math.round(vv.offsetTop);

  const standalone = isStandaloneApp();
  const layoutH = Math.max(window.innerHeight, document.documentElement.clientHeight || 0, lastKbOpen ? 0 : (app.clientHeight || 0));
  const widthChanged = fullViewportW !== 0 && Math.abs(fullViewportW - vvW) > 2;
  if (widthChanged || !fullViewportW) {
    fullViewportW = vvW;
    fullViewportH = Math.max(layoutH, vvH);
    kbDownRoom = null;
  } else {
    const coarse = isTouch();
    if (!coarse || !hasFocusedInput()) {
      // Desktop or non-keyboard vertical window resize (e.g. Split View / Stage Manager):
      // always track current height cleanly instead of locking kb-open.
      fullViewportH = Math.max(layoutH, vvH);
    } else if (Math.max(layoutH, vvH) > fullViewportH) {
      fullViewportH = Math.max(layoutH, vvH);
    }
  }

  const kb = isVirtualKeyboardDrop(vvW, vvH);
  const kbOpen = kb > 140;
  const nextKbHeight = kbOpen ? Math.round(kb) : 0;
  // On iOS standalone PWA (black-translucent + viewport-fit=cover), visualViewport.height
  // and position: fixed inset: 0 both omit the top safe-area inset (~57pt) while the keyboard
  // is closed. Leave inline height/bottom unset when closed so CSS (100vh in standalone mode,
  // inset: 0 in browser tabs) owns full height cleanly.
  const appH = kbOpen ? vvH : Math.max(layoutH, vvH);
  const appTop = kbOpen ? vvTop : 0;
  const heightChanged = lastVvH !== -1 && appH !== lastVvH;

  if (appH === lastVvH && appTop === lastVvTop && kbOpen === lastKbOpen && nextKbHeight === kbHeight) {
    return;
  }

  // Record keyboard-down scroller room BEFORE shrinking #app for the keyboard.
  if (kbHeight === 0 && nextKbHeight > 0 && !kbDownRoom && scroller.clientWidth > 0) {
    roomSize({ withKeyboard: true });
  }

  const coarse = isTouch();
  const heightOnlyOnTouch = !widthChanged && heightChanged && (coarse || kbOpen || lastKbOpen || kbHeight > 0);
  if (heightOnlyOnTouch) markKbAnimating();

  const wasPinned = scrollback?.pinned && scrollback?.atBottom;
  lastVvH = appH;
  lastVvTop = appTop;
  lastKbOpen = kbOpen;
  const prevKb = kbHeight;
  kbHeight = nextKbHeight;

  app.style.height = kbOpen ? `${vvH}px` : '';
  app.style.bottom = kbOpen ? 'auto' : '';
  app.style.transform = appTop ? `translateY(${appTop}px)` : '';
  app.classList.toggle('kb-open', kbOpen);
  // Sheets lie outside #app: they keep to the visible area too (style.css .sheet-wrap).
  const rootStyle = document.documentElement.style;
  rootStyle.setProperty('--vv-h', kbOpen ? `${vvH}px` : (standalone ? '100vh' : '100%'));
  rootStyle.setProperty('--vv-top', `${appTop}px`);
  document.documentElement.classList.toggle('kb-open', kbOpen);

  if (kbHeight !== prevKb) {
    clipToCursor();
    if (!kbAnimating) requestAnimationFrame(keyboardChanged);
  }
  if (wasPinned) scrollback.toBottom();
  if (window.scrollY || window.scrollX) window.scrollTo(0, 0);
  unshift();
}

function layoutViewport() {
  if (!vpRaf) vpRaf = requestAnimationFrame(applyViewport);
}
// Nothing in the app scrolls sideways. iOS scrolls any ancestor (overflow: hidden too) to
// reveal a focused field's caret; the CSS leaves nothing to scroll, and should it still
// happen, this puts it back instead of leaving the terminal shifted until a reload (BUG-0009).
function unshift() {
  for (let e = inlineInput.parentElement; e; e = e.parentElement) if (e.scrollLeft) e.scrollLeft = 0;
}
if (window.visualViewport) {
  visualViewport.addEventListener('resize', layoutViewport);
  visualViewport.addEventListener('scroll', layoutViewport);
}
window.addEventListener('resize', layoutViewport);
applyViewport();

function applyFontSize(n) {
  baseCell = null;
  term.options.fontSize = n;
  noteBaseCell();
  fitGrid();
  requestAnimationFrame(() => scrollback.measure());
  resizeSoon(0);
}

// Another font (the Font setting), once its faces have come (term-font.js): drawn at once,
// everywhere. Its cell is another size, so the grid the session has is first fitted to the
// room in the new font (never larger than the font size, never clipped, as when another
// device owns the size), and the one resize goes out when the picking has paused
// (FONT_SETTLE). The grid then takes this device's size again.
const FONT_SETTLE = 600;
const FONT_WAIT = 800; // at load (boot)
let fontSettling = false;
let fontAwaitSize = false; // the resize after a font change has gone out
let settleTimer = 0;
function applyTermFont(pack) {
  termFont.apply(pack);
  // The stack is read back from style.css, now naming the new family.
  const base = settings.get('fontSize');
  fontSettling = true;
  fontAwaitSize = false;
  baseCell = null;
  Object.assign(term.options, { ...fontOptions(pack), fontSize: base });
  term.clearTextureAtlas();
  noteBaseCell();
  fitGrid();
  term.refresh(0, term.rows - 1);
  requestAnimationFrame(() => { scrollback.measure(); if (inlineOn()) placeInline(); });
  clearTimeout(settleTimer);
  settleTimer = setTimeout(endFontSettle, FONT_SETTLE);
}
function endFontSettle() {
  const want = wantedSize();
  sendResize({ settled: true });
  // Nothing to wait for (the grid is already this size, or there is no session): done now.
  // Otherwise when the session's new size comes (queueSize), or after a while regardless.
  if (!ws || !seeded || (term.cols === want.cols && term.rows === want.rows)) { fontSettled(); return; }
  fontAwaitSize = true;
  settleTimer = setTimeout(fontSettled, 1500);
}
function fontSettled() {
  clearTimeout(settleTimer);
  fontAwaitSize = false;
  if (!fontSettling) return;
  fontSettling = false;
  fitGrid();
}

// The Font setting changed: fetch the font (the screen keeps the old one meanwhile), then
// draw with it. Picks made while one loads: the last one wins.
let fontPickGen = 0;
function chooseTermFont(id) {
  const pack = termFont.resolve(id);
  const gen = ++fontPickGen;
  const slow = setTimeout(() => { if (gen === fontPickGen) fontLoading(pack.id); }, 150);
  termFont.load(pack).then(() => {
    if (gen !== fontPickGen) return;
    applyTermFont(pack);
  }, () => {
    if (gen === fontPickGen) toast(`${pack.name} could not be loaded`);
  }).finally(() => {
    clearTimeout(slow);
    if (gen === fontPickGen) fontLoading(null);
  });
}

// ---------------------------------------------------------------- several devices
//
// A session has one size: the device used most recently owns it (the server claims it
// for this device on explicit use, or on visibility when no other device is busy). When
// another device owns it, the grid is fitted to this screen by scaling the font, centred,
// and a chip offers to take the size back. The size this device *asks for* is always
// computed at its own font size (baseCell), so fitting never feeds back into resizing.

function noteBaseCell() {
  const cell = term._core?._renderService?.dimensions?.css?.cell;
  if (cell?.width && term.options.fontSize === settings.get('fontSize')) baseCell = { width: cell.width, height: cell.height };
}
const followSizing = () => settings.get('sizing') !== 'never';
const FIT_MIN = 4; // small, but a whole desktop grid fits a phone's width without sideways scrolling
function fitGrid() {
  const base = settings.get('fontSize');
  const foreign = !followSizing() || !sizeOwner;
  // Just after a font change the grid is fitted too, until its own size comes, but only ever
  // made smaller, and not centred: it is about to fill the room again.
  const fitting = foreign || fontSettling;
  let fs = base;
  if (fitting && baseCell) {
    const { w, h } = roomSize({ withKeyboard: true }); // the keyboard doesn't shrink the font
    const k = Math.min(w / (term.cols * baseCell.width), h / (term.rows * baseCell.height));
    const most = foreign ? Math.min(28, base * 2) : base;
    fs = Math.max(FIT_MIN, Math.min(most, Math.floor(base * k * 4) / 4));
    if (term.options.fontSize !== fs) term.options.fontSize = fs;
    // Cell sizes snap to device pixels: step down until the grid really fits the width.
    for (let i = 0; i < 12 && fs > FIT_MIN; i++) {
      const cell = term._core?._renderService?.dimensions?.css?.cell;
      if (!cell || term.cols * cell.width <= w + 0.5) break;
      fs -= 0.25;
      term.options.fontSize = fs;
    }
    const cell = term._core?._renderService?.dimensions?.css?.cell;
    const pad = cell && foreign ? Math.max(0, Math.floor((w - term.cols * cell.width) / 2)) : 0;
    scroller.style.setProperty('--fit-pad', `${pad}px`);
  } else {
    if (term.options.fontSize !== base) term.options.fontSize = base;
    scroller.style.setProperty('--fit-pad', '0px');
  }
  app.classList.toggle('size-foreign', foreign);
  // The chip slides down from the top edge it sits on, and back up.
  reveal($('#size-chip'), !!(followSizing() && !sizeOwner && ws), SIZE_CHIP_POSE);
  if (inlineOn()) requestAnimationFrame(placeInline);
  clipSoon();
}
new ResizeObserver(() => {
  if (kbAnimating) return;
  if (!sizeOwner || !followSizing()) fitGrid();
}).observe(scroller);

// While the keyboard is up the grid is taller than the view. The live screen is cut off
// just below the cursor row (but never shorter than the view), so the bottom of the
// scroller, where a pinned view sits, is the row being typed on, and the rows under it are
// the ones hidden. A reader scrolled up stays where they are; typing brings them back
// (wsSend), to the cursor row.
const termBox = $('#term');
let clipRaf = 0;
// The keyboard came up or went down: the grid's size doesn't change, only what is shown
// (and, fitting another device's size, the font stays as it was).
function keyboardChanged() {
  if (!followSizing() || !sizeOwner) fitGrid();
  clipSoon();
}
function clipSoon() {
  if (!clipRaf) clipRaf = requestAnimationFrame(() => { clipRaf = 0; clipToCursor(); });
}
function clipToCursor() {
  const screen = term.element?.querySelector('.xterm-screen');
  const ch = screen && screen.offsetHeight / term.rows;
  let height = '';
  if (kbHeight && ch) {
    const y0 = term.element.offsetTop + screen.offsetTop;
    const viewRows = Math.floor(roomSize().h / ch);
    const buf = term.buffer.active;
    const cursorY = buf.cursorY;
    // Keep compact footer rows below the cursor visible (e.g., an agent TUI's prompt
    // border and bottom status line), while capping how many rows below the cursor we
    // include so a tall panel or editor buffer below the cursor never pushes the cursor
    // off the top of the reduced keyboard-open viewport.
    let lastContent = cursorY;
    for (let y = term.rows - 1; y > cursorY; y--) {
      const line = buf.getLine(buf.baseY + y);
      if (line && line.translateToString(true).length > 0) {
        lastContent = y;
        break;
      }
    }
    const maxBelow = Math.max(0, Math.min(6, viewRows - 4));
    const tail = Math.min(lastContent - cursorY, maxBelow);
    const show = Math.min(term.rows, Math.max(cursorY + 1 + tail, viewRows));
    if (show < term.rows) height = `${Math.ceil(y0 + show * ch)}px`;
  }
  if (termBox.style.height === height) return;
  termBox.style.height = height;
  termBox.classList.toggle('clipped', !!height);
  if (scrollback.pinned) scrollback.toBottom();
}
term.onWriteParsed(clipSoon);
term.onResize(clipSoon);

// Claim the size for this device: explicit use claims outright; becoming visible claims
// only if no other device has been busy for a few seconds (the server checks).
function claimSize({ soft = false } = {}) {
  if (!followSizing() || sizeOwner) return;
  if (Date.now() - lastClaim < 800) return;
  lastClaim = Date.now();
  wsSend({ t: 'claim', soft });
}
$('#size-chip-use').addEventListener('click', () => claimSize());
window.addEventListener('focus', () => claimSize({ soft: true }));

// Take the size and wait until the session has this device's width, for things read at the
// pane's width (the select-text view). Gives up after a moment so nothing hangs on it; with
// "Never resize from this device" it takes nothing.
function takeSize(ms = 1500) {
  const mine = () => sizeOwner && term.cols === wantedSize().cols;
  if (!followSizing() || !ws || mine()) return Promise.resolve();
  claimSize();
  const t0 = Date.now();
  return new Promise((resolve) => {
    const check = () => {
      if (mine()) setTimeout(resolve, 300); // a program redraws for its new width
      else if (Date.now() - t0 > ms) resolve();
      else setTimeout(check, 50);
    };
    check();
  });
}

// ---------------------------------------------------------------- input mode and focus

const inlineOn = () => mode === 'inline';
let modeApplied = false; // the first time, at the first drawing: at once

// The switch fades in and out as the device's input changes (and with the session, where it
// has its own choice); the files button beside it slides over. At the first drawing it is set
// at once (motion-boot.js decided it already).
function showAcSwitch() {
  revealInRow($('#mode-btn'), acSwitchShown(), AC_POSE, modeApplied && document.visibilityState === 'visible');
  modeApplied = true;
  document.documentElement.removeAttribute('data-ac-switch');
}
function applyMode() {
  app.classList.toggle('mode-inline', mode === 'inline');
  app.classList.toggle('mode-raw', mode === 'raw');
  const btn = $('#mode-btn');
  showAcSwitch();
  btn.setAttribute('aria-checked', String(mode === 'inline'));
  btn.title = mode === 'inline'
    ? 'Autocorrect on: you type at the terminal cursor, and corrections are replayed as edits. Tap to turn off.'
    : 'Autocorrect off: keys go straight to the terminal. Tap to turn on.';
  inlineReset();
  setCaretFocus(document.activeElement === inlineInput);
  resizeSoon();
}
// Where keystrokes should land right now.
function focusForMode() {
  if (mode === 'raw') term.focus();
  else inlineInput.focus({ preventScroll: true });
}
function setMode(m, { focus = true } = {}) {
  mode = m;
  applyMode();
  if (focus) focusForMode();
}
// Every button answers a press at once (press.js).
initPress();
// Buttons never take focus: whatever had the caret (inline field or terminal) keeps it, so
// the phone keyboard doesn't flicker and keystrokes never land on a button.
for (const ev of ['pointerdown', 'mousedown']) {
  document.addEventListener(ev, (e) => { if (e.target.closest?.('button')) e.preventDefault(); });
}
// The quick switch: for the session on screen only, whatever the setting (switched back to
// what the setting gives, it follows the setting again).
$('#mode-btn').addEventListener('click', () => {
  const next = mode === 'inline' ? 'raw' : 'inline';
  chooseForSession(next);
  setMode(next);
});
// Follow the setting and the device (e.g. an iPad that gains a trackpad), keeping the caret
// wherever it was: if it was in one of our inputs it moves to the new mode's input. When an
// agent starts or exits (whenIdle), never in the middle of a line: it waits until the line is
// sent or emptied, or with autocorrect off until typing pauses.
let followTimer = 0;
function followAutocorrect({ whenIdle = false } = {}) {
  clearTimeout(followTimer);
  const m = wantedMode();
  if (m === mode) { if (!whenIdle) applyMode(); else showAcSwitch(); return; }
  if (whenIdle && !typingIdle()) {
    followTimer = setTimeout(() => followAutocorrect({ whenIdle: true }), 500);
    return;
  }
  const a = document.activeElement;
  const hadCaret = !!a && (a === inlineInput || a.classList?.contains('xterm-helper-textarea'));
  setMode(m, { focus: hadCaret });
}
let lastRawKeyAt = -Infinity; // no key yet: idle from the start, not for 1.5 s after load
const typingIdle = () => (mode === 'inline'
  ? !inlineShadow && !inlineInput.value
  : performance.now() - lastRawKeyAt > 1500);
// The session on screen as the session list last reported it: whether an agent has it.
function followAgent() {
  const s = findSession(currentKey);
  agentFollower.update(currentKey, s ? agentInCharge(s) : null, performance.now(), s?.command || '');
}
for (const mq of Object.values(media)) mq.addEventListener('change', () => { followAutocorrect(); refreshSettings(); });

// Remember whether the keyboard was up when an overlay opened, and put focus back after.
let hadKeyboard = false;
function noteFocus() {
  const a = document.activeElement;
  hadKeyboard = !!a && (a === inlineInput || a.classList?.contains('xterm-helper-textarea'));
}
function restoreFocus(force = false) {
  if (force || hadKeyboard || !isTouch()) focusForMode();
  hadKeyboard = false;
}

// ---------------------------------------------------------------- input: raw

let ctrlArmed = false; // the key bar's Ctrl: applies to the next key
function setCtrl(on) {
  ctrlArmed = on;
  $('#ctrl-key').classList.toggle('on', on);
}

// xterm.js sends bare CR for Shift+Enter (ignoring Shift, which submits prompts in agents and
// shells) and would turn Ctrl+V into ^V off a Mac. Alt/Option+Enter stays xterm's (ESC CR).
term.attachCustomKeyEventHandler((e) => {
  if (isPasteShortcut(e)) return false;
  if (!e.isComposing && !ctrlArmed && e.key === 'Enter' && e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
    if (e.type === 'keydown') {
      e.preventDefault();
      lastRawKeyAt = performance.now();
      insertLineBreak();
      return false;
    }
    if (e.type === 'keypress') {
      e.preventDefault();
      return false;
    }
  }
  return true;
});

term.onData((data) => {
  lastRawKeyAt = performance.now();
  if (data.length <= 4 && !data.startsWith('\x1b') && /[\u2018-\u201F]/.test(data)) {
    data = normalizeTerminalPunctuation(data);
  }
  if (ctrlArmed) {
    const c = ctrlify(data);
    setCtrl(false);
    if (c != null) data = c;
  }
  wsSend({ t: 'in', d: data });
});
term.onBinary((data) => wsSendBytes(data));

// A key that isn't plain text moves the terminal's cursor or line in ways we can't track,
// so forget the mirrored inline text: later corrections can't reach back past it.
function sendKeySeq(seq) {
  inlineReset();
  wsSend({ t: 'in', d: seq });
}

// ---------------------------------------------------------------- input: inline

let inlineShadow = ''; // what we've already typed into the terminal from the inline field
let flushOnSeed = false; // the field holds text typed while disconnected, to send on reconnect
let inlineLineAt = 0; // when the current line of tracking began
let caretFocused = false;
let caretTimer = 0;
function inlineReset() {
  inlineShadow = '';
  inlineLineAt = performance.now();
  if (inlineInput.value) inlineInput.value = '';
  if (inlineOn()) askTtySoon();
}
// Whether the program has a line editor, or the tty's line discipline collects the line
// (inline.js TtyWatch): asked a moment after each line begins, and with every session list.
function askTty() {
  if (ws && ws.readyState === WebSocket.OPEN) wsSend(ttyWatch.ask(performance.now()));
}
function askTtySoon() {
  clearTimeout(ttyTimer);
  ttyTimer = setTimeout(askTty, TTY_SETTLE);
}
function followTty() {
  if (ttyWatch.password === ttyPassword) return;
  ttyPassword = ttyWatch.password;
  // Into a password: at once (what was typed is sent; the field is cleared). Out: between lines.
  followAutocorrect({ whenIdle: !ttyPassword });
}
// Send from the inline field. With no connection nothing is sent and the field keeps its
// text (what was sent is still inlineShadow), so the next edit after reconnecting sends
// the rest; a reconnect reseeds the screen and starts a fresh line anyway.
function inlineSend(d) {
  if (wsSend({ t: 'in', d })) return true;
  setConn($('#conn-dot').dataset.state, 'not connected');
  // Typing into a view that was disconnected is asking for it back, as its notice's Reconnect.
  if (ended === 'detached' && currentKey) connect(); else reconnectNow();
  return false;
}
// Which program is reading the line. The session list (polled every 2 s anyway) reports the
// pane's foreground program: tmux's pane_current_command, the name of the process group that
// owns the terminal (zsh, bash, …), plus any agent found in the pane's process tree.
const fg = { id: null, key: null, asOf: 0 };
function noteForeground(asOf) {
  const key = editorKey(findSession(currentKey));
  // Another program now: what we mirrored was typed to the old one, so stop tracking it.
  if (fg.id === currentKey && fg.key && key && key !== fg.key) inlineReset();
  Object.assign(fg, { id: currentKey, key, asOf });
  followAgent();
  followAutocorrect({ whenIdle: true });
  if (inlineOn() || ttyWatch.password) askTty();
}
const fgSure = () => fg.id === currentKey && editorKnown(fg.key, fg.asOf, inlineLineAt);
// The inline field and its caret live inside #term, so they scroll with the live screen.
function placeInline() {
  if (!inlineOn()) { caret.hidden = true; return; }
  const screen = term.element?.querySelector('.xterm-screen');
  if (!screen) return;
  const cell = term._core?._renderService?.dimensions?.css?.cell;
  const cw = cell?.width || screen.offsetWidth / term.cols;
  const ch = cell?.height || screen.offsetHeight / term.rows;
  const b = term.buffer.active;
  const x0 = term.element.offsetLeft + screen.offsetLeft;
  const y0 = term.element.offsetTop + screen.offsetTop;
  const cx = Math.min(b.cursorX, term.cols - 1); // pending wrap: xterm parks it past the edge
  const x = x0 + cx * cw;
  const y = y0 + b.cursorY * ch;
  // The field stays inside the grid even in the last columns (a 40px minimum still leaves
  // room for the keyboard's suggestions): ending past the edge would make room to scroll
  // sideways (BUG-0009). Only the drawn caret marks the cursor, so the field can sit a little left.
  const right = x0 + term.cols * cw;
  const w = Math.min(Math.max(40, right - x), right - x0);
  inlineInput.style.left = `${Math.round(Math.min(x, right - w))}px`;
  inlineInput.style.top = `${Math.round(y)}px`;
  inlineInput.style.height = `${Math.max(16, Math.round(ch))}px`;
  inlineInput.style.width = `${Math.floor(w)}px`;
  caret.style.transform = `translate(${x}px, ${y}px)`;
  caret.style.height = `${ch}px`;
  caret.hidden = !caretFocused;
}
// A visible caret at the terminal cursor while the inline field has focus. xterm thinks it
// is unfocused then, so its own (hollow) cursor is turned off to avoid a double cursor.
function setCaretFocus(on) {
  caretFocused = on && inlineOn();
  term.options.cursorInactiveStyle = caretFocused ? 'none' : 'outline';
  placeInline();
  if (!caretFocused) caret.hidden = true;
}
// Steady right after a keystroke, like a native caret; blinking again once typing pauses.
function caretActivity() {
  caret.classList.add('steady');
  clearTimeout(caretTimer);
  caretTimer = setTimeout(() => caret.classList.remove('steady'), 600);
}
inlineInput.addEventListener('focus', () => { setCaretFocus(true); unshift(); requestAnimationFrame(unshift); });
inlineInput.addEventListener('blur', () => { setCaretFocus(false); unshift(); });
term.onCursorMove(() => { if (inlineOn()) { placeInline(); if (caretFocused) caretActivity(); } });
term.onRender(() => { if (inlineOn()) placeInline(); });
term.onResize(() => { if (inlineOn()) requestAnimationFrame(placeInline); });

const INLINE_KEYS = new Set(['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Escape', 'Tab']);
inlineInput.addEventListener('keydown', (e) => {
  if (e.isComposing) return;
  // Sent with their modifiers (Ctrl+Left is a word left); like any key that moves the
  // program's cursor, they start a fresh line of tracking. Cmd+arrow stays the field's.
  if (INLINE_KEYS.has(e.key) && !e.metaKey && (!e.altKey || e.key.startsWith('Arrow'))) {
    e.preventDefault();
    sendKeySeq(termKey(e.key, { shift: e.shiftKey, alt: e.altKey, ctrl: e.ctrlKey }));
    return;
  }
  const c = ctrlChord(e);
  if (c != null) { e.preventDefault(); sendKeySeq(c); return; }
  // Shift+Enter or Option/Alt+Enter on a hardware keyboard: a line break, not Enter.
  if (e.key === 'Enter' && (e.shiftKey || e.altKey) && !e.metaKey && !e.ctrlKey) {
    e.preventDefault();
    insertLineBreak();
    return;
  }
  if (e.key === 'Backspace' && !inlineInput.value) {
    e.preventDefault();
    inlineSend(termKey('Backspace'));
  }
});
inlineInput.addEventListener('beforeinput', (e) => {
  if (ctrlArmed && e.inputType === 'insertText' && e.data && e.data.length === 1) {
    const c = ctrlify(e.data);
    setCtrl(false);
    if (c != null) { e.preventDefault(); sendKeySeq(c); return; }
  }
  if ((e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph') && !e.isComposing) {
    e.preventDefault();
    if (inlineSend('\r')) inlineReset();
    return;
  }
  // Backspace with nothing of ours left still reaches the terminal (mobile keyboards
  // don't always send a usable keydown).
  if (e.inputType === 'deleteContentBackward' && !inlineInput.value) {
    e.preventDefault();
    inlineSend('\x7f');
  }
});
// A paste into the field goes the way every paste goes (routePaste): lines and all.
inlineInput.addEventListener('paste', (e) => {
  const text = e.clipboardData?.getData('text/plain');
  if (text == null) return; // let it land in the field; 'input' picks it up
  e.preventDefault();
  routePaste(text);
});
// Every change (typing, autocorrect, dictation interim results, paste) is replayed as an edit.
inlineInput.addEventListener('input', () => {
  caretActivity();
  unshift();
  if (!flushOnSeed) inlineFlush(); // reconnecting: it all goes when the screen comes
});
// Send what the field holds beyond what was already sent. False if there was nothing to send
// or it could not be sent.
function inlineFlush() {
  const next = normalizeTerminalPunctuation(inlineInput.value.replace(/\n/g, ''));
  if (next === inlineShadow) return false;
  // Cursor moves count what the program's line editor counts (inline.js).
  const units = editorUnits(findSession(currentKey));
  const tty = ttyWatch.view(performance.now(), inlineLineAt + TTY_SETTLE - 50);
  const keys = planLineEdit(inlineShadow, next, { units, sure: fgSure(), tty });
  if (keys == null) { inlineReset(); return false; } // unsure who's listening: drop it, don't misplace it
  if (keys && !inlineSend(keys)) return false;
  inlineShadow = next;
  return true;
}

// ---------------------------------------------------------------- line breaks
//
// Shift+Enter (in raw mode, the inline field, or unfocused) and the keybar ⇧⏎ key insert a
// line break without submitting:
//  - Coding agents (Antigravity, Claude Code, Codex, Gemini CLI, …) all take ESC CR
//    (Alt+Enter) as a prompt newline, whereas some ignore a bare bracketed-paste CR.
//  - Shells and editors with bracketed paste on (zsh, bash, vim) take a pasted CR as a
//    literal line break without leaving insert mode or executing.
//  - Programs with neither have no line break: Enter is the only line ending.

function insertLineBreak() {
  const inAgent = agentFollower.key === currentKey
    ? agentFollower.state === true
    : agentInCharge(findSession(currentKey)) === true;
  if (inAgent) {
    sendKeySeq('\x1b\r');
    return;
  }
  if (!term.modes.bracketedPasteMode) {
    toast('This program has no line break: Enter runs what you typed.');
    return;
  }
  sendKeySeq('\x1b[200~\r\x1b[201~');
}

// ---------------------------------------------------------------- key bar

// data-key -> the key it stands for (keys.js knows the bytes).
const KEYBAR = {
  esc: ['Escape'], tab: ['Tab'], stab: ['Tab', true], enter: ['Enter'],
  up: ['ArrowUp'], down: ['ArrowDown'], right: ['ArrowRight'], left: ['ArrowLeft'],
  pgup: ['PageUp'], pgdn: ['PageDown'],
};

function pressKey(name) {
  if (name.startsWith('agent:')) { pressAgentKey(agentKeys[Number(name.slice(6))]); return; }
  if (name === 'ctrl') { setCtrl(!ctrlArmed); return; }
  if (name === 'paste') { doPaste(); return; }
  if (name === 'image') { pickImages(); return; }
  if (name === 'newline') { insertLineBreak(); return; }
  const ctrl = ctrlArmed;
  if (ctrl) setCtrl(false);
  let seq = null;
  if (name === 'ctrlc' || name === 'ctrld') seq = ctrlify(name[4]);
  else if (KEYBAR[name]) seq = termKey(KEYBAR[name][0], { shift: !!KEYBAR[name][1], ctrl });
  if (seq) sendKeySeq(seq);
}

// Keys an agent added for this session (input op=keys): text, then a key, each a tap's worth.
let agentKeys = [];
const AGENT_KEY = { Enter: 'Enter', Escape: 'Escape', Tab: 'Tab', Backspace: 'Backspace', Up: 'ArrowUp', Down: 'ArrowDown', Left: 'ArrowLeft', Right: 'ArrowRight' };
function setAgentKeys(keys) {
  // A key whose whole text cannot be shown is never offered (BUG-0021): the host refuses
  // one, and this checks again for a host that did not.
  agentKeys = keys.filter((k) => !k.text || agentKeyTextShowable(k.text)).slice(0, 4);
  const row = keybar.querySelector('.keys');
  for (const b of row.querySelectorAll('.agent-key')) b.remove();
  agentKeys.forEach((k, i) => {
    const b = document.createElement('button');
    b.className = 'agent-key';
    b.dataset.key = `agent:${i}`;
    // What it sends, on the key itself (a title does not show on a phone).
    const sends = agentKeySends(k);
    b.append(document.createTextNode(k.label), Object.assign(document.createElement('small'), { textContent: sends }));
    b.title = `From an agent: sends ${sends}`;
    b.setAttribute('aria-label', `${k.label}, from an agent: sends ${sends}`);
    row.insertBefore(b, row.children[i]);
  });
}
const AGENT_KEY_SIGN = { Enter: '⏎', Escape: 'Esc', Tab: '⇥', Up: '↑', Down: '↓', Left: '←', Right: '→', Backspace: '⌫' };
// The same rule as the host's (agent-api.js keyTextShowable).
const AGENT_KEY_TEXT_MAX = 12;
function agentKeyTextShowable(text) {
  return typeof text === 'string' && [...text].length <= AGENT_KEY_TEXT_MAX && text === text.trim()
    && !/[\p{C}\p{M}\p{Default_Ignorable_Code_Point}]|(?! )\p{Z}/u.test(text);
}
// What a key sends, all of it: each space shown as ␣, so none can hide.
function agentKeySends(k) {
  const text = k.text ? k.text.replace(/ /g, '\u2423') : '';
  const key = !k.key ? '' : (k.key.startsWith('C-') && k.key.length >= 3) ? `Ctrl+${k.key[2].toUpperCase()}` : AGENT_KEY_SIGN[k.key] || k.key;
  return [text, key].filter(Boolean).join(' ');
}
function pressAgentKey(k) {
  if (!k) return;
  let seq = k.text || '';
  if (k.key) seq += (k.key.startsWith('C-') && k.key.length >= 3) ? ctrlify(k.key[2]) : termKey(AGENT_KEY[k.key]) || '';
  if (seq) sendKeySeq(seq);
}

let held = null;
function releaseHeld(fire) {
  if (!held) return;
  const h = held;
  held = null;
  clearTimeout(h.timer);
  clearInterval(h.interval);
  h.btn.classList.remove('pressed');
  if (fire && !h.repeated) pressKey(h.name);
}
keybar.addEventListener('pointerdown', (e) => {
  const btn = e.target.closest('button[data-key]');
  if (!btn) return;
  e.preventDefault(); // keep focus (and the on-screen keyboard) where it is
  releaseHeld(false);
  haptic();
  held = { btn, name: btn.dataset.key, repeated: false, timer: 0, interval: 0, x: e.clientX, y: e.clientY };
  btn.classList.add('pressed');
  if (btn.hasAttribute('data-repeat')) {
    const h = held;
    h.timer = setTimeout(() => {
      h.repeated = true;
      pressKey(h.name);
      h.interval = setInterval(() => pressKey(h.name), 70);
    }, 380);
  }
});
keybar.addEventListener('pointermove', (e) => {
  if (held && Math.hypot(e.clientX - held.x, e.clientY - held.y) > 10) releaseHeld(false);
});
keybar.addEventListener('pointerup', (e) => { if (held) { e.preventDefault(); releaseHeld(true); } });
keybar.addEventListener('pointercancel', () => releaseHeld(false));
keybar.addEventListener('pointerleave', () => releaseHeld(false));
keybar.addEventListener('mousedown', (e) => e.preventDefault());
keybar.addEventListener('contextmenu', (e) => e.preventDefault());
// Fade the key bar's edges where more keys lie off-screen.
function updateKeybarEdges() {
  const more = keybar.scrollWidth > keybar.clientWidth + 1;
  keybar.classList.toggle('more-start', more && keybar.scrollLeft > 1);
  keybar.classList.toggle('more-end', more && keybar.scrollLeft + keybar.clientWidth < keybar.scrollWidth - 1);
}
keybar.addEventListener('scroll', updateKeybarEdges, { passive: true });
new ResizeObserver(updateKeybarEdges).observe(keybar);
requestAnimationFrame(updateKeybarEdges);

// ---------------------------------------------------------------- keys with nothing focused

const overlayOpen = () => newSheetOpen() || settingsOpen() || textView.open || serverPageOpen() ||
  palette.isOpen() || termFind.isOpen() ||
  !$('#ask')?.hidden || app.classList.contains('drawer-open') || filesPanel.covering();
const LOOSE_KEYS = new Set(['Enter', 'Backspace', 'Tab', 'ArrowUp', 'ArrowDown', 'ArrowRight', 'ArrowLeft']);

// Nothing focused (after selecting text, say): keys go where they would have gone. Capture
// phase on window: runs before xterm or the inline field see the key. (The copy shortcuts are
// clipboard.js's.)
window.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.isComposing) return;
  if (overlayOpen() || !currentKey) return;
  const a = document.activeElement;
  if (a && a !== document.body) return;
  const k = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (k === 'v' && !e.altKey && (isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey)) {
    focusForMode(); // the browser then pastes into the focused field
    return;
  }
  if (e.metaKey) return;
  // Shift+Enter inserts a line break rather than submitting (same as raw & inline modes).
  if (e.key === 'Enter' && e.shiftKey && !e.altKey && !e.ctrlKey) {
    e.preventDefault();
    focusForMode();
    lastRawKeyAt = performance.now();
    insertLineBreak();
    return;
  }
  // With its modifiers, as the field would have sent it (Shift+Tab is back-tab, Ctrl+Left a
  // word left), in either typing mode.
  if (LOOSE_KEYS.has(e.key)) {
    e.preventDefault();
    focusForMode();
    sendKeySeq(termKey(e.key, { shift: e.shiftKey, alt: e.altKey, ctrl: e.ctrlKey }));
    return;
  }
  if (e.ctrlKey || e.altKey) return;
  if (e.key.length === 1) focusForMode(); // the character lands in the field
}, true);

// ---------------------------------------------------------------- session hotkeys

// Alt+1 … Alt+9 (the Session hotkeys setting; session-hotkeys.js) open the session at that
// place in the list, from the terminal, the inline field or the list itself. Taken whole:
// nothing of the key reaches the terminal, the field or the input method, and a number with
// no session does nothing. They stand back, and the key goes on as usual, by the same rules
// as other keys and an agent's switching (ownerBusy): while a sheet or the text view is up, a
// row's menu or its confirmation is open, the focus is in a dialog or an
// agent's card, or in the files panel with unsaved edits.
function hotkeyBlocked() {
  if (newSheetOpen() || settingsOpen() || textView.open || serverPageOpen() || menuOpen() || palette.isOpen() || filesPanel.covering()) return true;
  const a = document.activeElement;
  if (a?.closest?.('.sheet, .sheet-wrap, .agent-card, .palette-wrap, #find-bar, [role="dialog"], [role="alertdialog"]')) return true;
  return !!(filesPanel.dirty && a && filesPanel.el?.contains(a));
}
let hotkeyUp = ''; // the digit whose keydown was taken: its keyup goes too
window.addEventListener('keydown', (e) => {
  const hit = matchHotkey(e, settings.get('sessionKeys'));
  if (!hit || hotkeyBlocked()) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  hotkeyUp = e.code;
  if (hit.repeat) return;
  const key = hotkeySession(hit.n);
  if (key) selectSession(key);
}, true);
window.addEventListener('keyup', (e) => {
  if (!hotkeyUp || e.code !== hotkeyUp) return;
  hotkeyUp = '';
  e.preventDefault();
  e.stopImmediatePropagation();
}, true);

// Quick switcher (Cmd+K on macOS, Ctrl+Shift+K or Alt+K elsewhere) and terminal find
// (Cmd+F on macOS, Ctrl+Shift+F elsewhere). Capture phase so xterm never swallows them.
window.addEventListener('keydown', (e) => {
  if (e.isComposing) return;
  const k = e.key.length === 1 ? e.key.toLowerCase() : '';
  const openPalette = isMac
    ? e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey && k === 'k'
    : ((e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey) || (e.altKey && !e.ctrlKey && !e.shiftKey && !e.metaKey)) && k === 'k';
  if (openPalette) {
    if (newSheetOpen() || settingsOpen() || textView.open || serverPageOpen() || !$('#ask')?.hidden) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    palette.toggle();
    return;
  }
  const openFind = isMac
    ? e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey && k === 'f'
    : e.ctrlKey && e.shiftKey && !e.altKey && !e.metaKey && k === 'f';
  if (openFind && currentKey) {
    if (newSheetOpen() || settingsOpen() || textView.open || serverPageOpen() || palette.isOpen() || !$('#ask')?.hidden || filesPanel.covering()) return;
    const a = document.activeElement;
    if (a && filesPanel.el?.contains(a)) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const sel = termSelection();
    termFind.open(sel && !sel.includes('\n') ? sel : '');
    return;
  }
  if (isMac && termFind.isOpen() && e.metaKey && !e.ctrlKey && !e.altKey && k === 'g') {
    e.preventDefault();
    e.stopImmediatePropagation();
    termFind.step(e.shiftKey ? -1 : 1);
  }
}, true);

// Escape closes the palette or find bar before the terminal takes the key.
window.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  if (palette.isOpen()) { palette.close({ refocus: true }); e.preventDefault(); e.stopPropagation(); return; }
  if (termFind.isOpen() && !newSheetOpen() && !settingsOpen() && !textView.open && !menuOpen() && !serverPageOpen() && $('#ask')?.hidden !== false) {
    termFind.close({ refocus: true }); e.preventDefault(); e.stopPropagation();
  }
}, true);

// Escape closes the text view, before the terminal (which may still have the keyboard focus)
// takes the key.
window.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || !textView.open || newSheetOpen() || settingsOpen()) return;
  closeTextView();
  e.preventDefault();
  e.stopPropagation();
}, true);
// Escape closes a session's menu (from a row or a tab) before the terminal, which keeps the
// keyboard focus while the menu is open, can take the key: it never reaches the program.
window.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || !menuOpen() || newSheetOpen() || settingsOpen()) return;
  closeMenu();
  e.preventDefault();
  e.stopPropagation();
}, true);
// Escape closes whatever is open on top.
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  if (newSheetOpen()) { closeNewSheet(); e.preventDefault(); }
  else if (settingsOpen()) { closeSettings(); e.preventDefault(); }
  else if (menuOpen()) { closeMenu(); e.preventDefault(); }
  else if (app.classList.contains('drawer-open') && !e.defaultPrevented) { closeDrawer({ refocus: true }); e.preventDefault(); }
});

// ---------------------------------------------------------------- paste

// Text from any paste route goes where typed text would go. One line typing inline goes
// into the inline field, so it is replayed like typing and later corrections can reach it.
// Anything with a line break or another control character (a tab, which typed would be
// completion), and everything with autocorrect off, goes to the terminal as
// one paste (bracketed when the program asked for it), lines intact; the inline line is then
// forgotten, since the cursor is wherever the program left it.
function routePaste(text) {
  if (!text) return;
  if (inlineOn()) inlineInput.focus({ preventScroll: true });
  if (inlineOn() && pastesInline(text)) {
    inlineInput.setRangeText(text, inlineInput.selectionStart, inlineInput.selectionEnd, 'end');
    inlineInput.dispatchEvent(new Event('input'));
    return;
  }
  inlineReset();
  term.paste(text);
}
initClipboard({ term, scroller, paste: routePaste, focusForMode, noteFocus, restoreFocus });

// An image's path (attach.js) always goes as one terminal paste, never through the inline
// field: an agent attaches a path that arrives as a (bracketed) paste, while one typed in
// stays text. Nothing is sent without a connection.
function pastePath(text) {
  if (!(ws && ws.readyState === WebSocket.OPEN)) return false;
  inlineReset();
  term.paste(text);
  return true;
}
initAttach({
  sessionKey: () => currentKey,
  sessionRef,
  connected: () => !!(ws && ws.readyState === WebSocket.OPEN),
  pastePath,
  dropArea: $('#term-wrap'),
});

// ---------------------------------------------------------------- touch: taps, app scrolling
//
// Scrolling the scrollback is the browser's own (#scroller); nothing here runs while it
// scrolls. Two exceptions need JS:
//  - Full-screen programs (alternate screen) have no scrollback here: a touch drag or mouse
//    wheel becomes wheel input for the program, while text stays freely selectable via
//    #live-text (never captured by terminal mouse reporting).
//  - Taps focus the input (inline field or terminal) and open links in the scrollback.

const appTouch = () => term.buffer.active.type === 'alternate';

let scrollAcc = 0; // fractional lines; + = towards older content
let lastTouchPoint = [0, 0];
let drag = null;
let momentum = 0;
let appTouchOn = false;
let touchStart = null;
let lastTouchAt = -1e9;

function wheelLines(lines) {
  scrollAcc += lines;
  const n = Math.trunc(scrollAcc);
  if (!n) return;
  scrollAcc -= n;
  // Let xterm turn it into what the program expects (mouse wheel reports, or arrow keys).
  const target = term.element?.querySelector('.xterm-screen');
  if (!target) return;
  const [x, y] = lastTouchPoint;
  for (let i = 0; i < Math.min(Math.abs(n), 20); i++) {
    target.dispatchEvent(new WheelEvent('wheel', {
      deltaY: n > 0 ? -1 : 1, deltaMode: WheelEvent.DOM_DELTA_LINE,
      clientX: x, clientY: y, bubbles: true, cancelable: true,
    }));
  }
}

function stopMomentum() { if (momentum) cancelAnimationFrame(momentum); momentum = 0; }
function onAppTouchMove(e) {
  if (!drag || e.touches.length !== 1) return;
  const t = e.touches[0];
  if (!drag.moved && Math.hypot(t.clientX - drag.x0, t.clientY - drag.y0) > 8) { drag.moved = true; drag.y = t.clientY; }
  if (!drag.moved) return;
  const dy = t.clientY - drag.y;
  drag.y = t.clientY;
  lastTouchPoint = [t.clientX, t.clientY];
  drag.samples.push([e.timeStamp, t.clientY]);
  if (drag.samples.length > 5) drag.samples.shift();
  wheelLines(dy / (scrollback.ch || 16));
}
function flingApp(e, dr) {
  const s = dr.samples;
  const [tA, yA] = s[0], [tB, yB] = s[s.length - 1];
  let v = tB - tA > 0 ? (yB - yA) / (tB - tA) : 0; // px/ms
  if (Math.abs(v) < 0.2 || e.timeStamp - tB > 80) return;
  let last = performance.now();
  const ch = scrollback.ch || 16;
  const step = (now) => {
    const dt = Math.min(32, now - last);
    last = now;
    wheelLines((v * dt) / ch);
    v *= Math.pow(0.95, dt / 16);
    momentum = Math.abs(v) > 0.02 ? requestAnimationFrame(step) : 0;
  };
  momentum = requestAnimationFrame(step);
}

// Forward desktop mouse-wheel / trackpad events verbatim to xterm while #live-text stays on
// top for free text selection, preserving xterm's native scroll sensitivity and trackpad damping.
function onAppWheel(e) {
  if (!appTouchOn || !e.target.closest?.('#live-text')) return;
  const target = term.element;
  if (!target) return;
  e.preventDefault();
  target.dispatchEvent(new WheelEvent('wheel', {
    deltaX: e.deltaX,
    deltaY: e.deltaY,
    deltaZ: e.deltaZ,
    deltaMode: e.deltaMode,
    clientX: e.clientX,
    clientY: e.clientY,
    ctrlKey: e.ctrlKey,
    shiftKey: e.shiftKey,
    altKey: e.altKey,
    metaKey: e.metaKey,
    bubbles: true,
    cancelable: true,
  }));
}

function updateTouchMode() {
  const on = appTouch();
  scrollback.setHidden(on);
  updateJump();
  if (on === appTouchOn) return;
  appTouchOn = on;
  termWrap.classList.toggle('app-touch', on);
  if (on) {
    termWrap.addEventListener('touchmove', onAppTouchMove, { passive: true });
    termWrap.addEventListener('wheel', onAppWheel, { passive: false });
  } else {
    termWrap.removeEventListener('touchmove', onAppTouchMove);
    termWrap.removeEventListener('wheel', onAppWheel);
    stopMomentum();
  }
}
term.buffer.onBufferChange(updateTouchMode);
term.onWriteParsed(() => { if (appTouch() !== appTouchOn) updateTouchMode(); });

// Using the session on this device (the terminal, the bars around it, the keys) takes the
// size. The sessions list does not: clicking there may be about another session.
$('#main').addEventListener('pointerdown', (e) => { if (!e.target.closest('#size-chip, #notice, #title-btn')) claimSize(); }, { passive: true });

// What floats over the terminal with buttons of its own: a tap there is not a tap on the
// terminal, and its click must not be cancelled (BUG-0029).
const OVER_TERM = '#notice, #jump-btn, #update-chip, #size-chip, #paste-chip, #reach-chip, #find-bar';

termWrap.addEventListener('touchstart', (e) => {
  stopMomentum();
  lastTouchAt = performance.now();
  if (e.touches.length !== 1 || e.target.closest(OVER_TERM)) { touchStart = drag = null; return; }
  const t = e.touches[0];
  lastTouchPoint = [t.clientX, t.clientY];
  scrollAcc = 0;
  touchStart = { x: t.clientX, y: t.clientY, t0: e.timeStamp, top: scroller.scrollTop };
  drag = appTouchOn ? { x0: t.clientX, y0: t.clientY, y: t.clientY, moved: false, samples: [[e.timeStamp, t.clientY]] } : null;
}, { passive: true });

// touchend never blocks scrolling (that's touchmove), so it may cancel a tap's synthetic
// mouse events: xterm must not grab focus or start a selection from a tap.
termWrap.addEventListener('touchend', (e) => {
  const st = touchStart, dr = drag;
  touchStart = drag = null;
  lastTouchAt = performance.now();
  if (!st || e.target.closest(OVER_TERM)) return;
  if (dr && dr.moved) { flingApp(e, dr); return; }
  const t = e.changedTouches[0];
  const tap = t && Math.hypot(t.clientX - st.x, t.clientY - st.y) < 10 && e.timeStamp - st.t0 < 500 &&
    Math.abs(scroller.scrollTop - st.top) < 2;
  if (!tap) return;
  // A tap on a selection in the terminal belongs to the browser (handles, menu).
  if (termSelection()) return;
  e.preventDefault();
  if (openHistoryLink(e.target, t.clientX, t.clientY)) return;
  onTerminalTap();
}, { passive: false });
termWrap.addEventListener('touchcancel', () => { touchStart = drag = null; });

function openWebUrl(rawUrl, shown) {
  const target = classifyLink(rawUrl);
  if (!target || target.kind !== 'web') return false;
  const go = () => window.open(target.url, '_blank', 'noopener,noreferrer');
  const odd = siteMismatch(shown ? [shown] : [], target.url);
  if (!odd) { go(); return true; }
  showNotice(`This link says ${odd.shown} but goes to ${odd.real}.`,
    [`Open ${odd.real}`, () => { hideNotice(); go(); }], ['Cancel', () => hideNotice()]);
  return true;
}

function openLiveLinkAt(clientX, clientY) {
  const link = liveText.linkAtPoint(clientX, clientY, { anyPath: true });
  if (!link) return false;
  if (link.named) return openNamed(link.url || link.uri, link);
  if (link.url) return openWebUrl(link.url, link.text || link.url);
  return !!(link.path && currentKey && filesPanel.openCandidate(currentKey, link));
}

function openHistoryLink(target, clientX, clientY) {
  const row = target.closest?.('#history .hr, #live-text');
  if (!row) return false;
  if (row.id === 'live-text') return openLiveLinkAt(clientX, clientY);
  const x = clientX - row.getBoundingClientRect().left;
  // A link behind words (OSC 8) wins over an address or path written in its words.
  const named = scrollback.namedAt(row, x);
  if (named) return openNamed(named.url || named.uri, named);
  const link = scrollback.resolveLink(row, x, {
    pathKnown: (p) => (currentKey ? filesPanel.lookup(currentKey, p) : null),
    anyPath: true,
  });
  if (!link) return false;
  if (link.url) return openWebUrl(link.url, link.text || link.url);
  // A file path: opens in the files panel (once the server says it exists).
  return !!(link.path && currentKey && filesPanel.openCandidate(currentKey, link));
}

// ---------------------------------------------------------------- links behind words
// A program can put an address behind ordinary words (OSC 8, links.js). The words may hide
// where it goes, so the address shows in a small label: on hover with a mouse, and on a
// phone while a long press has selected words of the link (with Open and Copy). Words that
// are themselves an address on another site than the link's are called out before opening.

// Opens a link behind words as written-out links open: http(s) in a new tab, a file on the
// session's machine in the files panel (if the server says it exists). True if it did
// something. `shown` is what the one showing of it that was used reads: { words, parts }
// (live.js occurrenceAt, History.occurrence), checked against where it really goes.
function openNamed(uri, shown) {
  const target = classifyLink(uri);
  if (!target) return false;
  hideLinkTip();
  if (target.kind === 'file') {
    return !!(currentKey && filesPanel.openCandidate(currentKey, { path: target.path, line: target.line, col: target.col }));
  }
  const go = () => window.open(target.url, '_blank', 'noopener,noreferrer');
  const odd = siteMismatch([shown?.words || '', ...(shown?.parts || [])], target.url);
  if (!odd) { go(); return true; }
  showNotice(`This link says ${odd.shown} but goes to ${odd.real}.`,
    [`Open ${odd.real}`, () => { hideNotice(); go(); }], ['Cancel', () => hideNotice()]);
  return true;
}

const linkTip = $('#link-tip');
let tipFor = null; // { uri, shown } the label shows (shown: as for openNamed)
function showLinkTip(uri, shown, rect, { actions = false } = {}) {
  const target = classifyLink(uri);
  if (!target || !rect) { hideLinkTip(); return; }
  const text = $('#link-tip-text');
  text.textContent = linkLabel(target, uri);
  $('#link-tip-actions').hidden = !actions;
  linkTip.classList.toggle('acts', actions);
  tipFor = { uri, shown };
  linkTip.hidden = false;
  // Below the link, or above it when there is no room (and above a touch selection, where
  // the platform's own menu tends to sit below).
  const w = linkTip.offsetWidth, h = linkTip.offsetHeight, m = 6;
  const below = !actions && rect.bottom + m + h < window.innerHeight;
  const top = below ? rect.bottom + m : Math.max(m, rect.top - m - h);
  const left = Math.min(Math.max(m, rect.left), window.innerWidth - w - m);
  linkTip.style.transform = `translate(${Math.round(left)}px, ${Math.round(top)}px)`;
}
function hideLinkTip() {
  if (linkTip.hidden) return;
  linkTip.hidden = true;
  tipFor = null;
}
$('#link-tip-open').addEventListener('click', () => {
  const t = tipFor;
  if (!t) return;
  window.getSelection()?.removeAllRanges();
  openNamed(t.uri, t.shown);
});
$('#link-tip-copy').addEventListener('click', async () => {
  const t = tipFor;
  if (!t) return;
  const target = classifyLink(t.uri);
  const ok = await copyText(target?.kind === 'file' ? target.path : t.uri);
  hideLinkTip();
  window.getSelection()?.removeAllRanges();
  toast(ok ? 'Link copied' : 'Could not copy the link', 1800);
});

// The pointer is over a link behind words on the live screen (or nothing).
function hoverNamed(link) {
  scrollback.markLink(link?.id || 0);
  if (!link) { hideLinkTip(); return; }
  const r = $('#live-text').getBoundingClientRect();
  const segs = link.segments.filter((g) => g.row >= 0 && g.row < term.rows);
  if (!segs.length) { hideLinkTip(); return; }
  const cw = liveText.cw, ch = liveText.ch, last = segs[segs.length - 1];
  showLinkTip(link.url, link, { left: r.left + segs[0].x0 * cw, top: r.top + segs[0].row * ch, bottom: r.top + (last.row + 1) * ch });
}

// Desktop hover in the scrollback: pointer and underline over every part of OSC 8 links,
// plain URLs, and known file paths (including wrapped ones).
let histHoverRaf = 0;
let histHoverEvent = null;
$('#history').addEventListener('mousemove', (e) => {
  if (e.buttons) { scrollback.setHover(null); return; }
  histHoverEvent = e;
  if (histHoverRaf) return;
  histHoverRaf = requestAnimationFrame(() => {
    histHoverRaf = 0;
    const ev = histHoverEvent;
    if (!ev) return;
    const span = ev.target.closest?.('[data-u]');
    const id = span ? +span.dataset.u : 0;
    if (id) {
      scrollback.setHover(null);
      if (id === (scrollback.marked || 0)) return;
      scrollback.markLink(id);
      const n = scrollback.namedSpan(span);
      if (!n) { hideLinkTip(); return; }
      const parts = [...$('#history').querySelectorAll(`[data-u="${id}"]`)];
      const a = parts[0].getBoundingClientRect(), b = parts[parts.length - 1].getBoundingClientRect();
      showLinkTip(n.uri, n, { left: a.left, top: a.top, bottom: b.bottom });
      return;
    }
    if (scrollback.marked) { scrollback.markLink(0); hideLinkTip(); }
    const row = ev.target.closest?.('#history .hr');
    if (!row) { scrollback.setHover(null); return; }
    const x = ev.clientX - row.getBoundingClientRect().left;
    scrollback.setHover(scrollback.resolveLink(row, x, {
      pathKnown: (p) => (currentKey ? filesPanel.lookup(currentKey, p) : null),
    }));
  });
});
$('#history').addEventListener('mouseleave', () => { histHoverEvent = null; scrollback.markLink(0); scrollback.setHover(null); hideLinkTip(); });
scroller.addEventListener('scroll', () => {
  if (!linkTip.hidden && !linkTip.classList.contains('acts')) hideLinkTip();
  scrollback.setHover(null);
}, { passive: true });

// Touch: a long press selects words, as everywhere in the terminal. When they are words of
// a link, the label shows where it goes, with Open and Copy, beside the platform's menu.
let tipPressAt = 0; // a press on the label's buttons may clear the selection before its click
linkTip.addEventListener('pointerdown', () => { tipPressAt = performance.now(); });
document.addEventListener('selectionchange', () => {
  if (!isTouch() || performance.now() - tipPressAt < 800) return;
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed || !sel.rangeCount) { if (linkTip.classList.contains('acts')) hideLinkTip(); return; }
  const node = sel.anchorNode?.nodeType === 3 ? sel.anchorNode.parentElement : sel.anchorNode;
  const span = node?.closest?.('#history [data-u], #live-text [data-u]');
  const n = span ? scrollback.namedSpan(span) : null;
  if (!n) { if (linkTip.classList.contains('acts')) hideLinkTip(); return; }
  showLinkTip(n.uri, n, sel.getRangeAt(0).getBoundingClientRect(), { actions: true });
});

// A program reading the mouse gets the mouse on a desktop, so xterm finds the links there:
// they open the same way, with no confirm box of xterm's own.
// The showing of the link that xterm found (its range is 1-based, in buffer lines).
const shownAt = (range) => liveText.occurrenceAt(range.start.y - 1 - term.buffer.active.viewportY, range.start.x - 1);
term.options.linkHandler = {
  allowNonHttpProtocols: true, // file links; classifyLink decides what any address may do
  activate: (e, uri, range) => { openNamed(uri, shownAt(range)); },
  hover: (e, uri, range) => {
    if (!classifyLink(uri)) return;
    showLinkTip(uri, shownAt(range), { left: e.clientX, top: e.clientY - 8, bottom: e.clientY + 12 });
  },
  leave: () => hideLinkTip(),
};

// Mouse wheel / trackpad over the live screen scrolls the native scroller too, unless a
// program wants the wheel. (Passive: stopping xterm from seeing it is all we do.)
$('#term').addEventListener('wheel', (e) => { if (!appTouch()) e.stopPropagation(); }, { capture: true, passive: true });

// Desktop: links in the scrollback and on the live screen open on click (not when selecting).
for (const id of ['#history', '#live-text']) {
  $(id).addEventListener('click', (e) => {
    const sel = window.getSelection();
    if (sel && !sel.isCollapsed) return;
    if (openHistoryLink(e.target, e.clientX, e.clientY)) e.preventDefault();
  });
}

// Desktop: a click on the terminal (that isn't a text selection) puts the caret back where
// keys go: the inline field or the terminal. (The selectable layer over the live
// screen keeps xterm from seeing the click.) Touch has its own tap handling above; mouse
// events that follow a touch are ignored.
const noSelection = () => !term.hasSelection() && (window.getSelection()?.isCollapsed ?? true);
termWrap.addEventListener('mouseup', (e) => {
  if (performance.now() - lastTouchAt < 1000) return;
  if (e.button !== 0 || e.target.closest(OVER_TERM)) return;
  if (noSelection()) setTimeout(() => { if (noSelection()) focusForMode(); }, 0);
});

function onTerminalTap() {
  if (!ws && currentKey && !ended) reconnectNow();
  focusForMode();
}

// ---------------------------------------------------------------- select-text overlay

const URL_RE = /\bhttps?:\/\/[^\s<>"'`)\]]+/g;
// The text view arrives as a surface over the terminal, then its content settles in
// (edges.js createSurfaceView). Its text fades in as it
// comes; "Loading…" shows only when it is slow (not yet there once the view has arrived), so
// a quick load never flashes it, and the text then cross-fades over it.
let textGen = 0, loadingTimer = 0;
const textView = createSurfaceView($('#textview'), $('#textview-content'));
async function openTextView() {
  closeMenu();
  noteFocus();
  const ref = sessionRef(currentKey);
  if (!ref) return;
  const body = $('#text-body');
  const tv = $('#textview');
  const gen = ++textGen;
  // What it shows now, replaced by the text: cross-faded while the view is on screen.
  clearTimeout(loadingTimer);
  const fill = (change) => {
    if (gen !== textGen) return;
    clearTimeout(loadingTimer);
    crossfade(body, change, !tv.hidden);
  };
  delete body.dataset.raw;
  fill(() => { body.textContent = ''; });
  textView.show();
  loadingTimer = setTimeout(() => fill(() => { body.textContent = 'Loading…'; }), duration('medium'));
  try {
    await takeSize(); // the text comes at the pane's width: make it this screen's first
    const res = await ref.host.api(ref.host.sessionPath(ref.sid, '/text'));
    if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || 'unavailable');
    const text = await res.text();
    fill(() => {
    body.textContent = '';
    let i = 0;
    for (const m of text.matchAll(URL_RE)) {
      body.append(text.slice(i, m.index));
      const a = document.createElement('a');
      a.href = m[0];
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.textContent = m[0];
      body.append(a);
      i = m.index + m[0].length;
    }
    body.append(text.slice(i));
    body.dataset.raw = text;
    body.scrollTop = body.scrollHeight;
    });
  } catch (e) {
    fill(() => { body.textContent = `Could not load the text: ${e.message}`; });
  }
}
function closeTextView({ clearSelection = false } = {}) {
  textGen++;
  clearTimeout(loadingTimer);
  textView.hide();
  if (clearSelection) window.getSelection()?.removeAllRanges();
  restoreFocus();
}
$('#text-close').addEventListener('click', () => closeTextView({ clearSelection: true }));
// Its label cross-fades to what happened and back.
let copyTimer = 0;
function copyLabel(text) {
  const label = $('#text-copy-label');
  if (label.textContent !== text) crossfade(label, () => { label.textContent = text; });
}
$('#text-copy').addEventListener('click', async () => {
  const body = $('#text-body');
  const sel = window.getSelection();
  const text = sel && !sel.isCollapsed && body.contains(sel.anchorNode) ? sel.toString() : body.dataset.raw || body.textContent;
  try {
    await navigator.clipboard.writeText(text);
    copyLabel('Copied');
  } catch {
    copyLabel('Copy failed');
  }
  clearTimeout(copyTimer);
  copyTimer = setTimeout(() => copyLabel('Copy all'), 1500);
});

// ---------------------------------------------------------------- agents

let line = null;          // the line at the cursor as this device left it (line-rule.js)
let agentTyping = false;  // what is sent now is an agent's draft, not the owner's typing
let ownerKeyAt = 0;       // when the owner last pressed a key or sent input here
document.addEventListener('keydown', () => { ownerKeyAt = Date.now(); }, true);
document.addEventListener('beforeinput', () => { ownerKeyAt = Date.now(); }, true);
const BUSY_MS = 10000;
// Why the owner is busy on this device right now (typing, or something of theirs that a
// change of screen would cut off or misdirect), or null.
function ownerBusy() {
  if (filesPanel.dirty) return 'the owner has unsaved edits in the files panel';
  if (line?.state === 'owner' || inlineShadow || inlineInput.value) return 'the owner has typed on the line and not sent it';
  if (Date.now() - ownerKeyAt < BUSY_MS) return 'the owner is typing on this device';
  return null;
}
const agent = createAgentChannel({
  uiHost: app,
  send: (obj) => wsSend(obj),
  currentKey: () => currentKey,
  grid: () => wantedSize(),
  mode: () => mode,
  // 'on' | 'off' as the switch; 'auto': the session follows the setting again.
  setAutocorrect(value) {
    const next = value === 'on' ? 'inline' : value === 'off' ? 'raw' : null;
    chooseForSession(next);
    const m = wantedMode();
    if (m !== mode) setMode(m, { focus: false });
    else showAcSwitch();
  },
  sessionChoice: () => !!sessionChoice(),
  unsent: () => line?.state === 'owner' || !!inlineShadow || !!inlineInput.value,
  busy: ownerBusy,
  password: () => !!ttyWatch.password,
  // With autocorrect on the draft goes in the field at the cursor, where the owner edits it as
  // their own typing; otherwise it is typed straight in.
  typeDraft(text) {
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    agentTyping = true;
    try {
      if (inlineOn() && !text.includes('\n')) {
        // Typed where the owner edits it; if the field cannot tell where the cursor is, not at
        // all (raw keys could land in the wrong place).
        inlineInput.value = text;
        if (inlineFlush()) return true;
        inlineReset();
        return 'cursor';
      }
      return wsSend({ t: 'in', d: text });
    } finally { agentTyping = false; }
  },
  files: filesPanel,
  textView: { open: () => openTextView(), close: () => closeTextView(), isOpen: () => !!textView.open },
  scrollback,
  term,
  knowsHost: (hostId) => !!getHost(hostId),
  focusSession(hostId, sid) {
    if (!getHost(hostId)) return false;
    selectSession(sessionKey(hostId, sid), { explicit: false });
    return true;
  },
  setKeys: (keys) => setAgentKeys(keys),
});

// ---------------------------------------------------------------- status strip (opt-in)

// Shown with a session on screen when the setting is on. Turned on or off in Settings it
// slides (status-strip.js); otherwise it is there at once.
function applyStatusVisibility(animate = false) {
  strip.set(settings.get('statusBar') && !!currentKey, { animate: animate && document.visibilityState === 'visible' });
}
// The server pushes the status line over the session's socket while the strip is on: when
// tmux reports a change, not on a timer.
function refreshStatus() {
  applyStatusVisibility();
  wsSend({ t: 'status', on: !!settings.get('statusBar') });
}
function showStatus(data) {
  if (!settings.get('statusBar') || !currentKey) return;
  const ref = sessionRef(currentKey);
  if (!ref) return;
  renderStatus(statusEl, data, THEME, (index) => {
    ref.host.api(ref.host.sessionPath(ref.sid, '/select-window'), { json: { index } }).catch(() => {});
  });
}

// ---------------------------------------------------------------- settings

initSettingsSheet({
  shown: { haptics: hapticsSupported, sessionList: multiHost, sessionKeys: hasKeyboard },
  note: { notify: notifyNote },
  disabled: { notify: () => !!notifyUnavailable() },
  beforeOpen: () => { if (!app.classList.contains('drawer-open')) noteFocus(); closeDrawer(); },
  afterClose: () => restoreFocus(),
});
initTooltips();
initHostsSheet();
initAgentsSheet();
// The server page: from the sessions' header, Settings' hosts and /server.
initServerPage({
  ready: loadedBuild,
  defaultHost: () => sessionRef(currentKey)?.host ||
    (localHost()?.state === 'connected' ? localHost() : hostList().find((h) => h.state === 'connected')) ||
    localHost(),
  beforeOpen: () => { closeMenu(); if (!app.classList.contains('drawer-open')) noteFocus(); closeDrawer(); if (settingsOpen()) closeSettings(); },
  afterClose: () => restoreFocus(),
  openSettings: (section) => {
    $('#settings-btn').click();
    if (section) requestAnimationFrame(() => settingsJumpTo(`${section}-section`, { focus: false }));
  },
  sessionsChanged: (h) => refreshSessions(h.id),
});
// Session hotkeys are offered where there is a keyboard with modifier keys: a mouse-driven
// device, or one where such a key has been pressed (an iPad with a keyboard). An on-screen
// keyboard has none.
let modifierSeen = false;
function hasKeyboard() { return modifierSeen || physicalKeyboard(); }
window.addEventListener('keydown', (e) => {
  if (modifierSeen || !['Alt', 'Control', 'Meta'].includes(e.key)) return;
  modifierSeen = true;
  refreshSettings();
}, true);

settings.onChange((key, value) => {
  if (key === 'fontSize') applyFontSize(value);
  if (key === 'termFont') chooseTermFont(value);
  if (key === 'sizing') { disconnect(); fitGrid(); if (currentKey && !ended) connect(); }
  if (key === 'statusBar') { applyStatusVisibility(true); refreshStatus(); }
  if (key === 'attentionTitle') updateTitle(getSessions(), currentKey);
  if (key === 'autocorrect') { acChoices.clear(); followAutocorrect(); refreshSettings(); }
  if (key === 'motion') applyStop(value);
  if (key === 'sessionsPosition') places.go(value);
});
// Motion was applied before the first paint (motion-boot.js). While the slider has
// never been moved, it follows the device's own wish for reduced motion if that changes.
applyStop(settings.get('motion'));
matchMedia('(prefers-reduced-motion: reduce)').addEventListener?.('change', () => applyStop(settings.get('motion')));

// ---------------------------------------------------------------- build

// A different build on the server means a deploy happened since this page loaded.
let serverBuild = '';
let loadedBuildInfo = null;
const pageBuildMeta = () => (document.querySelector('meta[name="veratheon-build"]')?.getAttribute('content') || '').trim();

function renderBuildBadges() {
  const uiBuild = pageBuildMeta() || loadedBuildInfo?.id || localHost()?.build || '';
  const activeHost = sessionRef(currentKey)?.host || localHost();
  const hostBuild = activeHost?.build || '';
  const same = !uiBuild || !hostBuild || uiBuild === hostBuild;
  const text = same
    ? (uiBuild || hostBuild || 'unknown')
    : `ui ${uiBuild} · ${activeHost.name} ${hostBuild}`;
  const tip = same
    ? (loadedBuildInfo?.builtAt ? `${text} · built ${loadedBuildInfo.builtAt}` : text)
    : `UI build: ${uiBuild} · ${activeHost.name} build: ${hostBuild}`;
  for (const id of ['#side-build', '#top-build', '#text-bar-build', '#build-id']) {
    const node = $(id);
    if (!node) continue;
    if (node.textContent !== text) node.textContent = text;
    if (node.title !== tip) node.title = tip;
  }
  const updHost = updatableHost(activeHost);
  for (const id of ['#side-update-btn', '#top-update-btn']) {
    const btn = $(id);
    if (!btn) continue;
    if (!updHost) {
      btn.hidden = true;
      continue;
    }
    btn.hidden = false;
    btn.disabled = !!updHost.updating;
    const latest = updHost.update?.latest || '';
    const label = updHost.updating
      ? 'Updating…'
      : (updHost === activeHost ? `Update ${latest}` : `Update ${updHost.name}`);
    if (btn.textContent !== label) btn.textContent = label;
    btn.title = `Update ${updHost.name} to ${latest} (verified GitHub Release)`;
  }
}

function updatableHost(preferred) {
  if (preferred?.usable && preferred.state === 'connected' && (preferred.updating || (preferred.update?.updateAvailable && preferred.update?.canUpdate))) {
    return preferred;
  }
  return hostList().find((h) => h.usable && h.state === 'connected' && (h.updating || (h.update?.updateAvailable && h.update?.canUpdate))) || null;
}

async function promptUpdateHost(h) {
  if (!h || !h.update?.latest || h.updating) return;
  const latest = h.update.latest;
  const yes = await ask({
    title: `Update ${h.name} to ${latest}?`,
    text: 'Downloads the SHA-256 verified GitHub Release and restarts Veratheon. Your tmux sessions stay alive.',
    ok: `Update to ${latest}`,
  });
  if (!yes) return;
  toast(`Updating ${h.name} to ${latest}…`, 4000);
  try {
    const res = await updateHostBinary(h);
    toast(res.installed ? `Updated ${h.name} to ${res.to}` : `${h.name} is already up to date`);
    refreshSessions(h.id);
    if (res.installed && !remoteHostMode() && h.local) {
      setTimeout(() => freshReload(res.build || res.to), 400);
    }
  } catch (e) {
    toast(`Update failed: ${e.message || 'error'}`, 4500);
  }
}

for (const id of ['#side-update-btn', '#top-update-btn']) {
  $(id)?.addEventListener('click', () => {
    const activeHost = sessionRef(currentKey)?.host || localHost();
    const h = updatableHost(activeHost);
    if (h) promptUpdateHost(h);
  });
}
renderBuildBadges();
onHostsChange(renderBuildBadges);

async function checkBuild(serverId) {
  if (remoteHostMode()) return;
  const mine = await loadedBuild;
  if (!mine || !serverId) return;
  serverBuild = serverId;
  // It rises from the bottom edge it sits on.
  reveal($('#update-chip'), serverId !== mine.id, UPDATE_CHIP_POSE);
}
loadedBuild.then((b) => {
  loadedBuildInfo = b;
  renderBuildBadges();
  // The build that served this page itself (server injects it into the page), against the one
  // the server runs: they differ only if a cache held on to an old page (reload.js).
  settleReload(pageBuildMeta(), remoteHostMode() ? '' : (b?.id || ''));
});
// Says so at once: a reload that takes a moment does not read as nothing.
$('#update-reload').addEventListener('click', (e) => {
  const b = e.currentTarget;
  if (b.disabled) return;
  b.disabled = true;
  b.textContent = 'Reloading…';
  freshReload(serverBuild);
});

// ---------------------------------------------------------------- sessions

initSessions({
  currentKey: () => currentKey,
  tabsShown: () => places.tabsOnScreen(),
  selectSession,
  focusForMode,
  noteFocus,
  restoreFocus,
  reconnect: reconnectFresh,
  openTextView,
  openFind: () => { if (currentKey) termFind.open(termSelection() || ''); },
  openFiles: (key) => { if (key === currentKey) claimSize(); filesPanel.open(key); },
  onList: (host, data, asOf) => {
    if (host.local) checkBuild(data.build); // a peer's build is its own business (its heading)
    if (sessionRef(currentKey)?.host === host) noteForeground(asOf);
    acChoices.prune(host.id, data.sessions);
    closeSeen(getSessions());
  },
});

// ---------------------------------------------------------------- tab shown or hidden

document.addEventListener('visibilitychange', () => {
  const visible = document.visibilityState === 'visible';
  reportView();
  updateTitle(getSessions(), currentKey);
  if (visible) {
    reconnectNow();
    refreshSessions();
    claimSize({ soft: true });
  }
  schedulePoll(); // slower while hidden
});

// ---------------------------------------------------------------- boot

(async function boot() {
  // Opened from a notification (sw.js): that session, rather than the last one.
  const asked = requestedSession();
  if (asked) store.set('last', asked);
  applyMode();
  resizeSoon(0);
  // On veratheon.com, poll every linked host directly in parallel so an offline machine
  // never blocks or breaks another linked machine. Self-hosted mode polls local + peers.
  await loadedBuild;
  const linkTargetId = new URLSearchParams(location.search).get('link')?.trim() || '';
  let cloudPolls = null;
  if (remoteHostMode()) {
    cloudPolls = hostList().map((h) => refreshSessions(h.id));
    const peerBoot = refreshPeers().catch((e) => console.error(e));
    const lastHost = sessionRef(store.get('last', null))?.host;
    const primary = lastHost || localHost();
    if (primary) await refreshSessions(primary.id).catch((e) => console.error(e));
    if (linkTargetId) await peerBoot;
  } else {
    await Promise.all([refreshSessions(localHost().id), refreshPeers()]).catch((e) => console.error(e));
  }
  // Opened from veratheon.com/app's one-click "Link machine" button for a discovered Tailscale peer.
  if (linkTargetId) {
    const clean = new URL(location.href);
    clean.searchParams.delete('link');
    history.replaceState(null, '', clean.pathname + clean.search + clean.hash);
    let target = getHost(linkTargetId);
    if (!target) {
      await refreshPeers({ force: true }).catch(() => {});
      target = getHost(linkTargetId);
    }
    if (target) {
      ask({
        title: `Link ${target.name}?`,
        text: `Start linking ${target.name} to your Veratheon Cloud account?`,
        ok: 'Link machine',
        cancel: 'Cancel',
        run: () => { promptLinkHost(target.id); },
      });
    } else {
      ask({
        title: 'Machine not reachable',
        text: 'That machine is not currently reachable from this host. Run this command on that machine to link it:',
        code: 'veratheon link',
        ok: 'Copy command',
        cancel: 'Close',
        run: () => { copyText('veratheon link'); toast('Copied veratheon link'); },
      });
    }
  }
  // The font asked for before the first paint (term-font.js) usually has come by now (it is
  // cached for good after the first time). If not, a moment more, so the size first asked
  // for is in the right font and no second resize follows; past that, the session opens in
  // the device's own font and takes the right size when the font comes.
  await Promise.race([termFont.ready, new Promise((r) => setTimeout(r, FONT_WAIT))]);
  remeasureFont();
  schedulePoll();
  startPeerRefresh();
  startDeviceSync({ settings, hostList, onHostsChange });
  setTimeout(() => { checkAllHostUpdates().catch(() => {}); }, 2500);
  setInterval(() => { if (document.visibilityState === 'visible') checkAllHostUpdates().catch(() => {}); }, 30 * 60 * 1000);
  initNotify({ hostList, localHost, onHostsChange, refreshSettings, open: (key) => { if (sessionRef(key)) selectSession(key); } });
  if (remoteHostMode() && window.isSecureContext && 'serviceWorker' in navigator) {
    navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }).catch(() => {});
  }
  let pick = sessionToResume();
  if (!pick && hostList().length > 1) {
    // Nothing here to open: wait for the other hosts' first answers (each bounded by its
    // own timeout) before saying there are no sessions, and open one of theirs if there is.
    const wait = cloudPolls || hostList().filter((h) => !h.local).map((h) => refreshSessions(h.id));
    await Promise.all(wait).catch((e) => console.error(e));
    if (currentKey) return; // the owner picked or started one meanwhile
    pick = sessionToResume();
  }
  const backUrl = cloudBackUrl();
  if (pick) {
    selectSession(pick, { explicit: false });
  } else if (remoteHostMode() && connectedCount() === 0) {
    setConn('closed', 'unreachable');
    const h = localHost();
    const unreachableMsg = hostList().length > 1
      ? 'Could not reach any linked machine. Make sure Tailscale is connected on this device and Veratheon is running.'
      : `Could not reach ${h.name} (${h.origin}). Make sure Tailscale is connected on this device and Veratheon is running.`;
    const retryConnect = async () => {
      setConn('connecting', 'reconnecting…');
      hideNotice();
      await Promise.all([
        ...hostList().filter((x) => x.pollable).map((x) => refreshSessions(x.id)),
        refreshPeers(),
      ]).catch(() => {});
      const p = sessionToResume();
      if (p) { selectSession(p, { explicit: false }); return; }
      if (connectedCount() > 0) {
        setConn('idle', '');
        if (!getSessions().length) showNotice('No sessions yet.', ['New session', quickNew], ['Options…', openNewSheet]);
      } else {
        setConn('closed', 'unreachable');
        showNotice(
          unreachableMsg,
          ['Retry', retryConnect],
          backUrl ? ['All machines', () => { location.href = backUrl; }] : null,
        );
      }
    };
    showNotice(
      unreachableMsg,
      ['Retry', retryConnect],
      backUrl ? ['All machines', () => { location.href = backUrl; }] : null,
    );
  } else {
    setConn('idle', '');
    // Only when no host has any session (one listed on an unreachable host still counts).
    if (!getSessions().length) showNotice('No sessions yet.', ['New session', quickNew], ['Options…', openNewSheet]);
  }
})();

// For debugging from the console (and the test harness).
window.veratheon = { term, scrollback, screenSwitch, strip, get renderer() { return renderer; }, get currentKey() { return currentKey; }, get placing() { return !!places?.holdingRoom; }, get mode() { return mode; }, get pendingBytes() { return pendingBytes; }, get line() { return line; }, ownerBusy, idleFor(ms) { ownerKeyAt = Date.now() - ms; } };
