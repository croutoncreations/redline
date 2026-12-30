# Agent instructions

Redline is a local Go service (loopback HTTP API + SQLite) that watches Codex/Claude/Cursor
allowances and dispatches queued agent jobs when there is spare capacity, with a macOS menu-bar
app, an Android app, and an optional Cloudflare relay. Jobs are called *tasks* in the CLI and API
and *jobs* in the dashboard and README.

## Layout

- `cmd/redline`: the single binary (service, CLI, MCP). `cmd/green-lane-*`: repo PR automation,
  not part of the product (see `docs/green-lane-shadow.md`).
- `plugins/redline/`: Claude Code plugin packaging for `redline mcp` (local only; see
  `docs/claude-code-plugin.md`). Do not submit it to external marketplaces unless asked.
- `internal/`: all Go packages. `internal/api` is the HTTP service; the web dashboard and the `/m`
  mobile PWA are static files in `internal/api/dashboard/`, embedded via `go:embed`.
  `internal/store` owns SQLite and its migrations.
- `macos/`: SwiftPM menu-bar app that adopts or launches the bundled Go service.
- `mobile/core`: Go core compiled into the Android app with gomobile; `mobile/android`: Kotlin app.
- `relay/`: Cloudflare Worker relay (separate npm project), the untrusted part of the system.
- `tests/dashboard`: Playwright specs; `tests/macos`, `tests/android`: shell checks run in CI.
- Architecture: `docs/architecture.md`. Build/run from source: `CONTRIBUTING.md`.

## Invariants and conventions

- Only `redline serve` reads config and opens SQLite. Every other command, the MCP server, and the
  apps are clients of the local HTTP API; never open the database from them.
- Scheduling fails closed: missing or stale telemetry must produce `WAIT`/`UNKNOWN`, never `RUN`.
  Automatic dispatch stays off by default; the configured reserve is released only near expiry.
- Schema changes are new numbered migrations in `internal/store/migrations.go` recorded with
  `recordMigration`. Installed databases have already run earlier ones, so add a new migration
  (as 46 did for 45) instead of changing a shipped one.
- Changing any asset listed in `SHELL` in `internal/api/dashboard/sw.js` requires bumping its
  `CACHE` name and updating `wantCacheName`/`wantFingerprint` in
  `TestServiceWorkerCacheNameTracksShellAssets` (`internal/api/server_test.go`).
- Tests that need a fresh database use `internal/store/storetest.Open`; replaying every migration
  is slow under `-race`. Use `store.Open` when the test is about migrations or file creation.
  (Internal `package store` tests cannot import `storetest`.)
- `mobile/core` changes must keep the gomobile binding working. The AAR (`mobile/build/`) is a
  build artifact from `scripts/build-mobile-core.sh` and is never committed; Gradle guards
  `checkCoreFreshness` and `checkNoTestOnlyDeclarations` reject stale AARs and declarations used
  only by their own tests.
- Relay changes are security-sensitive: it must only forward Noise-encrypted frames it cannot read,
  and its entitlement check must not be bypassable by the caller.
- Workflow files have Go regression tests in `internal/ciworkflows`; update them with the YAML.
- Secrets: never commit `api-token`, `redline.yaml`, `google-services.json`, or service-account
  keys (CI runs `scripts/check-no-firebase-secrets.sh`). Never put credentials in error messages,
  run events, or notifications.
- User-visible changes get a fragment file in `changelog.d/<slug>.<added|changed|fixed|removed>.md`
  (see `changelog.d/README.md`) instead of editing `CHANGELOG.md` directly, to avoid cross-PR merge
  conflicts.
- Use demo mode (`docs/demo-staging.md`) for screenshots so no personal data is captured.

## Release and deploy: only when explicitly asked

- Do not push `v*` tags (CLI release + Homebrew formula, `docs/releasing.md`) or `mobile-v*` tags
  (Android Play upload, `docs/android-release.md`).
- Do not deploy the relay to production (`npm run deploy` or `wrangler deploy --env production`);
  it needs operator authorization (`relay/README.md`).

## Checks before handing back

Mirrors `.github/workflows/ci.yml`:

```bash
test -z "$(gofmt -l .)"
go vet ./...
go test -race ./...                      # several minutes; internal/api is the slow package
node --test .github/green-lane/*.test.cjs # if .github/green-lane changed
(cd relay && npm ci && npm test)          # if relay/ changed
npm ci && npm run test:dashboard          # heavy: Playwright/Chromium; if dashboard changed
swift test --package-path macos --disable-xctest  # heavy, macOS only; if macos/ changed
```

Single tests: `go test ./internal/store -run TestName`, or
`npm run test:dashboard -- tests/dashboard/dashboard.spec.js`.

CI also cross-compiles `./cmd/redline` for linux/windows (amd64, arm64) with `CGO_ENABLED=0`, so
keep platform-specific code behind build tags. The Android job (gomobile + Gradle) and macOS app
packaging scripts are heavy; leave them to CI unless asked.
