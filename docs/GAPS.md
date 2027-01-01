# Gaps

> **Scope:** Functionality that should exist, but doesn't.

---

## Packaging & Operations

- **macOS Developer ID signing & notarization** — Release binaries are ad-hoc linker-signed (`curl | sh` works cleanly, but browser-downloaded tarballs trigger macOS Gatekeeper quarantine prompts).

## Multiplexer MCP

- **Direct Streamable HTTP client identity** — `POST /mcp` runs `Stateless: true`, so `clientInfo.name` from `initialize` is forgotten on subsequent calls (degrading `whoLabel` to `"An agent"`, unlike `veratheon mcp` stdio).

## Veratheon Cloud & Web

- **Host token rotation UI & paid tier scaffolding** — No per-token management/rotation UI (re-running `veratheon link` rotates automatically) and no hosted cloud billing/plan scaffolding yet.
- **Owner custom fonts on `/app/[slug]`** — Custom fonts under `~/.veratheon/fonts/` are served locally on the host but not mirrored on `/app/[slug]`.

## Automated Test Coverage

- **Embedded JS (`web/assets/public/`) lacks headless browser/unit test suite** — No automated tests for `markdown.js`, `history.js`, `app.js` reconnect/input, `hosts.js`, `inline.js`, or touch viewport behavior.
- **Cloud Next.js integration coverage** — `cloud/web/lib/__tests__/validate.test.ts` covers validation/CSRF/rate-limiting helpers, while route handlers and React components lack end-to-end tests.
- **Expand Go CLI & mux unit coverage** — Expand coverage across `cmd/veratheon` lifecycle commands (`start`/`stop`/`status`/`logs`/`link`/`unlink`) and `internal/mux/*` edge cases.
