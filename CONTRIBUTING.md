# Contributing to Redline

Thanks for your interest in Redline. This guide covers building and running Redline from source,
running the test suites, and packaging the macOS app. End-user installation is covered in
[Getting started](docs/getting-started.md).

## Prerequisites

- Go with automatic toolchain downloads enabled (`go.mod` declares the required version, and Go
  downloads a compatible toolchain when the installed one is too old)
- A C compiler such as `gcc` for `go test -race` on Linux (`sudo apt install build-essential` on
  Debian and Ubuntu; macOS gets one from the Xcode command-line tools)
- Node.js 20 or later and npm (dashboard and Green Lane tests)
- Xcode command-line tools with a recent Swift toolchain (macOS app only)
- Network access on the first run so Go, npm, Playwright, and SwiftPM can fetch pinned dependencies

Building the service and running its tests do not require provider credentials or spend provider
quota. A signed-in Codex or Claude CLI is needed for live subscription usage and to run jobs
through that CLI's harness; a job run with a signed-out CLI fails with login instructions.

## Run the service from source

Copy the example config. It is safe to use unchanged for a local smoke test: automatic dispatch is
off. Edit its providers and policies only when you want to exercise your own accounts. Redline
reuses OpenUsage when it is running, but can collect Codex and Claude subscription windows natively
when it is unavailable:

```bash
cp config.example.yaml redline.yaml
go run ./cmd/redline --config redline.yaml serve
# In another terminal, open an authenticated dashboard session:
go run ./cmd/redline --config redline.yaml dashboard
```

The copy creates `redline.yaml`; starting the service moves its accounts to `accounts.yaml` (keeping a
backup of `redline.yaml`) and adds `redline.db` and `api-token`, and task
runs place their artifacts under `.redline/runs`. These local files are ignored by Git. Treat
`api-token` as a secret even though the API listens only on loopback.

If you already have the native app or another Redline instance running, port `7436` is taken and
`serve` exits with `bind: address already in use`. Point the source build at any unused loopback
port with `--listen`, then use the same port in the matching `--api` value for CLI commands (replace
`17436` below if it is also in use):

```bash
go run ./cmd/redline --config redline.yaml serve --listen 127.0.0.1:17436
go run ./cmd/redline --config redline.yaml --api http://127.0.0.1:17436 dashboard
go run ./cmd/redline --config redline.yaml --api http://127.0.0.1:17436 status --provider codex-main
```

The status command reports live usage only when OpenUsage or the provider's signed-in CLI login
can supply it. Without provider credentials, the service and dashboard still start and explain the
unavailable account state: `status` says why there is no usage snapshot yet, and `account list`
shows how to connect each account.

To open the dashboard from a source build, sign the browser in with the `api-token` that `serve`
created beside `redline.yaml`. Opening the bare URL in a browser returns an HTTP `401` sign-in
page; the token exchange sets an HttpOnly session cookie and redirects to the clean URL:

```bash
open "http://127.0.0.1:17436/?access_token=$(<api-token)"   # macOS; use xdg-open on Linux
```

Use the port you passed to `--listen` (`7436` by default). This only works for loopback addresses.

Only `redline serve` reads configuration and opens SQLite. Every other CLI command is a client of
the local HTTP API. See [Architecture](docs/architecture.md) for the full picture and
[CLI reference](docs/cli.md) for the commands.

## Tests

```bash
go test -race ./...
go vet ./...
go test -cover ./...
```

CI also checks formatting with `test -z "$(gofmt -l .)"`, and tests the Green Lane workflow
helpers with `node --test .github/green-lane/*.test.cjs`.

On macOS, some Go tests save and delete uniquely named synthetic items in your login Keychain.
They skip when macOS has no default keychain for the test process, such as under a temporary
`$HOME`.

### Dashboard (Playwright)

```bash
npm ci
npx playwright install chromium # first run only; on Linux add --with-deps (uses sudo)
npm run test:dashboard
```

The Playwright suite runs the embedded dashboard in an isolated browser with deterministic API and
server-sent-event fixtures. It covers task/profile workflows, dynamic harness and model selection,
run logs, live updates, responsive layout, and loading/error states without touching a live queue or
using provider quota.

### Relay

CI also tests the relay Worker under `relay/`. If you change it, use Node.js 22.19+
on the 22.x line or Node.js 24 or later.

```bash
cd relay
npm ci
npm test
```

See [the relay README](relay/README.md) before deploying.

### Claude Duet beta checks (macOS only)

With the [Duet windows open](docs/profiles-and-tasks.md#claude-duet-on-macos),
`REDLINE_TEST_DUET=1 go test ./internal/api -run '^TestDuetNativeSetup$' -count=1`
checks setup and refresh against the running app using a temporary Redline database.

**The following test sends a real task and spends credit.** Only run it with the
account owner's permission. Hide Duet with ⌘H first. Never set this variable globally.

```sh
REDLINE_DUET_LIVE=submit-one go test ./internal/api -run '^TestDuetHiddenLiveDispatch$' -count=1 -v
```

## macOS app

### Raycast extension

The optional launcher extension lives in `raycast-extension/`. Run `npm ci` and
`npm run check` there for type checking, client tests, linting, and a standalone build.
`npm run dev` imports it into Raycast. The same built folder can be added to Tinycast.
See [user setup](raycast-extension/README.md) and
[development and launcher verification](docs/raycast.md). The dedicated extension CI workflow also
exercises the client against the real Go demo API without provider credentials.

### Menu-bar app

The native menu-bar shell lives under `macos/`. It adopts an already-running Redline service or
starts the Go service embedded in its app bundle, so the install remains a single application
rather than separate UI and daemon packages.

```bash
swift test --package-path macos --disable-xctest
./scripts/build-macos-app.sh
open dist/Redline.app
```

`--disable-xctest` skips an empty legacy XCTest bundle that some SwiftPM toolchain versions fail to
load (all suites here use the Swift Testing framework); omit it if your toolchain doesn't need the
workaround.

Configured release builds use Sparkle 2 for automatic and manual signed update checks; local builds
remain update-disabled unless an HTTPS appcast and Ed25519 public key are explicitly supplied.

See [the native macOS guide](docs/native-macos.md) for service ownership, packaging, signing, and
release configuration.

## Screenshots and demo data

Use the isolated demo mode for screenshots, recordings, and release rehearsals so no personal
repositories, paths, credentials, or live allowance data appear in captured media. See
[Demo and screenshot staging](docs/demo-staging.md).

## Cutting a release

Tagged `v*` pushes build the CLI and publish the Homebrew formula automatically; the signed macOS
DMG and its cask are produced locally. See [Releasing](docs/releasing.md).

## Submitting changes

- Keep pull requests focused; one behavior change per PR is easiest to review.
- Add or update tests for behavior you change.
- Add a changelog fragment in `changelog.d/<slug>.<added|changed|fixed|removed>.md` (see
  `changelog.d/README.md`) for user-visible changes instead of editing `CHANGELOG.md` directly.
- Run the Go suite before opening a PR, plus the Playwright or relay suite if you changed the
  dashboard or relay.
