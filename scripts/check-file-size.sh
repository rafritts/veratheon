#!/usr/bin/env bash
# Fails when a hand-written Go file is over the hard limit.
# Exempt: tests, generated files, and files whose first line is "// size-ok: <reason>".
set -euo pipefail
limit=${1:-500}
bad=0
while IFS= read -r f; do
  [ -f "$f" ] || continue
  case "$f" in *_test.go|*.gen.go) continue ;; esac
  head -1 "$f" | grep -q '^// size-ok: .' && continue
  n=$(wc -l < "$f")
  if [ "$n" -gt "$limit" ]; then
    echo "too long: $f ($n lines, limit $limit). Split it by responsibility."
    bad=1
  fi
done < <(git ls-files -co --exclude-standard '*.go')
exit $bad
