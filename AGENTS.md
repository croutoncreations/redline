# Agent instructions

Redline is a local Go service (loopback HTTP API + SQLite) that watches Codex/Claude/Cursor
allowances and dispatches queued agent jobs when there is spare capacity, with a macOS menu-bar
app, Android and iOS apps, a Raycast extension, and an optional Cloudflare relay. Jobs are called
*tasks* in the CLI and API and *jobs* in the dashboard and README.

## Layout

- `cmd/redline`: the shipped binary (service, CLI, MCP). `cmd/redline-claude-statusline` is an
  optional helper and `cmd/redline-demo-broker` serves the hosted mobile demos.
  `cmd/green-lane-*`: repo PR automation, not part of the product (see `docs/green-lane-shadow.md`).
- `plugins/redline/`: Claude Code plugin packaging for `redline mcp` (local only; see
  `docs/claude-code-plugin.md`). Do not submit it to external marketplaces unless asked.
- `internal/`: all Go packages. `internal/api` is the HTTP service; the web dashboard and the `/m`
  mobile PWA are static files in `internal/api/dashboard/`, embedded via `go:embed`.
  `internal/store` owns SQLite and its migrations.
- `macos/`: SwiftPM menu-bar app that adopts or launches the bundled Go service.
- `mobile/core`: Go core compiled into both phone apps with gomobile; `mobile/android`: Kotlin app;
  `mobile/ios`: SwiftUI app (`docs/ios.md`). `deploy/ios-beta`: hosted demos for both apps.
- `raycast-extension/`: Raycast extension (separate npm project, `docs/raycast.md`).
- `relay/`: Cloudflare Worker relay (separate npm project), the untrusted part of the system.
- `tests/dashboard`: Playwright specs; `tests/macos`, `tests/android`: shell checks run in CI;
  `tests/ios`: Go fixtures for the iOS tests.
- Architecture: `docs/architecture.md`. Build/run from source: `CONTRIBUTING.md`.

## Invariants and conventions

- Only `redline serve` opens the live SQLite database. Other commands, the MCP server, and the
  apps are clients of the local HTTP API; never open the database from them. The few commands that
  read config or edit accounts directly are listed at the top of `docs/cli.md`.
- Scheduling fails closed: missing or stale telemetry must produce `WAIT`/`UNKNOWN`, never `RUN`.
  Automatic dispatch stays off by default. Automatic dispatch starts no job once the 5-hour window
  is down to its configured reserve, not even near a reset or in a firesale.
- Schema changes are new numbered migrations in `internal/store/migrations.go` recorded with
  `recordMigration`. Installed databases have already run earlier ones, so add a new migration
  (as 46 did for 45) instead of changing a shipped one.
- Changing any asset listed in `SHELL` in `internal/api/dashboard/sw.js` requires bumping its
  `CACHE` name and updating `wantCacheName`/`wantFingerprint` in
  `TestServiceWorkerCacheNameTracksShellAssets` (`internal/api/server_test.go`).
- Tests that need a fresh database use `internal/store/storetest.Open`; replaying every migration
  is slow under `-race`. Use `store.Open` when the test is about migrations or file creation.
  (Internal `package store` tests cannot import `storetest`.)
- `mobile/core` changes must keep the gomobile binding working on Android and iOS. The AAR and
  XCFramework (`mobile/build/`) are build artifacts from `scripts/build-mobile-core.sh` and are
  never committed; Gradle guards `checkCoreFreshness` and `checkNoTestOnlyDeclarations` reject
  stale AARs and declarations used only by their own tests.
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

Merging to `main` releases nothing. Do these only when the owner asks:

- Push `v*` tags (CLI release + Homebrew formula, `docs/releasing.md`) or `mobile-v*` tags
  (Android Play upload, `docs/android-release.md`).
- Upload the iOS app: `ios-beta.yml` with `upload` on, or `scripts/release-ios.sh upload`
  (`docs/ios.md`).
- Publish the Mac app or its Homebrew cask (by hand, `docs/releasing.md`).
- Deploy the relay or the hosted demos: any `deploy*` script in `relay/` or `deploy/ios-beta/`, or
  `wrangler deploy` without `--dry-run` (`relay/README.md`).

## Ask or check first

- Ask the owner before you queue or merge a PR that touches a path in `DefaultDeniedPaths()`
  (`internal/greenlane/config.go`). A PR queued from the owner's login, which agents may share,
  skips Green Lane's path, review and hold-label checks.
- Before you update, quit or restart the installed Mac app, run `redline health` and wait until
  `active_runs` is 0. It counts preparing and running jobs. The next start marks any unfinished job
  as failed. A Redline job counts itself, so never do this from one. Keep a copy of the old app;
  going back to it does not undo database migrations.
- Test `mobile/` changes on a real phone. Phones may be shared, so take a lease first if the machine
  has a device broker. If no phone is available, say so and carry on.

## Checks before handing back

Run the checks for what you changed before you push: on your machine if they are light, otherwise in
a VM. Do not use CI to find failures. It is expensive, and every failed push pays for another round.
Leave to CI only what neither can run. These mirror the main jobs in `.github/workflows/ci.yml` and
`raycast.yml`:

```bash
test -z "$(gofmt -l .)"
go vet ./...
go test -race ./...                      # several minutes; internal/api is the slow package
node --test .github/green-lane/*.test.cjs # if .github/green-lane changed
(cd relay && npm ci && npm test)          # if relay/ changed
(cd raycast-extension && npm ci && npm run check) # if raycast-extension/ changed
npm ci && npm run test:dashboard          # heavy: Playwright/Chromium; if dashboard changed
swift test --package-path macos --disable-xctest  # heavy, macOS only; if macos/ changed
```

Single tests: `go test ./internal/store -run TestName`, or
`npm run test:dashboard -- tests/dashboard/dashboard.spec.js`.

CI also cross-compiles `./cmd/redline` for linux/windows (amd64, arm64) with `CGO_ENABLED=0`, so
keep platform-specific code behind build tags. The Android and iOS builds (gomobile + Gradle/Xcode)
and the macOS packaging scripts are heavy: run them only if you changed that area. The `android`,
`ios`, `relay` and Raycast checks are not required, so a PR can merge while they fail. Check them
yourself.
