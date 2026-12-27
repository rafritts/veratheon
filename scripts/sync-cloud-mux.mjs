#!/usr/bin/env node
// Bundles and syncs the embedded multiplexer static assets from web/assets/ into
// cloud/web/public/mux/ and generates cloud/web/lib/mux-template.ts so
// https://veratheon.com/app/[slug] serves content-hashed immutable bundles.

import crypto from 'node:crypto';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const webAssets = path.join(root, 'web', 'assets');
const publicSrc = path.join(webAssets, 'public');
const vendorSrc = path.join(webAssets, 'vendor');
const iconsSrc = path.join(webAssets, 'icons');

const cloudRoot = path.join(root, 'cloud', 'web');
const cloudPublic = path.join(cloudRoot, 'public');
const muxOut = path.join(cloudPublic, 'mux');
const templateOut = path.join(cloudRoot, 'lib', 'mux-template.ts');

const requireFromCloud = createRequire(path.join(cloudRoot, 'package.json'));
const esbuild = requireFromCloud('esbuild');

const ROOT_PWA_ICONS = [
  'icon-192.png',
  'icon-512.png',
  'icon-maskable-512.png',
  'apple-touch-icon.png',
  'favicon-32.png',
  'favicon.ico',
];
const MUX_STATIC_FILES = ['ticker.js', 'favicon.svg', 'favicon-32.png', 'apple-touch-icon.png'];

function shortHash(buf) {
  return crypto.createHash('sha256').update(buf).digest('hex').slice(0, 10);
}

function copyDir(src, dst) {
  fs.mkdirSync(dst, { recursive: true });
  for (const entry of fs.readdirSync(src, { withFileTypes: true })) {
    if (entry.name.startsWith('.')) continue;
    const from = path.join(src, entry.name);
    const to = path.join(dst, entry.name);
    if (entry.isDirectory()) {
      copyDir(from, to);
    } else if (entry.isFile()) {
      fs.copyFileSync(from, to);
    }
  }
}

async function buildBundles() {
  fs.mkdirSync(muxOut, { recursive: true });

  // 1. Synchronous first-paint bootstrap (motion-boot.js + term-font.js).
  const bootRaw =
    fs.readFileSync(path.join(publicSrc, 'motion-boot.js'), 'utf8') +
    '\n;\n' +
    fs.readFileSync(path.join(publicSrc, 'term-font.js'), 'utf8');
  const bootMin = esbuild.transformSync(bootRaw, {
    loader: 'js',
    minify: true,
    target: ['es2020', 'safari15'],
  }).code;
  const bootName = `boot-${shortHash(bootMin)}.js`;
  fs.writeFileSync(path.join(muxOut, bootName), bootMin, 'utf8');

  // 2. Combined stylesheet (xterm.css + style.css), preserving ./fonts/ URLs.
  const cssRaw =
    fs.readFileSync(path.join(vendorSrc, 'xterm', 'css', 'xterm.css'), 'utf8') +
    '\n' +
    fs.readFileSync(path.join(publicSrc, 'style.css'), 'utf8');
  const cssMin = esbuild.transformSync(cssRaw, {
    loader: 'css',
    minify: true,
  }).code;
  const styleName = `style-${shortHash(cssMin)}.css`;
  fs.writeFileSync(path.join(muxOut, styleName), cssMin, 'utf8');

  // 3. Single ES module bundle (app.js + reach-notice.js + xterm & addons).
  // Keep ./vendor/hljs/* external so syntax highlight grammars stay lazy-loaded.
  const vendorPlugin = {
    name: 'veratheon-vendor',
    setup(build) {
      build.onResolve({ filter: /^\.\/vendor\// }, (args) => {
        if (args.path.startsWith('./vendor/hljs/')) {
          return { path: args.path, external: true };
        }
        return { path: path.join(vendorSrc, args.path.slice('./vendor/'.length)) };
      });
    },
  };
  const appBuild = await esbuild.build({
    stdin: {
      contents: "import './app.js';\nimport './reach-notice.js';\n",
      resolveDir: publicSrc,
      loader: 'js',
    },
    bundle: true,
    format: 'esm',
    minify: true,
    target: ['es2022', 'safari16', 'chrome110', 'firefox110'],
    external: ['./vendor/hljs/*'],
    write: false,
    plugins: [vendorPlugin],
  });
  if (!appBuild.outputFiles || appBuild.outputFiles.length !== 1) {
    throw new Error('esbuild did not produce a single app bundle');
  }
  const appBytes = appBuild.outputFiles[0].contents;
  const appName = `app-${shortHash(appBytes)}.js`;
  fs.writeFileSync(path.join(muxOut, appName), appBytes);

  return {
    boot: bootName,
    bootBytes: Buffer.byteLength(bootMin),
    style: styleName,
    styleBytes: Buffer.byteLength(cssMin),
    app: appName,
    appBytes: appBytes.byteLength,
  };
}

