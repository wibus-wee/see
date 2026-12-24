# Security Policy

## Reporting a Vulnerability

Please report suspected security vulnerabilities privately using [GitHub Security Advisories](https://github.com/wibus-wee/see/security/advisories/new) instead of opening a public issue. Include:

- See version and installation channel (`Help / See -> Copy Diagnostic Info`)
- Operating system, architecture, and filesystem/environment context
- Minimal reproduction steps or proof of concept

For architectural boundaries and untrusted-workspace invariants, see [`SECURITY-THREAT-MODEL.md`](./SECURITY-THREAT-MODEL.md).

## Signed Release Verification

Official release artifacts published at [GitHub Releases](https://github.com/wibus-wee/see/releases) include:

1. **In-app update archives and manifests (`update-<os>-<arch>.json`)** signed with the Ed25519 key embedded in [`mygo.json`](./mygo.json) (`updates.publicKey`).
2. **Unified `SHA256SUMS`** covering every installer (`.dmg`, `-setup-*.exe`, `.deb`), portable archive (`.tar.gz`), update delta (`.delta`), and update manifest (`.json`).
3. **SLSA build provenance attestations** generated during the protected tag-release workflow.

To verify downloaded artifacts locally:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing
```

## Privacy & Zero Silent Telemetry

See sends **no background analytics, crash uploads, or usage telemetry** by default:

- Frame timing diagnostics (`SEE_FRAME_DIAG=1`) stay local on stderr only when explicitly enabled.
- WakaTime activity tracking stays disabled unless you explicitly save an API key in **Settings -> WakaTime**, and reports only in trusted workspaces.
- Update checks fetch version metadata only; externally rendered release notes strip scripts and remote tracking images before display.
