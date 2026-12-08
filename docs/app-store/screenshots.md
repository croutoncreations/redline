# App Store screenshots

Required sets (App Store Connect scales them down for smaller devices):

| Set | Simulator | Pixels (portrait) |
| --- | --- | --- |
| iPhone 6.9" | iPhone 17 Pro Max / 18 Pro Max | 1320 × 2868 |
| iPad 13" (only if iPad stays supported) | iPad Pro 13-inch (M5) | 2064 × 2752 |

## Capture

```bash
./scripts/capture-ios-screenshots.sh            # both sets
./scripts/capture-ios-screenshots.sh iphone     # just the iPhone set
```

The script builds the app, creates throwaway simulators, and sets the status bar to 9:41 with
full signal and battery. It runs `RedlineScreenshotTests` against the offline demo, so every
account, job and log is synthetic. PNGs go to `.artifacts/app-store-screenshots/<set>/`
(ignored by Git). Every frame shows the amber DEMO label; that's intended, because Apple
requires screenshots to show the app in use, and synthetic data avoids leaking real accounts.
For marketing frames without the label, capture from a Mac in demo mode instead
(`docs/demo-staging.md`).

## Order and captions

Up to 10 per set; upload in this order. Captions work as headline text if you frame the
images.

1. `01-usage`: **See every AI coding limit at a glance**. Ring tiles with weekly and 5-hour
   allowance and pace.
2. `02-account`: **Know if you're ahead or behind pace**. Account detail with meters, the pace
   mark and banked resets.
3. `03-efficiency`: **See how much of each allowance you used**. Efficiency history.
4. `04-queue`: **Run the next job from your phone**. The queue for an account.
5. `05-runs`: **Follow every agent run**. Run history.
6. `06-run-detail`: **Logs and timelines for each run**. Run timeline and output.
7. `07-grok`: **Grok model pools, paced**. Nested Grok rings.
8. `08-firesale`: **Spend allowance before it resets**. Firesale duration picker.
