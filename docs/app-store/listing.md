# App Store listing (en-US)

Character limits are App Store Connect's; counts are noted where tight.

## App information

| Field | Value |
| --- | --- |
| Name (30) | `Redline: AI Quota Monitor` (25) |
| Subtitle (30) | `Claude & Codex limits, paced` (28) |
| Bundle ID | `com.croutoncreations.redline` |
| SKU | `redline-ios` |
| Primary category | Developer Tools |
| Secondary category | Productivity |
| Content rights | Does not contain, show or access third-party content |
| Age rating | 4+ (answer "None" to every content question; no unrestricted web access, no user-generated content) |
| Price | Free |
| Availability | All territories. **TODO (owner):** confirm; France requires an encryption declaration because of the Noise encryption (see [checklist](checklist.md)). |
| Copyright | `2026 Crouton Creations LLC` |

"Claude", "Codex" and "Grok" are used descriptively for the services the app reports on.
If App Review objects to trademarks in the name or subtitle, fall back to name
`Redline for AI Coding` and subtitle `Usage limits for coding agents`.

## URLs

| Field | Value |
| --- | --- |
| Marketing URL | https://croutonhq.com/redline |
| Support URL | **TODO (owner):** a page with a contact method. Suggested: `https://croutonhq.com/redline#support` or `https://github.com/croutoncreations/redline/issues` (Apple accepts a GitHub issues page, but a page with an email address is safer). |
| Privacy Policy URL | **TODO (owner):** publish [the draft](privacy.md#privacy-policy-draft) at `https://croutoncreations.com/privacy/redline` (the index at `/privacy` lists the other apps). This URL is required before submission. |

## Promotional text (170)

> See how much of your Claude, Codex and Grok allowance is left, whether you're ahead of
> pace, and what Redline will run next, right from your phone.

(166)

## Description (4000)

```text
Redline is the companion app for Redline on your Mac, the open-source service that watches your AI coding subscriptions and runs queued agent jobs when you have allowance to spare.

Your Claude, Codex and Grok plans reset every five hours, every week or every month, and anything you don't use is gone. Redline for iPhone and iPad shows exactly where each account stands, so you can see at a glance whether you're burning through a limit or leaving capacity on the table.

CAPACITY AT A GLANCE
• One ring per account: weekly (or monthly) on the outside, the 5-hour window inside.
• A pace mark on every ring and bar shows where an even spend would be right now. Hatching shows how far ahead or behind you are.
• See how many accounts are dispatching, and the lowest allowance still running.
• Banked resets, announced resets, API credit grants and their expiry dates.
• Accounts that need you (signed out, failing or out of date) are lifted to the top.

RUN THE QUEUE FROM YOUR PHONE
• See which jobs are queued for each account and which one is next.
• Run a job now. The scheduler still checks capacity and explains any job it holds or refuses.
• Pause or resume an account, enable or disable tasks, and start a firesale to spend allowance that is about to reset.

FOLLOW YOUR AGENTS
• Run history with results, durations and pull request links.
• Timelines and stdout/stderr logs for every run.
• Optional notifications when a job finishes or a reset is coming. Notification text is generic until the app fetches the details from your Mac.

PRIVATE BY DESIGN
• No account, no sign-up, no analytics, no ads.
• Your usage data stays on your Mac. The app reads it directly over Tailscale, or through an end-to-end encrypted relay that cannot read it.
• Pairing credentials are stored only in this device's Keychain.

REQUIREMENTS
Redline for iPhone and iPad shows data from Redline running on your Mac (macOS 13 or later), available free at croutonhq.com/redline. Pair by scanning the code the Mac app shows.

No Mac yet? Tap "Explore demo" to try every screen with synthetic accounts and simulated jobs.

Redline is not affiliated with or endorsed by Anthropic, OpenAI or xAI.
```

(about 2,170 characters)

## Keywords (100, comma-separated, no spaces)

```text
claude,codex,usage,limits,quota,tokens,agent,coding,ai,developer,llm,cursor,grok,openai,pace
```

(93)

## What's New (version 1.0)

```text
First release of Redline for iPhone and iPad: usage rings with pace, the job queue, run logs and notifications from Redline on your Mac.
```

## Screenshot captions

See [screenshots.md](screenshots.md). The App Store doesn't display alt text. Captions are
rendered into the framed images, if you use frames.
