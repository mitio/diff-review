# diff-review as one self-updating Go binary

## Why

Central delivery and automatic updates, with data staying on the user's machine. Today users need Node 24, a clone,
`npm install` and `git pull` + `server restart` to update.

## Goals

- One static binary per platform (darwin/linux × arm64/amd64) holding the server, the CLI and the built UI.
- Same behaviour, URLs, API and on-disk state (`~/.local/state/diff-review`) as the Node version: existing comments
  and pastes keep working.
- Updates itself from this repo's GitHub Releases, verified against SHA-256 checksums.
- Public repo CI: tests, CodeQL, govulncheck, Dependabot, release workflow with build provenance attestations.
- Fewer dependencies: Go standard library only; Node is needed only to build the UI.

## Non-goals / anti-goals

- No hosted service, telemetry or data leaving the machine except GitHub API calls (as today) and the update check
  (one unauthenticated request to the releases API, can be turned off).
- No Windows build for now (detached server, paths); easy to add later.
- No macOS notarization (needs an Apple developer account). Binaries installed with `install.sh` or
  `diff-review update` carry no quarantine flag, so Gatekeeper does not block them.

## Approaches considered

1. **Go rewrite of server + CLI, UI embedded with `embed`** (chosen). Small (≈650 lines of TS to port), stdlib-only,
   trivial cross-compiling, ~10 MB binaries.
2. Node single-executable application: no rewrite, but ~100 MB binaries, per-platform Node builds, re-signing on
   macOS, and Node stays a dependency of the build and the attack surface.
3. Bun/Deno `compile`: easy, but ~60 MB binaries and a new runtime dependency.

## Design

- `cmd/diff-review`: CLI (same commands as `bin/diff-review.ts`), plus `serve` (foreground), `update` and `version`.
  The CLI starts `serve` detached from its own executable. If the running server reports a different version than
  the CLI (after an update), the CLI restarts it.
- `internal/server`: port of `server/server.ts` (same routes, guards, allowlist, limits).
- `internal/refs`, `internal/export`: ports of the parts of `src/lib/refs.ts` and `src/lib/export.ts` the CLI uses.
  Shared golden fixtures in `testdata/` are checked by both vitest and `go test` so the two stay in step.
- `internal/web`: the Vite build output (`internal/web/build/dist`) embedded into the binary.
- `internal/update`: reads the latest release, downloads `diff-review-<os>-<arch>.gz` (or the plain binary when a release has no `.gz`),
  checks both against `SHA256SUMS`,
  and atomically replaces the executable. The background server checks once a day and applies updates on its own;
  `DIFF_REVIEW_NO_UPDATE=1` turns that off. Dev builds (version `dev`) never update.
- Token: `gh auth token` as today; without `gh`, `GH_TOKEN` / `GITHUB_TOKEN`.
- Install: `install.sh` downloads and verifies the binary into `~/.local/bin` and links `dr`.

## Left to the builder

Workflow details, action pinning, test structure, error wording.
