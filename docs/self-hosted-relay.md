# Self-host the Redline relay

The committed `relay/wrangler.toml` is an open self-hosting profile. It does
not require an entitlement token or an issuer. An attached desktop host gates
phone admission, and up to five phones may use one session by default.

## Requirements

- A Cloudflare account with Workers enabled.
- Node.js 22.19+ on the 22.x line, or 24 or later, and npm.
- The Workers Free plan is sufficient for a small personal relay and supports
  the SQLite-backed Durable Object used here. Cloudflare usage limits still
  apply; choose a paid Workers plan if your traffic exceeds the current Free
  plan limits.

From a Redline source checkout, run exactly:

```sh
cd relay
npm ci
npx wrangler login
npx wrangler deploy
```

The last command prints a URL ending in `*.workers.dev`. Copy the complete
`https://…workers.dev` URL. Do not use `npm run deploy`: that script targets
Redline's closed production environment and is currently blocked until Phase 5
rotates the retired verifier key.

## Point Redline at your relay

With the Redline service running, use either of these. The change applies
without a restart.

- **Menu-bar app:** open **Pair a Device…**, paste the URL under **My own
  relay**, and click **Continue**. If the window opens on a pairing code
  instead, click **Change…** first.
- **Terminal:**

  ```sh
  redline relay setup --url https://your-relay.example
  ```

Then pair your phone. A pairing code carries the relay address, so pair again
if the phone was paired through a different relay.

You can instead bootstrap from the desktop YAML, but only before Redline has
saved a relay choice in `relay-state.json`; after that the YAML block is
ignored. Both keys are needed, and the service reads them at startup:

```yaml
relay:
  enabled: true
  url: https://your-relay.example
```

The relay URL must name a host, not an IP address.

The desktop side of the relay runs on macOS, Linux and Windows. The menu-bar app
is macOS only, so use the terminal command on Linux and Windows. On Windows, keep
the database and relay files in a private folder in your user profile: Redline
refuses relay state that other users can access.

`MAX_CLIENTS_DEFAULT = "5"` in `wrangler.toml` controls how many phones can be
attached to one host. Valid values are integers from 1 through 25 inclusive.
A missing or invalid value falls back to the explicit five-client self-host
default; it never makes the cap unlimited. Keep `ALLOW_UNENTITLED = "true"`
and `ENTITLEMENT_PUBLIC_KEY = ""` for an open self-hosted deployment.

In an open deployment the session id is the only thing guarding the host
slot: a newer host connection for a session replaces the attached one (so a
desktop recovers immediately after a silent network drop). Anyone who learns
the session id -- it is in the pairing QR -- can therefore displace your
desktop, as they could already occupy the slot while it was free. Treat the
QR as private, and if the desktop log shows `another desktop connected to
this relay session`, rotate the session id. Re-pairing alone keeps the same
id; turn the relay off and set it up again, then pair each phone again:

```sh
redline relay off
redline relay setup --url https://your-relay.example
```

Two desktops must never share one session id; they will keep replacing each
other.

## Optional custom domain

A `workers.dev` address is enough. To use your own hostname, create the DNS
name in the same Cloudflare account and insert this top-level key **immediately
after `compatibility_date` and before the first `[[durable_objects.bindings]]`**:

```toml
routes = [
  { pattern = "relay.example.com", custom_domain = true }
]
```

Do not place it after `[vars]`: TOML would make it part of that table rather
than a top-level Wrangler route. Run `npx wrangler deploy` again, then run
`redline relay setup --url https://relay.example.com`. Do not
edit or deploy `[env.production]`; that environment describes Redline's hosted
service rather than a self-host installation.

## Privacy and payload blindness

Cloudflare and the Worker can observe transport metadata needed to operate the
service: connecting IP addresses, the session id in the URL path, connection
and request timing, frame sizes, and normal HTTP/WebSocket metadata. Depending
on account logging settings, Cloudflare may retain that metadata.

The phone and desktop establish Noise encryption end to end before application
requests cross the relay. The relay only adds or removes an opaque random
8-byte channel prefix. It does not hold the Noise keys, inspect plaintext, log
frame contents, or persist frames, so neither this Worker nor Cloudflare can
read Redline request paths, headers, responses, or log payloads carried inside
the encrypted frames. Self-hosting changes who operates the transport; it does
not weaken that blind-payload guarantee.
