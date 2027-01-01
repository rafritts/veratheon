import { NextResponse } from 'next/server';

const SCRIPT = `#!/usr/bin/env sh
set -eu

REPO="rafritts/veratheon"
PREFIX="\${VERATHEON_PREFIX:-\$HOME/.local/bin}"
VERSION="\${VERATHEON_VERSION:-}"

need() {
  if ! command -v "\$1" >/dev/null 2>&1; then
    echo "veratheon: \$2" >&2
    exit 1
  fi
}

need curl "curl is required to download release binaries."
need tar "tar is required to unpack release binaries."
need tmux "tmux 3.4+ is required (brew install tmux / apt install tmux)."
check_tmux_version() {
  TMUX_VER="\$(tmux -V 2>/dev/null || true)"
  case "\$TMUX_VER" in
    *master*) return 0 ;;
  esac
  TMUX_NUM="\$(printf '%s' "\$TMUX_VER" | sed -n 's/^[^0-9]*\\([0-9][0-9]*\\.[0-9][0-9]*\\).*/\\1/p')"
  if [ -n "\$TMUX_NUM" ]; then
    TMUX_MAJ="\${TMUX_NUM%%.*}"
    TMUX_MIN="\${TMUX_NUM#*.}"
    if [ "\$TMUX_MAJ" -lt 3 ] || { [ "\$TMUX_MAJ" -eq 3 ] && [ "\$TMUX_MIN" -lt 4 ]; }; then
      echo "veratheon: tmux 3.4+ is required (found '\$TMUX_VER'). Upgrade tmux before installing." >&2
      exit 1
    fi
  fi
}
check_tmux_version
has_tailscale() {
  command -v tailscale >/dev/null 2>&1 ||
    command -v tailscale.exe >/dev/null 2>&1 ||
    [ -x "/Applications/Tailscale.app/Contents/MacOS/Tailscale" ] ||
    [ -x "/mnt/c/Program Files/Tailscale/tailscale.exe" ] ||
    [ -x "/mnt/c/Program Files (x86)/Tailscale/tailscale.exe" ]
}

if ! has_tailscale; then
  echo "veratheon: Tailscale is required (https://tailscale.com/download)." >&2
  exit 1
fi

case "\$(uname -s)" in
  Darwin) OS="darwin" ;;
  Linux)  OS="linux" ;;
  *)
    echo "veratheon: unsupported OS '\$(uname -s)' (macOS and Linux are supported)." >&2
    exit 1
    ;;
esac

case "\$(uname -m)" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *)
    echo "veratheon: unsupported architecture '\$(uname -m)' (arm64 and amd64 are supported)." >&2
    exit 1
    ;;
esac

if command -v sha256sum >/dev/null 2>&1; then
  sha256_file() { sha256sum "\$1" | awk '{print \$1}'; }
elif command -v shasum >/dev/null 2>&1; then
  sha256_file() { shasum -a 256 "\$1" | awk '{print \$1}'; }
else
  echo "veratheon: sha256sum or shasum is required to verify the download." >&2
  exit 1
fi

if [ -n "\$VERSION" ]; then
  case "\$VERSION" in
    v*) ;;
    *) VERSION="v\$VERSION" ;;
  esac
else
  LATEST_URL="\$(curl --proto '=https' --tlsv1.2 -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/\${REPO}/releases/latest")"
  VERSION="\${LATEST_URL##*/tag/}"
fi

if ! printf '%s' "\$VERSION" | grep -Eq '^v[0-9]+\\.[0-9]+\\.[0-9]+(-[A-Za-z0-9.]+)?\$'; then
  echo "veratheon: invalid release version '\$VERSION' (expected e.g. v0.1.8)." >&2
  exit 1
fi
BASE_URL="https://github.com/\${REPO}/releases/download/\${VERSION}"

ASSET="veratheon_\${OS}_\${ARCH}.tar.gz"
WORK="\$(mktemp -d "\$HOME/.veratheon-install.XXXXXX")"
chmod 700 "\$WORK"
STAGE_BIN=""
STAGE_TRAY=""
cleanup() {
  rc=\$?
  trap - EXIT INT TERM
  if [ -n "\${WORK:-}" ]; then rm -rf "\$WORK"; fi
  if [ -n "\${STAGE_BIN:-}" ]; then rm -f "\$STAGE_BIN"; fi
  if [ -n "\${STAGE_TRAY:-}" ]; then rm -f "\$STAGE_TRAY"; fi
  exit "\$rc"
}
on_signal() {
  trap - EXIT INT TERM
  if [ -n "\${WORK:-}" ]; then rm -rf "\$WORK"; fi
  if [ -n "\${STAGE_BIN:-}" ]; then rm -f "\$STAGE_BIN"; fi
  if [ -n "\${STAGE_TRAY:-}" ]; then rm -f "\$STAGE_TRAY"; fi
  exit 130
}
trap cleanup EXIT
trap on_signal INT TERM

echo "Downloading \${ASSET} (\${VERSION})..."
curl --proto '=https' --tlsv1.2 -fsSL "\${BASE_URL}/\${ASSET}" -o "\$WORK/\$ASSET"
curl --proto '=https' --tlsv1.2 -fsSL "\${BASE_URL}/checksums.txt" -o "\$WORK/checksums.txt"

EXPECTED="\$(awk -v f="\$ASSET" '\$2 == f || \$2 == ("*" f) { print \$1; exit }' "\$WORK/checksums.txt")"
if [ -z "\$EXPECTED" ]; then
  echo "veratheon: could not find checksum for \$ASSET in checksums.txt." >&2
  exit 1
fi
ACTUAL="\$(sha256_file "\$WORK/\$ASSET")"
if [ "\$ACTUAL" != "\$EXPECTED" ]; then
  echo "veratheon: SHA-256 mismatch for \$ASSET!" >&2
  echo "  expected: \$EXPECTED" >&2
  echo "  actual:   \$ACTUAL" >&2
  exit 1
fi
echo "Verified SHA-256 (\$(printf '%.12s' "\$ACTUAL")...)."

if [ "\${VERATHEON_VERIFY_ATTESTATION:-0}" = "1" ]; then
  need gh "gh CLI is required when VERATHEON_VERIFY_ATTESTATION=1."
  gh attestation verify "\$WORK/\$ASSET" --repo "\$REPO"
fi

tar -xzf "\$WORK/\$ASSET" -C "\$WORK" veratheon veratheon-tray
for b in veratheon veratheon-tray; do
  if [ ! -f "\$WORK/\$b" ] || [ -L "\$WORK/\$b" ]; then
    echo "veratheon: extracted \$b is not a regular file." >&2
    exit 1
  fi
done

mkdir -p "\$PREFIX"
STAGE_BIN="\$(mktemp "\$PREFIX/.veratheon.new.XXXXXX")"
STAGE_TRAY="\$(mktemp "\$PREFIX/.veratheon-tray.new.XXXXXX")"
cp "\$WORK/veratheon" "\$STAGE_BIN"
chmod 755 "\$STAGE_BIN"
mv -f "\$STAGE_BIN" "\$PREFIX/veratheon"
STAGE_BIN=""
cp "\$WORK/veratheon-tray" "\$STAGE_TRAY"
chmod 755 "\$STAGE_TRAY"
mv -f "\$STAGE_TRAY" "\$PREFIX/veratheon-tray"
STAGE_TRAY=""
echo "Installed veratheon and veratheon-tray to \$PREFIX"

xml_escape() {
  printf '%s' "\$1" | sed -e 's/&/\\&amp;/g' -e 's/</\\&lt;/g' -e 's/>/\\&gt;/g' -e 's/"/\\&quot;/g' -e "s/'/\\&apos;/g"
}

case "\$OS" in
  darwin)
    PLIST="\$HOME/Library/LaunchAgents/com.veratheon.server.plist"
    mkdir -p "\$(dirname "\$PLIST")"
    install -d -m 700 "\$HOME/.veratheon"
    XML_PREFIX="\$(xml_escape "\$PREFIX")"
    XML_HOME="\$(xml_escape "\$HOME")"
    cat >"\$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.veratheon.server</string>
  <key>ProgramArguments</key>
  <array>
    <string>\$XML_PREFIX/veratheon</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>\$XML_HOME/.veratheon/server.log</string>
  <key>StandardErrorPath</key><string>\$XML_HOME/.veratheon/server.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:\$XML_PREFIX</string>
    <key>VERATHEON_SERVICE</key><string>launchd</string>
  </dict>
</dict>
</plist>
EOF
    echo "Wrote launchd user agent: \$PLIST"
    ;;
  linux)
    UNIT="\$HOME/.config/systemd/user/veratheon.service"
    mkdir -p "\$(dirname "\$UNIT")"
    install -d -m 700 "\$HOME/.veratheon"
    cat >"\$UNIT" <<EOF
[Unit]
Description=Veratheon terminal multiplexer and MCP server
After=network-online.target

[Service]
Environment=VERATHEON_SERVICE=systemd
Environment="PATH=\$PREFIX:\$HOME/.local/bin:/home/linuxbrew/.linuxbrew/bin:/usr/local/bin:/usr/bin:/bin"
ExecStart="\$PREFIX/veratheon" serve
StandardOutput=append:\$HOME/.veratheon/server.log
StandardError=append:\$HOME/.veratheon/server.log
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
EOF
    if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
      systemctl --user daemon-reload >/dev/null 2>&1 || true
      systemctl --user enable veratheon.service >/dev/null 2>&1 || true
    fi
    echo "Wrote systemd user unit: \$UNIT"
    ;;
esac

if "\$PREFIX/veratheon" status 2>/dev/null | grep -q '^Server:[[:space:]]*running'; then
  echo "Restarting running Veratheon server..."
  "\$PREFIX/veratheon" restart || true
fi

INSTALLED_VER="\$("\$PREFIX/veratheon" version 2>/dev/null || true)"
echo ""
[ -n "\$INSTALLED_VER" ] && echo "Ready: \$INSTALLED_VER"
case ":\$PATH:" in
  *":\$PREFIX:"*) ;;
  *) echo "Note: add \$PREFIX to your PATH (e.g. export PATH=\"\$PREFIX:\\\$PATH\")." ;;
esac
echo "Quick start:"
echo "  veratheon start      # start on :8372 & auto-publish via Tailscale Serve"
echo "  veratheon link       # link this machine to veratheon.com"
echo "  veratheon mcp setup  # connect Antigravity / Claude Code / Codex / Gemini"
echo "  veratheon tray on    # macOS menu bar / Linux tray icon"
`;

export function GET() {
  return new NextResponse(SCRIPT, {
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
      'X-Content-Type-Options': 'nosniff',
      'Cache-Control': 'public, max-age=300',
    },
  });
}