function buildIconSprite() {
  const vocab = JSON.parse(fs.readFileSync(path.join(iconsSrc, 'icons.json'), 'utf8'));
  const ids = Object.keys(vocab.icons).sort();
  const keepAttrs = ['viewBox', 'fill', 'stroke', 'stroke-linecap', 'stroke-linejoin'];
  let out = '<svg id="icon-sprite" xmlns="http://www.w3.org/2000/svg" aria-hidden="true" hidden>';
  for (const id of ids) {
    const entry = vocab.icons[id];
    const sub = entry.custom ? vocab.custom.dir : vocab.web.dir;
    const svgText = fs.readFileSync(path.join(iconsSrc, sub, `${entry.web}.svg`), 'utf8');
    const m = /<svg\b([^>]*)>([\s\S]*?)<\/svg>/.exec(svgText);
    if (!m) throw new Error(`icon ${id}: missing <svg>`);
    let attrs = '';
    for (const k of keepAttrs) {
      const am = new RegExp(`\\s${k}="([^"]*)"`).exec(m[1]);
      if (am) attrs += ` ${k}="${am[1]}"`;
    }
    const body = m[2]
      .replace(/<!--[\s\S]*?-->/g, '')
      .split('\n')
      .map((l) => l.trim())
      .filter(Boolean)
      .join('');
    out += `<symbol id="i-${id}"${attrs}>${body}</symbol>`;
  }
  out += '</svg>';
  return out;
}

