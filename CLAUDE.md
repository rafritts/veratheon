# CLAUDE.md — Veratheon

## Architecture

Single pure-Go binary (`cmd/veratheon`) with embedded vanilla JS/CSS + xterm.js frontend (`web/assets/`, embedded via `web/embed.go`):

- `internal/app/`: HTTP/WS router, security guards (Host/Origin/CORS/Sec-Fetch-Site/CSP), static asset injection, server overview, push announcements, graceful shutdown.
- `internal/mux/`: Terminal multiplexer core (`tmux`, `control`, `input`, `tty`, `agents`, `preview`, `attention`, `files`, `hostcfg`, `agenthub`, `peers`, `push`, `sessions`).
- `internal/tailnet/`: In-process `tsnet` Tailscale node, caller gate, and loopback proxy.
- `internal/localws/` + `internal/storage/fsstore` + `internal/storage/fslock` + `internal/blobs/fsblobs`: Zero-cloud local Veratheon SQLite workspace engine under `~/.veratheon/`.
- `internal/mcp/unified/`: Single unified MCP server (Streamable HTTP `POST /mcp` + stdio bridge `veratheon mcp`). Exposes 6 core verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`) by default and dynamically adds Veratheon workspace verbs when a workspace is attached.
- `cloud/web/`: Next.js control plane (`https://veratheon.com`) backed by Supabase Auth + RLS (`cloud/supabase/`). Static multiplexer shell is synced from `web/assets/` via `make sync-cloud`.

## Rules & Guards (`make check` enforces all of these)

1. **500-line hard limit** per `.go` file (`./scripts/check-file-size.sh 500`). Split by responsibility; never create `utils`/`common`/`helpers`/`misc`.
2. **Words (`test/guard/vocabulary_test.go`):** Always use **Rule** and **Convention** for workspace concepts (and **Grant** only for the terminal write switch) — never use forbidden synonyms in code, comments, or MCP text.
3. **Errors & Logs (`test/guard/logging_test.go`):** Under `internal/`, construct errors with `obs.E(code, msg, cause)` using codes from `internal/obs/codes.go` — never `errors.New`, and never direct `log`/`fmt.Print` outside `internal/obs` and `cmd/` mains.
4. **Never log user content:** Terminal output, file contents, and workspace text are never written to logs.
5. **Theme purity (`web/theme_test.go`):** Every UI color lives inside the two theme blocks in `web/assets/public/style.css` (`#101010` dark, `#F5F2EC` light) and meets WCAG AA >= 4.5:1.
