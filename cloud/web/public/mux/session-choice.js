// The top-bar autocorrect switch's choice for each session (TASTE-0122), kept on this device
// only. Pure (no DOM), so the unit tests run it in Node; app.js decides when to ask.
//
// A choice is kept by the session's key (host and tmux id, hosts.js sessionKey), with the
// session's creation time so a tmux id reused after a restart of tmux is not taken for the old
// session (as drafts are, draft.js). A session with no choice follows the Autocorrect setting.

const KEY = 'tyrant.acSessions';

// The keys of a host's entries whose session is not in the host's list, or is another session
// under the same id (created at another time). all: { key: { created } }.
export function goneKeys(all, hostId, sessions) {
  const live = new Map(sessions.map((s) => [String(s.id), s.created]));
  const gone = [];
  for (const [key, d] of Object.entries(all)) {
    const cut = key.lastIndexOf('/');
    if (cut < 0 || key.slice(0, cut) !== hostId) continue;
    const sid = key.slice(cut + 1);
    const created = live.get(sid);
    if (!live.has(sid) || (d?.created != null && created != null && created !== d.created)) gone.push(key);
  }
  return gone;
}

export class SessionChoices {
  // storage: a localStorage-like object (getItem, setItem, removeItem).
  constructor(storage) {
    this.storage = storage;
    this.all = {};
    try { this.all = JSON.parse(storage?.getItem(KEY)) || {}; } catch { this.all = {}; }
    if (typeof this.all !== 'object' || Array.isArray(this.all)) this.all = {};
  }

  // 'inline' | 'raw', or null when the session follows the setting.
  get(key) {
    const m = key ? this.all[key]?.mode : null;
    return m === 'inline' || m === 'raw' ? m : null;
  }

  // The switch was set to `next` for a session whose setting would give `fromSetting`: kept
  // only when it differs, otherwise the session follows the setting again.
  choose(key, next, fromSetting, created = null) {
    if (!key) return;
    if (next !== 'inline' && next !== 'raw') return this.delete(key);
    if (next === fromSetting) return this.delete(key);
    const was = this.all[key];
    this.all[key] = { mode: next, created: created ?? was?.created ?? null };
    this.save();
  }

  delete(key) {
    if (!(key in this.all)) return;
    delete this.all[key];
    this.save();
  }

  // The setting changed: every session follows it again.
  clear() {
    if (!Object.keys(this.all).length) return;
    this.all = {};
    this.save();
  }

  // A host's list arrived: drop that host's choices whose session has gone. Returns the keys.
  prune(hostId, sessions) {
    const gone = goneKeys(this.all, hostId, sessions);
    for (const key of gone) delete this.all[key];
    if (gone.length) this.save();
    return gone;
  }

  save() {
    try {
      if (Object.keys(this.all).length) this.storage?.setItem(KEY, JSON.stringify(this.all));
      else this.storage?.removeItem(KEY);
    } catch {}
  }
}
