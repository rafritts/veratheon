#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PREFIX="${VERATHEON_PREFIX:-$HOME/.local/bin}"

if ! command -v tmux >/dev/null 2>&1; then
  echo "veratheon install: tmux 3.4+ is required (install via brew install tmux or apt install tmux)." >&2
  exit 1
fi
if ! command -v tailscale >/dev/null 2>&1 && [ ! -x "/Applications/Tailscale.app/Contents/MacOS/Tailscale" ]; then
  echo "veratheon install: Tailscale is required (install from https://tailscale.com/download and sign in with tailscale up)." >&2
  exit 1
fi

if [ ! -x "$ROOT/bin/veratheon" ]; then
  echo "Building veratheon..."
  (cd "$ROOT" && make build)
fi

mkdir -p "$PREFIX"
install -m 755 "$ROOT/bin/veratheon" "$PREFIX/veratheon"
install -m 755 "$ROOT/bin/vthlog" "$PREFIX/vthlog"
INSTALLED="veratheon and vthlog"
if [ -x "$ROOT/bin/veratheon-tray" ]; then
  install -m 755 "$ROOT/bin/veratheon-tray" "$PREFIX/veratheon-tray"
  INSTALLED="veratheon, vthlog, and veratheon-tray"
fi
echo "Installed $INSTALLED to $PREFIX"

case "$(uname -s)" in
  Darwin)
    PLIST="$HOME/Library/LaunchAgents/com.veratheon.server.plist"
    mkdir -p "$(dirname "$PLIST")"
    install -d -m 700 "$HOME/.veratheon"
    cat >"$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.veratheon.server</string>
  <key>ProgramArguments</key>
  <array>
    <string>$PREFIX/veratheon</string>
    <string>serve</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>$HOME/.veratheon/server.log</string>
  <key>StandardErrorPath</key><string>$HOME/.veratheon/server.log</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:$PREFIX</string>
  </dict>
</dict>
</plist>
EOF
    echo "Wrote launchd user agent: $PLIST"
    ;;
  Linux)
    UNIT="$HOME/.config/systemd/user/veratheon.service"
    mkdir -p "$(dirname "$UNIT")"
    cat >"$UNIT" <<EOF
[Unit]
Description=Veratheon terminal multiplexer and local workspace server
After=network-online.target

[Service]
ExecStart="$PREFIX/veratheon" serve
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
EOF
    systemctl --user daemon-reload || true
    echo "Wrote systemd user unit: $UNIT"
    ;;
esac

echo "Next steps:"
echo "  1. Ensure $PREFIX is on your PATH"
echo "  2. Sign in to Tailscale if you haven't already: tailscale up"
echo "  3. Start the server (auto-configures Tailscale Serve): veratheon start"
echo "  4. Optional — link to veratheon.com: veratheon login"
echo "  5. Add MCP server to your coding agent: veratheon mcp"
