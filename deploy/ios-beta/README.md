# Crouton HQ iOS beta deployment

Live beta origin: **https://redline-relay.croutonhq.com**. This deployment is
separate from `redline-relay.croutoncreations.com` and its paid host issuer.
The configuration contains only the dedicated demo issuer's public verifier;
the private seed is a runtime secret. `npm run deploy` refuses an empty verifier,
an open relay, or the retired production issuer.

One Worker serves the existing Noise relay routes and forwards
`POST/DELETE /v1/mobile/demo/session` to one private Go container. A fixed Durable
Object name prevents caller-controlled container allocation. The broker allows
eight concurrent synthetic desktops, one phone per desktop, five creations per
IP per ten minutes, thirty-minute leases, and 32 dispatches/256 mutations per
lease. No provider credentials, real harnesses, account discovery, reset
redemption, or push registration are exposed.
Task enable/disable, run timelines, and read markers operate only on that
session's synthetic data. Firesale mutations remain blocked.
`GET /v1/mobile/demo/health` checks the broker; `/health` checks only the relay.

The deployment uses the HQ Cloudflare account (`98a4c025049f138b40b32a83d52a088c`).
It requires that account's Workers/Containers entitlement, the croutonhq.com zone,
Docker running locally, and Wrangler authentication. No billing upgrade is
performed by these scripts. Container restarts discard demo state; users can
start another session. Rate limits are in memory and also restart with it.

## Prepare and deploy

```sh
cd deploy/ios-beta
npm ci
npm run check
# For a NEW deployment only; never replace the current issuer casually:
node create-issuer.js "$HOME/.config/redline/hq-demo-issuer.seed"
```

For a new issuer, copy the **public** key printed above into
`vars.ENTITLEMENT_PUBLIC_KEY` in `wrangler.jsonc`. Keep `ALLOW_UNENTITLED=false`. Store the private seed only as
the Worker runtime secret, never as an image/build variable:

```sh
npx wrangler secret put REDLINE_DEMO_SIGNING_SEED < "$HOME/.config/redline/hq-demo-issuer.seed"
npm run deploy
curl --fail https://redline-relay.croutonhq.com/v1/mobile/demo/health
```

`create-issuer.js` refuses to overwrite an issuer or place it in this checkout.
Back up the seed securely before deployment; changing it and the verifier must
be coordinated. It cannot authorize the separate paid relay. The broker removes
the runtime environment variable after loading it and never logs session data.
The image runs without root, contains no private keys, and uses a temporary
private state directory. Its permissive `--trusted-proxies` is safe **only**
inside this private container binding: the Worker validates the public origin
and forwards Cloudflare's client IP. Never expose that listener directly.

Docker build context is the repository root with `.dockerignore` excluding
artifacts, credentials, and build output. To validate without publishing:

```sh
WRANGLER_DOCKER_BIN=/usr/local/bin/docker npx wrangler deploy --dry-run
```

This still builds the image and requires a working Docker engine. The singleton
uses the `lite` instance type, a maximum of one running container, and a
35-minute inactivity timeout, longer than a lease. The hostname passed live
Noise/session-isolation/release smoke checks on December 2, 2026. Sustained load and long-term availability still need staging
coverage. Review costs in the Cloudflare account before enabling a paid
service. Do not reuse an open self-hosted relay configuration here.

Container lifecycle/readiness uses the pinned official
[@cloudflare/containers SDK](https://github.com/cloudflare/containers). Runtime
secrets are passed to the container at startup, separately from image build
variables.
Wrangler is pinned separately here so the existing production deployment
toolchain is unchanged.

## Checks

`npm run check` covers ingress host/origin/method rejection, singleton routing,
header minimization, redacted failures, and delegation to the existing relay.
`go test -race ./internal/mobiledemo ./mobile/core/...` from the repo root tests
the host and real Noise protocol. `scripts/test-ios-hosted-demo.sh` additionally
exercises native iOS through HTTPS and the actual closed relay Worker locally.
To check the deployed broker without printing pairing or release credentials:

```sh
go run ./tests/ios/hostedsmoke
```

Run that command from the repository root. It creates two disposable sessions,
checks live Noise pairing and isolation, and releases both. It counts against
the public creation limit. None of these commands send an actual APNs notification.
