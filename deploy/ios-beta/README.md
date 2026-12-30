# Hosted mobile demos

## Android

Use `wrangler.android.jsonc` for the separate Android Worker, container and closed
relay. It uses beta mode with a dedicated signing seed and a ten-minute lifetime
(eight isolated sessions, two per client). Keep the seed outside the checkout.
Verify the configured issuer and secret names from this directory with
`PATH="$PWD/node_modules/.bin:$PATH" node preflight.js --android --remote`.
For an authorized Android deploy use `npx wrangler deploy --config wrangler.android.jsonc`.
Run this live isolation check from the repo root with two free slots available.

```sh
go run ./tests/ios/hostedsmoke -mode beta -endpoint https://redline-android-demo.croutonhq.com/v1/mobile/demo/session
```

## iOS

The demo broker at `https://redline-demo.croutonhq.com` creates synthetic desktops.
A phone creates or releases a lease with `POST` or `DELETE` on
`/v1/mobile/demo/session`. Check the broker with `GET /v1/mobile/demo/health`.
The health endpoint alone cannot verify that a relay will admit a new desktop.

Choose `vars.DEMO_MODE` in `wrangler.jsonc` before deployment.

| Mode | Transport | Capacity | Runtime secrets |
| --- | --- | --- | --- |
| `account` (default) | Dedicated review account on `https://redline-relay.croutonhq.com` | One lease for up to ten minutes | `REDLINE_DEMO_ACCOUNT_KEY` and `REDLINE_DEMO_ACCOUNT_SESSION` |
| `beta` | Closed relay on the demo origin with its own issuer | Eight concurrent leases for up to thirty minutes, two per client | `REDLINE_DEMO_SIGNING_SEED` |

Account mode serves only the broker endpoints. Relay routes, including the local
relay's `/health`, return 404. The broker requests ordinary entitlements for one
stable session. Each lease gets fresh pairing credentials and isolated synthetic
data. Leaving the demo releases the seat. The broker also releases it after
two minutes without a successful pairing or authenticated request. The phone
polls every twenty seconds while the app is active, even on detail screens.
Leaving the app in the background or losing connectivity for two minutes can
end a session early. Foreground activity cannot extend the ten-minute limit.
Use **Explore demo** while the seat is busy.

Both modes use one private container per deployment, selected by a fixed name.
The broker limits creation to five sessions per client in ten minutes, and
limits each lease to 32 dispatches and 256 mutations. Jobs and logs are
synthetic. Push registration, account discovery and firesale mutations are
blocked. A container restart discards leases and in-memory rate limits.

## Prepare a dedicated review account

From the repository root, choose a new directory outside this checkout under a
private parent. Approve the device authorization using only the review account.
Keep both generated files private. Reuse the same session across redeployments
to keep the same relay seat.

```sh
review_dir="$HOME/.config/redline/review-demo"
mkdir -p "$HOME/.config/redline"
go run ./cmd/redline-demo-broker --provision-account="$review_dir"
```

## Prepare and check the deployment

The HQ account needs access to the demo domain, Workers and Containers. The
build needs Docker, the repository's Go toolchain and authenticated Wrangler.

```sh
cd deploy/ios-beta
npm ci
npm run check
```

Keep all credentials outside the checkout, build context, app, and plain
configuration. Use only the demo Worker's runtime secrets. Switching modes
requires an authorized maintenance window. Drain leases and back up the prior
credentials securely before removing the previous mode's secrets. Secret
changes can update the live Worker. Mixed or missing credentials cause a 503.

For an authorized account-mode installation on the demo Worker, set the two
runtime secrets from the private directory.

```sh
npx wrangler secret put REDLINE_DEMO_ACCOUNT_KEY < "$review_dir/REDLINE_DEMO_ACCOUNT_KEY"
npx wrangler secret put REDLINE_DEMO_ACCOUNT_SESSION < "$review_dir/REDLINE_DEMO_ACCOUNT_SESSION"
```

For the original beta deployment, select `beta`, keep its existing matching
verifier and signing seed, and remove both account secrets. For a **new**
beta issuer only, run `node create-issuer.js "$HOME/.config/redline/hq-demo-issuer.seed"`.
Set `vars.ENTITLEMENT_PUBLIC_KEY` to the printed public verifier, and load
the private seed with `npx wrangler secret put REDLINE_DEMO_SIGNING_SEED < "$HOME/.config/redline/hq-demo-issuer.seed"`.
Keep `ALLOW_UNENTITLED=false` in both modes. The beta issuer has no authority
on the hosted relay.

## Deployment and verification

`npm run check` validates local configuration and runs the ingress, isolation
and mode tests. From the repository root, `go test ./internal/mobiledemo`
covers the broker, including sequential reuse of a review seat and rejection
of overlapping leases. To build the deployment without publishing, run
`npx wrangler deploy --dry-run` in this directory with Docker running.

Only after deployment authorization, run `npm run deploy`. The remote preflight
checks the demo Worker's secret names against the selected mode. It cannot
verify their values or account entitlement. This command targets only the demo
origin. The container image starts with no credentials. The Worker supplies
the broker command and selected secrets at startup. The trusted-proxy setting
requires this private container binding with its validated forwarding headers.
Never expose the container listener directly.

After deployment, check `curl --fail https://redline-demo.croutonhq.com/v1/mobile/demo/health`.
Then, from the repository root, run `go run ./tests/ios/hostedsmoke -mode account`
for the default deployment. It checks that a second simultaneous lease is refused,
then releases the first lease and verifies fresh pairing credentials and isolated
synthetic data on the same relay seat. For the beta deployment, run
`go run ./tests/ios/hostedsmoke -mode beta` to check concurrent isolation.
Both tests use real demo capacity and avoid printing pairing or release credentials.


For a staged account deployment, leave Usage open for three minutes without
touching it and verify refresh still works. Force-quit the app without selecting
Leave demo. After two minutes plus teardown time, verify a fresh connection can
claim the seat and shows clean synthetic data. Use a dedicated staging seat
for this test to avoid occupying the review account.
