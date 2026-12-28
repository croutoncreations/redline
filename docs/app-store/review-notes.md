# App Review information

## Sign-in information

Sign-in required: **No**. The phone needs no account credentials. Leave the username and password empty and
explain the demo in the notes.

## Contact

**TODO (owner):** first and last name, phone and email for App Review.

## Notes (paste into App Review Information → Notes)

```text
Redline for iPhone and iPad is a companion to Redline, a free, open-source app for macOS (https://croutonhq.com/redline, source: https://github.com/croutoncreations/redline). No Redline account is required on the phone. The mobile app never downloads or executes job code.

DATA AND CONTROL
The iPhone and iPad app pairs with a computer controlled by the user. It never asks for AI provider passwords, session cookies or API keys. The desktop collects usage and reset information from the user's configured services and local tools. The mobile app displays that information and job output, and sends controls to the desktop. The desktop runs jobs, including work the user has configured to run around resets. The optional relay forwards end-to-end encrypted messages. The review demo uses synthetic data.

The mobile app uses a dedicated desktop API. For Claude, the only usage shown is a recent, read-only report from the optional local Claude Code status line. Claude account controls, jobs, alerts, reset credits and Anthropic billing data are excluded. Codex supports banked and announced resets. Some actions, including global scheduling, are available only on the Mac when any accounts or jobs are hidden.

HOW TO REVIEW WITHOUT A MAC
1. Tap "Connect to hosted demo". A temporary computer with synthetic accounts is already signed in to our hosted relay. No credentials are needed. Open Usage, Queue and Runs. In Queue, open Tasks and toggle a simulated task.
2. Choose Settings → Leave demo when finished. One reviewer can connect at a time for up to ten minutes. Keep the app open and connected. After two minutes offline or in the background, you may need to leave the demo and connect again.
3. If the host is busy or offline, or to try the features below, tap "Explore demo" on the welcome screen. This works offline with simulated commands and logs.
   - Inbox: review a proposed follow-up, queue it, then undo.
   - Settings: disable automatic scheduling, then enable it on Usage.
   - Usage: rings per account. Tap an account for details, firesale and pause/resume.
   - Efficiency: how much of each past allowance window was used.
   - Queue: tap "Simulate run", then confirm with "Simulate run".
   - Runs: open a run to see its timeline and logs.
   - Gear icon → Settings: switch the layout to Classic, or "Leave demo".
PAIRING WITH A REAL MAC (optional)
Install the latest Redline on a Mac, open its menu-bar app, choose Pair a Device, and scan the QR code with "Scan pairing code" (the camera is used only for this). A pairing URL can also be pasted.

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

- Use the hosted instructions only after verifying the account-backed deployment and exact archive. For an offline-only build remove steps 1 and 2, and begin with “Tap Explore demo.” The hosted environment excludes account management, scheduling changes, efficiency, follow-ups, firesales and alerts.
- **3.1.1 / 3.1.3:** the app has no purchase UI, pricing, or calls to action. Relay error text
  is neutral ("Relay access is unavailable. Check the relay settings in Redline on your Mac.").
  Keep it that way.
- **5.1.1 (account deletion):** not applicable; the app creates no account. Unpair clears local credentials. Revocation on the computer invalidates the session.
- **5.1.2 / App Privacy:** see [privacy.md](privacy.md).