function buildFontsMeta() {
  const fontsDir = path.join(publicSrc, 'fonts');
  const packs = [];
  for (const entry of fs.readdirSync(fontsDir, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const jsonPath = path.join(fontsDir, entry.name, 'font.json');
    if (!fs.existsSync(jsonPath)) continue;
    const raw = JSON.parse(fs.readFileSync(jsonPath, 'utf8'));
    if (!raw.id || !raw.name) continue;
    const family = raw.family || `Veratheon ${raw.name}`;
    const faces = (raw.faces || [])
      .filter((f) => f.file)
      .map((f) => ({
        url: `/mux/fonts/${entry.name}/${f.file}`,
        weight: f.weight ?? 400,
        ...(f.weightMax ? { weightMax: f.weightMax } : {}),
        style: f.style || 'normal',
        format: f.format || 'woff2',
      }));
    packs.push({
      id: raw.id,
      name: raw.name,
      family,
      faces,
      preview: raw.preview ? `/mux/fonts/${entry.name}/${raw.preview}` : null,
      weight: raw.weight ?? 400,
      boldWeight: raw.boldWeight ?? 700,
      lineHeight: raw.lineHeight ?? 1.12,
    });
  }
  packs.sort((a, b) => a.name.localeCompare(b.name));
  const payload = { default: 'jetbrains-mono', packs };
  const esc = JSON.stringify(payload)
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
  return `<meta name="veratheon-fonts" content="${esc}">`;
}

function replaceRequired(html, pattern, replacement, label) {
  if (!pattern.test(html)) {
    throw new Error(`sync-cloud-mux: could not locate ${label} in web/assets/public/index.html`);
  }
  return html.replace(pattern, replacement);
}

function buildTemplate(bundles) {
  let html = fs.readFileSync(path.join(publicSrc, 'index.html'), 'utf8');
  const sprite = buildIconSprite();
  const fontsMeta = buildFontsMeta();

  // Replace individual unbundled JS/CSS tags with content-hashed bundles.
  html = replaceRequired(
    html,
    /<script src="\/motion-boot\.js"><\/script>\s*<script src="\/term-font\.js"><\/script>/,
    `<script src="/mux/${bundles.boot}"></script>`,
    'boot scripts',
  );
  html = replaceRequired(
    html,
    /<link rel="stylesheet" href="\/vendor\/xterm\/css\/xterm\.css">\s*<link rel="stylesheet" href="\/style\.css">/,
    `<link rel="stylesheet" href="/mux/${bundles.style}">`,
    'stylesheets',
  );
  html = replaceRequired(
    html,
    /<script type="module" src="\/app\.js"><\/script>\s*<script type="module" src="\/reach-notice\.js"><\/script>/,
    `<script type="module" src="/mux/${bundles.app}"></script>`,
    'module scripts',
  );

  // Keep <link rel="manifest" href="/manifest.webmanifest"> so installing from /app/[slug]
  // installs the unified veratheon.com PWA (start_url: /app).
  // Rewrite remaining root-relative static asset links to /mux/... and brand link to /app.
  html = html
    .replace(/href="https:\/\/veratheon\.com"/g, 'href="/app"')
    .replace(/(href|src)="\/(?!mux\/)([^"]+\.(?:svg|png|ico|js|css))"/g, '$1="/mux/$2"');

  // Inject fonts meta and per-request host meta placeholder inside <head>.
  html = html.replace('<head>', `<head>\n<!--VERATHEON_HOST_META-->\n${fontsMeta}`);

  // Inject SVG icon sprite right after <body>.
  html = html.replace('<body>', `<body>\n${sprite}`);

  const ts = `// AUTO-GENERATED by scripts/sync-cloud-mux.mjs — do not edit by hand.\nexport const MUX_SHELL_HTML = ${JSON.stringify(html)};\n`;
  fs.mkdirSync(path.dirname(templateOut), { recursive: true });
  fs.writeFileSync(templateOut, ts, 'utf8');
}

// Clean output dir, build hashed bundles, and copy runtime-only static assets.
fs.rmSync(muxOut, { recursive: true, force: true });
const bundles = await buildBundles();
for (const name of MUX_STATIC_FILES) {
  const from = path.join(publicSrc, name);
  if (fs.existsSync(from)) fs.copyFileSync(from, path.join(muxOut, name));
}
copyDir(path.join(publicSrc, 'fonts'), path.join(muxOut, 'fonts'));
copyDir(path.join(vendorSrc, 'hljs'), path.join(muxOut, 'vendor', 'hljs'));
copyDir(path.join(iconsSrc, 'agents'), path.join(muxOut, 'icons', 'agents'));
for (const name of ROOT_PWA_ICONS) {
  const from = path.join(publicSrc, name);
  if (fs.existsSync(from)) fs.copyFileSync(from, path.join(cloudPublic, name));
}
buildTemplate(bundles);

const kb = (n) => `${(n / 1024).toFixed(1)} KB`;
console.log(
  `Synced bundled multiplexer assets -> cloud/web/public/mux (${bundles.boot} ${kb(bundles.bootBytes)}, ${bundles.style} ${kb(bundles.styleBytes)}, ${bundles.app} ${kb(bundles.appBytes)})`,
);
