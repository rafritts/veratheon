// Device settings that follow the device from host to host (SPEC-0010, Settings).
//
// This page's settings live in the browser, which keeps them apart for each address. Each
// host also keeps a copy per machine, filed under the machine's tailnet address as
// `tailscale serve` tells the host (device-settings.js on the server). The page reads the
// copy on every host it reaches directly, takes whatever was chosen there more recently
// than here, and gives each host whatever it lacks: so the same machine opening any host's
// address gets the same settings. Setting by setting, the more recent choice wins.
//
// Not through the relay: a relayed request reaches the far host from the relaying host, so
// that host's address would be taken for this machine. A host that cannot tell which machine
// asks (a page opened at a loopback address) says so, and this page keeps its settings to
// itself there.
//
// The top part is pure, so the unit tests run it under Node.

// What to take from a host's copy and what to give it. local and remote: { key: { v, at } }.
// apply: [[key, value, at]] newer there; push: { key: { v, at } } newer (or only) here.
export function syncPlan(local, remote) {
  const apply = [];
  const push = {};
  for (const [k, r] of Object.entries(remote || {})) {
    const l = local[k];
    if (!l || r.at > l.at) apply.push([k, r.v, r.at]);
  }
  for (const [k, l] of Object.entries(local || {})) {
    const r = remote?.[k];
    if (!r || l.at > r.at) push[k] = l;
  }
  return { apply, push };
}

// Whether the page talks to this host itself, not through the relay.
export const direct = (h) => h.local || !h.relay;

// ---------------------------------------------------------------- the page's side

const synced = new Map(); // host id -> the route ('direct') it was read by, this visit

async function putTo(h, body) {
  try {
    await h.api('/api/device-settings', { method: 'PUT', json: { settings: body }, timeout: 8000 });
  } catch {}
}

export function startDeviceSync({ settings, hostList, onHostsChange }) {
  const ready = (h) => h.state === 'connected' && h.usable && direct(h);

  async function syncHost(h) {
    synced.set(h.id, 'pending');
    let data = null;
    try {
      const r = await h.api('/api/device-settings', { timeout: 8000 });
      data = r.ok ? await r.json() : null;
    } catch {}
    // A host that cannot tell which machine this is, or did not answer: nothing to share there.
    if (!data || !data.machine) { synced.set(h.id, 'none'); return; }
    synced.set(h.id, 'direct');
    const { apply, push } = syncPlan(settings.stamped(), data.settings || {});
    let took = false;
    for (const [k, v, at] of apply) if (settings.applyRemote(k, v, at)) took = true;
    if (Object.keys(push).length) await putTo(h, push);
    // What came from this host goes on to the others already read.
    if (took) for (const o of hostList()) if (o !== h && synced.get(o.id) === 'direct' && ready(o)) putTo(o, settings.stamped());
  }

  function check() {
    for (const h of hostList()) {
      if (!ready(h)) { if (synced.get(h.id) !== 'pending') synced.delete(h.id); continue; }
      if (!synced.has(h.id)) syncHost(h);
    }
  }

  settings.onLocalChange((key) => {
    const all = settings.stamped();
    if (!all[key]) return;
    for (const h of hostList()) if (synced.get(h.id) === 'direct' && ready(h)) putTo(h, { [key]: all[key] });
  });
  onHostsChange(check);
  // A host's polls change its state without a word to anyone; a look now and then is cheap.
  setInterval(check, 3000);
  // Back to the tab: another address may have changed something meanwhile.
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return;
    synced.clear();
    check();
  });
  check();
}
