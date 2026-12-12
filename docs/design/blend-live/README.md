# Dashboard comparison

Both layouts ship with Redline. The redesigned queue is the default. **Switch to Classic**
and **Use new dashboard** remember the choice for this browser and origin. Both use the
same service and changes take effect immediately.

For an isolated comparison, run the synthetic service from the repository root.

```sh
go run ./cmd/redline demo serve --scenario multi-account --listen 127.0.0.1:7481
```

Open [the demo](http://127.0.0.1:7481/). With the Playwright dependencies installed,
run these checks in another terminal.

```sh
node docs/design/blend-live/compare.cjs
node docs/design/blend-live/check-demo.cjs
```

The comparison checks both layouts with the same synthetic usage data, including API credits
and Grok. The smoke test creates, edits and deletes a disabled demo job. Both checks require
a synthetic dashboard. The normal dashboard test suite uses isolated HTTP fixtures.
