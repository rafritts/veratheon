// The terminal font (the Font setting): which one, its faces, and the stack every piece of
// terminal text is drawn with. A plain script in <head>, not a module, so the chosen font is
// asked for before the page is first drawn; app.js and the settings sheet use it through
// window.tyrantTermFont.
//
// The fonts are packs (docs/terminal.md, Font packs; docs/settings.md, Your own fonts). The server lists them in a meta tag
// (fonts.js), so nothing here waits for a request. A device downloads only the font it uses:
// a pack's faces are made only when it is chosen.
//
// style.css builds the stack: --term-font is --term-pick (set here: the chosen family and a
// comma, or nothing for System), then the device's own monospace fonts, which also stand in
// for what the font lacks (CJK, emoji), then the icon font, always last.
(function () {
  var SETTINGS_KEY = 'tyrant.settings';
  var list = { default: 'system', packs: [] };
  try {
    var meta = document.querySelector('meta[name="tyrant-fonts"]');
    if (meta) {
      var l = JSON.parse(meta.getAttribute('content'));
      if (l && Array.isArray(l.packs)) list = l;
    }
  } catch (e) { /* no list: System only */ }

  var SYSTEM = { id: 'system', name: 'System', family: null, faces: [], preview: null, weight: 400, boldWeight: 700, lineHeight: 1.12 };

  // The pack for a setting's value: System, the pack itself, or (not on this host, or never
  // chosen) the default, quietly.
  function resolve(id) {
    if (id === 'system') return SYSTEM;
    var def = null;
    for (var i = 0; i < list.packs.length; i++) {
      var p = list.packs[i];
      if (p.id === id) return p;
      if (p.id === list.default) def = p;
    }
    return def || SYSTEM;
  }

  // The value of --term-pick for a pack.
  function pick(pack) { return pack.family ? '"' + pack.family + '",' : ''; }

  // A pack's faces, made (not loaded) once. Each loads when first asked for: the regular and
  // bold ones by load(), the italic ones when italic text is first drawn.
  var made = {};
  var FORMATS = { woff2: 1, truetype: 1, opentype: 1 };
  function faces(pack) {
    if (!pack.family || !window.FontFace || !document.fonts) return [];
    if (made[pack.id]) return made[pack.id];
    var out = [];
    for (var i = 0; i < pack.faces.length; i++) {
      var f = pack.faces[i];
      try {
        // The owner's own fonts may be TrueType or OpenType files, and variable (a weight range).
        var format = FORMATS[f.format] ? f.format : 'woff2';
        var weight = f.weightMax ? f.weight + ' ' + f.weightMax : String(f.weight);
        var face = new FontFace(pack.family, 'url("' + f.url + '") format("' + format + '")', { weight: weight, style: f.style, display: 'block' });
        document.fonts.add(face);
        out.push({ face: face, src: f });
      } catch (e) { /* a bad face is left out */ }
    }
    made[pack.id] = out;
    return out;
  }

  // Load what the screen draws at once (the text and bold weights, upright). Resolves when
  // they are ready, rejects if one fails.
  function load(pack) {
    var covers = function (f, w) { return f.weightMax ? w >= f.weight && w <= f.weightMax : f.weight === w; };
    var want = faces(pack).filter(function (x) {
      return x.src.style === 'normal' && (covers(x.src, pack.weight) || covers(x.src, pack.boldWeight));
    });
    return Promise.all(want.map(function (x) { return x.face.load(); })).then(function () { return pack; });
  }

  var root = document.documentElement;
  var current = SYSTEM;
  function apply(pack) {
    current = pack;
    root.style.setProperty('--term-pick', pick(pack));
    root.style.setProperty('--term-weight', String(pack.weight));
    root.style.setProperty('--term-bold', String(pack.boldWeight));
    root.setAttribute('data-term-font', pack.id);
  }

  function stored() {
    try { return (JSON.parse(localStorage.getItem(SETTINGS_KEY)) || {}).termFont; } catch (e) { return undefined; }
  }

  // At load: the chosen font is drawn from the start (text in it waits for it, briefly), and
  // asked for now. ready settles when it has come, or failed (the stack falls through to the
  // device's fonts).
  var first = resolve(stored());
  apply(first);
  var ready = load(first).then(function () { return true; }, function () { return false; });

  window.tyrantTermFont = {
    list: list,
    SYSTEM: SYSTEM,
    resolve: resolve,
    pick: pick,
    load: load,
    apply: apply,
    ready: ready,
    get current() { return current; },
    // The choices for the setting: the packs (the default first), then System.
    choices: function () { return list.packs.concat([SYSTEM]); },
  };
})();
