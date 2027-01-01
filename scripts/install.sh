#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PREFIX="${VERATHEON_PREFIX:-$HOME/.local/bin}"

if ! command -v tmux >/dev/null 2>&1; then
  echo "veratheon install: tmux 3.4+ is required (install via brew install tmux or apt install tmux)." >&2
  exit 1
fi
TMUX_VER="$(tmux -V 2>/dev/null || true)"
case "$TMUX_VER" in
  *master*) ;;
  *)
    TMUX_NUM="$(printf '%s' "$TMUX_VER" | sed -n 's/^[^0-9]*\([0-9][0-9]*\.[0-9][0-9]*\).*/\1/p')"
    if [ -n "$TMUX_NUM" ]; then
      TMUX_MAJ="${TMUX_NUM%%.*}"
      TMUX_MIN="${TMUX_NUM#*.}"
      if [ "$TMUX_MAJ" -lt 3 ] || { [ "$TMUX_MAJ" -eq 3 ] && [ "$TMUX_MIN" -lt 4 ]; }; then
        echo "veratheon install: tmux 3.4+ is required (found '$TMUX_VER'). Upgrade tmux before installing." >&2
        exit 1
      fi
    fi
    ;;
esac
if ! command -v tailscale >/dev/null 2>&1 &&
   ! command -v tailscale.exe >/dev/null 2>&1 &&
   [ ! -x "/Applications/Tailscale.app/Contents/MacOS/Tailscale" ] &&
   [ ! -x "/mnt/c/Program Files/Tailscale/tailscale.exe" ] &&
   [ ! -x "/mnt/c/Program Files (x86)/Tailscale/tailscale.exe" ]; then
  echo "veratheon install: Tailscale is required (install from https://tailscale.com/download and sign in with tailscale up)." >&2
  exit 1
fi

if [ ! -x "$ROOT/bin/veratheon" ]; then
  echo "Building veratheon..."
  (cd "$ROOT" && make build)
fi

mkdir -p "$PREFIX"
if [ ! "$ROOT/bin/veratheon" -ef "$PREFIX/veratheon" ]; then
  install -m 755 "$ROOT/bin/veratheon" "$PREFIX/veratheon"
fi
INSTALLED="veratheon"
if [ -x "$ROOT/bin/veratheon-tray" ]; then
  if [ ! "$ROOT/bin/veratheon-tray" -ef "$PREFIX/veratheon-tray" ]; then
    install -m 755 "$ROOT/bin/veratheon-tray" "$PREFIX/veratheon-tray"
  fi
  INSTALLED="veratheon and veratheon-tray"
fi
echo "Installed $INSTALLED to $PREFIX"

xml_escape() {
  printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/"/\&quot;/g' -e "s/'/\&apos;/g"
}

case "$(uname -s)" in
  Darwin)
    PLIST="$HOME/Library/LaunchAgents/com.veratheon.server.plist"
    mkdir -p "$(dirname "$PLIST")"
    install -d -m 700 "$HOME/.veratheon"
    XML_PREFIX="$(xml_escape "$PREFIX")"
    XML_HOME="$(xml_escape "$HOME")"
    cat >"$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.veratheon.server</string>
  <key>ProgramArguments</key>
  <array>
    <string>$XML_PREFIX/veratheon</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>$XML_HOME/.veratheon/server.log</string>
  <key>StandardErrorPath</key><string>$XML_HOME/.veratheon/server.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:$XML_PREFIX</string>
    <key>VERATHEON_SERVICE</key><string>launchd</string>
  </dict>
</dict>
</plist>
EOF
    echo "Wrote launchd user agent: $PLIST"
    ;;
  Linux)
    UNIT="$HOME/.config/systemd/user/veratheon.service"
    mkdir -p "$(dirname "$UNIT")"
    install -d -m 700 "$HOME/.veratheon"
    cat >"$UNIT" <<EOF
[Unit]
Description=Veratheon terminal multiplexer and MCP server
After=network-online.target

[Service]
Environment=VERATHEON_SERVICE=systemd
Environment="PATH=$PREFIX:$HOME/.local/bin:/home/linuxbrew/.linuxbrew/bin:/usr/local/bin:/usr/bin:/bin"
ExecStart="$PREFIX/veratheon" serve
StandardOutput=append:$HOME/.veratheon/server.log
StandardError=append:$HOME/.veratheon/server.log
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
EOF
    if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
      systemctl --user daemon-reload >/dev/null 2>&1 || true
      systemctl --user enable veratheon.service >/dev/null 2>&1 || true
    fi
    echo "Wrote systemd user unit: $UNIT"
    ;;
esac

if "$PREFIX/veratheon" status 2>/dev/null | grep -q '^Server:[[:space:]]*running'; then
  echo "Restarting running Veratheon server..."
  "$PREFIX/veratheon" restart || true
fi

echo "Next steps:"
echo "  1. Ensure $PREFIX is on your PATH"
echo "  2. Sign in to Tailscale if you haven't already: tailscale up"
echo "  3. Start the server (auto-configures Tailscale Serve): veratheon start"
echo "  4. Optional — link to veratheon.com: veratheon link"
echo "  5. Register MCP server in your coding agents: veratheon mcp setup"
