import { NextResponse } from 'next/server';

const SCRIPT = `#!/usr/bin/env sh
set -eu

REPO="https://github.com/rafritts/veratheon.git"
DIR="\${VERATHEON_SRC:-\$HOME/.local/src/veratheon}"
PREFIX="\${VERATHEON_PREFIX:-\$HOME/.local/bin}"

if ! command -v tmux >/dev/null 2>&1; then
  echo "veratheon: tmux 3.4+ is required (brew install tmux / apt install tmux)." >&2
  exit 1
fi
if ! command -v tailscale >/dev/null 2>&1 && [ ! -x "/Applications/Tailscale.app/Contents/MacOS/Tailscale" ]; then
  echo "veratheon: Tailscale is required (https://tailscale.com/download)." >&2
  exit 1
fi
if ! command -v go >/dev/null 2>&1; then
  echo "veratheon: Go 1.27+ is required to build from source (https://go.dev/dl)." >&2
  exit 1
fi
if ! command -v git >/dev/null 2>&1 || ! command -v make >/dev/null 2>&1; then
  echo "veratheon: git and make are required to build from source." >&2
  exit 1
fi

mkdir -p "$(dirname "$DIR")"
if [ -d "$DIR/.git" ]; then
  echo "Updating Veratheon source in $DIR..."
  git -C "$DIR" pull --ff-only
else
  echo "Cloning Veratheon into $DIR..."
  git clone --depth 1 "$REPO" "$DIR"
fi

echo "Building veratheon, vthlog, and veratheon-tray..."
(cd "$DIR" && make build && VERATHEON_PREFIX="$PREFIX" ./scripts/install.sh)

echo ""
echo "Installed to $PREFIX. Quick start:"
echo "  veratheon start      # start on :8372 & auto-publish via Tailscale Serve"
echo "  veratheon link       # link this machine to veratheon.com"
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
