// Images into the session: a pasted screenshot, an image file dropped on the terminal, or
// one picked with the attach key. The program in a session runs on its host, which cannot
// see this device's clipboard or files, so each image is sent to the host that owns the
// session (POST /api/sessions/<id>/images, server images.js), which saves it and answers
// with its absolute path. That path is then pasted into the session, followed by a space and
// no Enter: a coding agent attaches a pasted image path as an image, a shell just gets the
// path, and either way the owner goes on typing.
//
// A paste is text whenever the clipboard holds real text: an image is only taken from a
// clipboard with no text on it (a screenshot, or "Copy Image"), or whose only text is the
// image's own address (some browsers' "Copy Image" adds it). Copies from documents and
// spreadsheets often carry a picture of the selection beside the text, and text is what
// was meant there. (See pasteImages.)

import { toast } from './ui.js';

export const IMAGE_CAP = 20 * 1024 * 1024; // the server's cap (images.js)
const SENDABLE = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp']);
const IMAGE_NAME = /\.(png|jpe?g|gif|webp|heic|heif|avif|bmp|tiff?)$/i;

let ctx = {
  sessionKey: () => null,    // the session on screen (its key), or null
  sessionRef: (key) => null, // { host, sid } for a key (hosts.js sessionRef)
  connected: () => false,    // whether keys reach the session now
  pastePath: (text) => false, // paste text into the session as a paste; false if it couldn't
};

