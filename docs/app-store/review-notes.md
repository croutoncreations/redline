# App Review information

## Sign-in information

Sign-in required: **No**. The app has no accounts. Leave the username and password empty and
explain the demo in the notes.

## Contact

**TODO (owner):** first and last name, phone and email for App Review.

## Notes (paste into App Review Information → Notes)

```text
Redline for iPhone and iPad is a companion to Redline, a free, open-source app for macOS (https://croutonhq.com/redline, source: https://github.com/croutoncreations/redline). The Mac app monitors the user's own AI coding subscriptions and runs coding-agent jobs the user has queued. The iOS app displays that Mac's data and sends it commands. No Redline account is required. Jobs are created and executed on the computer. The mobile app never downloads or executes job code. Our optional services relay encrypted traffic and deliver notifications.

HOW TO REVIEW WITHOUT A MAC
1. Launch the app. On the welcome screen, tap "Explore demo".
2. The app opens with synthetic accounts. This built-in demo works offline. Commands and logs are simulated.
   - Usage: rings per account. Tap an account for details, firesale and pause/resume.
   - Efficiency: how much of each past allowance window was used.
   - Queue: tap "Simulate run", then confirm with "Simulate run".
   - Runs: open a run to see its timeline and logs.
   - Gear icon → Settings: switch the layout to Classic, or "Leave demo".
3. Optional live demo: if "Connect to hosted demo" appears on the welcome screen, it pairs with a temporary synthetic Mac through our end-to-end encrypted relay. That session expires after 30 minutes. Use the built-in demo for account management, efficiency and firesales. Neither demo registers for alerts.

PAIRING WITH A REAL MAC (optional)
Install Redline on a Mac, open its menu-bar app, choose Pair a Device, and scan the QR code with "Scan pairing code" (the camera is used only for this). A pairing URL can also be pasted.

PERMISSIONS
- Camera: only to scan the pairing QR code. Frames are not stored or sent.
- Local network: to reach the paired computer over a private network.
- Notifications: optional, off until enabled in Settings. Delivery requires a configured computer. Alerts are generic. A notification service extension fetches the details from the paired Mac.

PAYMENTS
The app contains no purchases, prices, or links to buy anything. Some Mac users optionally subscribe to a hosted relay on the Mac side. The iOS app works without it, over the user's own network or a self-hosted relay.

ENCRYPTION
The app uses standard HTTPS and the Noise protocol (ChaCha20-Poly1305/Curve25519) to protect the user's own data in transit to their Mac. It does not offer encryption as a feature. The submission includes the encryption details.
```

## Attachment

Optional but helpful: a 30–60 second screen recording of pairing with a real Mac and
dispatching a job. Record it with demo mode on the Mac (`docs/demo-staging.md`) so no
personal data is visible.

## Guideline notes for the submitter

- **2.1 / 4.2 (completeness, minimum functionality):** lead with the built-in demo. Include a pairing video and offer a live review path if requested.
- **2.1 (hosted demo):** the broker allows 2 live sessions and 5 creations per IP per 10
  minutes, and 8 hosts in total. Reviewers share egress IPs. Consider raising
  `--sessions-per-client` and `--max-sessions` during review, or rely only on the offline demo.
- **3.1.1 / 3.1.3:** the app has no purchase UI, pricing, or calls to action. Relay error text
  is neutral ("Relay access is unavailable. Check the relay settings in Redline on your Mac.").
  Keep it that way.
- **5.1.1 (account deletion):** not applicable; the app creates no account. Unpair clears local credentials. Revocation on the computer invalidates the session.
- **5.1.2 / App Privacy:** see [privacy.md](privacy.md).
