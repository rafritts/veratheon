# Security Policy

## Reporting a Vulnerability

Veratheon provides remote terminal access, so we take security reports seriously.

**Please do not open a public GitHub issue for security vulnerabilities.**

Instead, report vulnerabilities privately through **GitHub Private Vulnerability Reporting**:

- https://github.com/rafritts/veratheon/security/advisories/new

Please include:
- Affected component (`veratheon` binary, `veratheon-tray`, embedded web UI, MCP server, or `veratheon.com` control plane)
- Version or commit SHA (`veratheon version`)
- Clear reproduction steps or proof of concept
- Expected security impact

## Supported Versions

Security fixes are released on the latest `v0.x` release tag and deployed continuously to `https://veratheon.com`.

## Verifying Releases

Every official release tarball and binary includes SHA-256 checksums (`checksums.txt`) and SLSA build provenance attestations:

```sh
gh attestation verify ~/.local/bin/veratheon --repo rafritts/veratheon
```