// The image files on a DataTransfer (a paste or a drop).
export function imagesIn(dt) {
  if (!dt) return [];
  let files = [...(dt.files || [])];
  if (!files.length && dt.items) {
    files = [...dt.items].filter((i) => i.kind === 'file').map((i) => i.getAsFile()).filter(Boolean);
  }
  return files.filter((f) => /^image\//.test(f.type) || (!f.type && IMAGE_NAME.test(f.name || '')));
}

// The images a paste should send: none when the clipboard holds text (that is pasted as
// text, as before), else its image files. Text that is nothing but one web address, beside
// an image, is taken as that image's address.
export const onlyAddress = (text) => /^\s*https?:\/\/\S+\s*$/i.test(text);
export function pasteImages(dt) {
  if (!dt) return [];
  const text = dt.getData?.('text/plain') || '';
  if (text && !onlyAddress(text)) return [];
  return imagesIn(dt);
}

// A file whose type the agents take as it is; anything else the browser can draw (HEIC on
// Safari, BMP, TIFF, AVIF, ...) is redrawn as PNG, or JPEG for a photo-sized one.
async function sendable(file) {
  if (SENDABLE.has(file.type)) return file;
  let bitmap;
  try { bitmap = await createImageBitmap(file); } catch {
    throw new Error('Only PNG, JPEG, GIF and WebP images can be sent.');
  }
  const canvas = document.createElement('canvas');
  canvas.width = bitmap.width;
  canvas.height = bitmap.height;
  const ctx2d = canvas.getContext('2d');
  if (!ctx2d) {
    bitmap.close?.();
    throw new Error('This image could not be converted.');
  }
  ctx2d.drawImage(bitmap, 0, 0);
  const photo = bitmap.width * bitmap.height > 2_000_000;
  bitmap.close?.();
  const blob = await new Promise((r) => canvas.toBlob(r, photo ? 'image/jpeg' : 'image/png', 0.9));
  if (!blob) throw new Error('This image could not be converted.');
  return blob;
}

// Shell-safe as typed: a path with anything unusual in it gets backslashes, as a terminal
// does for a dropped file. (The server's own paths need none.)
const quotePath = (p) => p.replace(/[^\w@%+=:,./-]/g, (c) => `\\${c}`);

async function upload(ref, file) {
  const body = await sendable(file);
  if (body.size > IMAGE_CAP) throw new Error(`Images can be up to ${IMAGE_CAP / 1024 / 1024} MB.`);
  let r;
  try {
    r = await ref.host.api(ref.host.sessionPath(ref.sid, '/images'), {
      method: 'POST', headers: { 'Content-Type': body.type || 'application/octet-stream' }, body, timeout: 120000,
    });
  } catch { throw new Error('Couldn’t reach the host to send the image.'); }
  let data = null;
  try { data = await r.json(); } catch {}
  if (!r.ok || !data?.path) throw new Error(data?.error || `The host refused the image (${r.status}).`);
  return data.path;
}

// Send these images to the host of the session on screen and give back their paths, quoted
// as they would be pasted, for a field to hold (the draft sheet) instead of pasting them.
// Throws with a message to show when one cannot be sent.
export async function imagePaths(files) {
  const key = ctx.sessionKey();
  const ref = key && ctx.sessionRef(key);
  if (!ref) throw new Error('No session to send the image to.');
  const paths = [];
  for (const f of files) paths.push(quotePath(await upload(ref, f)));
  return paths;
}

// Send these images and paste their paths, in order. One batch at a time, so two pastes in
// quick succession keep their order.
let queue = Promise.resolve();
export function attachImages(files) {
  files = [...files];
  if (!files.length) return queue;
  queue = queue.then(() => send(files)).catch(() => {});
  return queue;
}

async function send(files) {
  const key = ctx.sessionKey();
  const ref = key && ctx.sessionRef(key);
  if (!ref) return;
  const n = files.length;
  if (!ctx.connected()) { toast(n === 1 ? 'Not connected: the image wasn’t sent.' : 'Not connected: the images weren’t sent.'); return; }
  // Most images go in well under a second; only a slow one says so.
  let slow = false;
  const timer = setTimeout(() => { slow = true; toast(n > 1 ? `Sending ${n} images…` : 'Sending image…', 120000); }, 400);
  const paths = [];
  let failure = null;
  for (const f of files) {
    try { paths.push(await upload(ref, f)); } catch (e) { failure = e; break; }
  }
  clearTimeout(timer);
  if (ctx.sessionKey() !== key) {
    // The owner moved to another session meanwhile: the path belongs to the one it was for.
    if (paths.length) toast('The image was saved, but the session changed before it could be pasted.', 5000);
    return;
  }
  let pasted = 0;
  for (const p of paths) {
    if (!ctx.pastePath(`${quotePath(p)} `)) break;
    pasted++;
  }
  if (failure) toast(failure.message, 5000);
  else if (pasted < paths.length) toast('Not connected: the image was saved but not pasted.', 5000);
  else if (slow) toast(n > 1 ? `${n} images attached` : 'Image attached', 1500);
}

// ---- the attach key's file picker

const picker = Object.assign(document.createElement('input'), { type: 'file', accept: 'image/*', multiple: true, tabIndex: -1 });
picker.setAttribute('aria-hidden', 'true');
picker.style.cssText = 'position:fixed;left:-100px;top:0;width:1px;height:1px;opacity:0';
picker.addEventListener('change', () => {
  const files = [...picker.files];
  picker.value = '';
  attachImages(files);
});

// Open the photo library or file picker (inside a user's press).
export function pickImages() {
  if (!ctx.sessionKey()) return;
  picker.click();
}

// ---- dropping image files on the terminal (desktop)

const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');

function initDrop(area) {
  let depth = 0;
  const lit = (on) => area.classList.toggle('drop-target', on);
  area.addEventListener('dragenter', (e) => {
    if (!hasFiles(e) || !ctx.sessionKey()) return;
    e.preventDefault();
    depth++;
    lit(true);
  });
  area.addEventListener('dragover', (e) => {
    if (!hasFiles(e) || !ctx.sessionKey()) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  });
  area.addEventListener('dragleave', (e) => {
    if (!hasFiles(e)) return;
    depth = Math.max(0, depth - 1);
    if (!depth) lit(false);
  });
  area.addEventListener('drop', (e) => {
    if (!hasFiles(e)) return;
    e.preventDefault();
    depth = 0;
    lit(false);
    const images = imagesIn(e.dataTransfer);
    if (!images.length) { toast('Only images can be dropped here.'); return; }
    attachImages(images);
  });
}

// opts: see ctx above; dropArea: where image files may be dropped.
export function initAttach({ dropArea, ...opts }) {
  ctx = { ...ctx, ...opts };
  document.body.append(picker);
  if (dropArea) initDrop(dropArea);
  // A file dropped anywhere else is not opened in place of the app.
  for (const type of ['dragover', 'drop']) {
    window.addEventListener(type, (e) => { if (hasFiles(e) && !e.defaultPrevented) e.preventDefault(); });
  }
}
