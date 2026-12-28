# Provider access review for Redline

Reviewed December 27, 2026 against `7f674125`. These collectors run on the paired computer.
The phone displays the results. A working request or a user's sign-in alone does not establish
permission for automated collection, display or redistribution. Keep an evidence record for
each provider covering the exact method, data, audience and applicable terms or written approval.
This review checked public documentation and code, without using customer accounts.

## Codex and Claude subscriptions

- [Codex App Server](https://developers.openai.com/codex/app-server/) documents allowance reads,
  earned reset counts and details, and consuming an explicit credit with a retry key.
  [Opt in per account](../codex-app-server.md). Keep the current setting until the installed
  CLI reports the correct workspace, all expected windows, permission to use them and banked
  credits with the details required for reminders. The CLI can cap the list. Do not switch
  while a redemption is pending. Verify the outcome of any pending request first.
  This option does not change the public announcement feeds or the collection of API grants.
- [Claude Code status lines](https://code.claude.com/docs/en/statusline) can provide the
  five-hour and weekly windows. The [optional helper](../claude-statusline.md) is limited to
  display before the first full sample. It cannot replace authenticated reads for model
  budgets, banked reset types, expiry and redemption. Confirm the permitted authentication
  path under [Claude Code rules](https://code.claude.com/docs/en/legal-and-compliance).
- The existing direct collectors remain available. Compare access and display against the
  applicable [consumer](https://openai.com/policies/terms-of-use/) or
  [business terms](https://openai.com/policies/services-agreement/) and any plan-specific
  agreements. Do not infer permission from the technical availability of an endpoint.

## API credit grants

- **OpenAI.** [The collector](../../internal/apicredits/client.go) uses the user's Platform
  browser session for `/v1/dashboard/billing/credit_grants`. OpenAI directs users to
  [Billing for grant details](https://help.openai.com/en/articles/10478918-reviewing-api-usage-and-costs).
  The [organization Costs API](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage/methods/costs)
  reports spending. I found no documented equivalent there for remaining grants and individual expiries.
- **Anthropic.** [The Console client](../../internal/apicredits/console_client.go) uses a
  browser session cookie for organizations and their prepaid credits. [Grant parsing](../../internal/apicredits/console_parse.go)
  separates promotional credits from purchased balances. The [Usage and Cost Analytics API](https://platform.claude.com/docs/en/manage-claude/usage-cost-analytics-api)
  measures cost **before** credit application. It cannot establish which grants remain or expire next.

For both, request approval for the session-based reads or a supported grant feed. Validate
organization identity, grant type, remaining amount, expiry, replenishment and revocation
against the billing page before switching. Never infer spendable credit from costs alone.
A user-entered snapshot can support reminders but cannot independently authorize fresh dispatch.

## Grok Build and Grok Bot

The mobile Grok label uses the `cursor` provider. [Native reads](../../internal/cursorusage/native.go)
use the signed-in desktop token for dashboard usage, plan, Grok Bot and credit RPCs.
[OpenUsage mode](../../internal/cursorusage/openusage.go) reads its cached Cursor card.
The separate Grok CLI card is a different data source. In `auto` mode native reads can still
occur if the cache is stale.

The [Grok Build Admin API](https://docs.grok.com/build/agents-window/account/teams/admin-api)
supports authorized team usage events and spending. Confirm eligibility and scopes per team.
I found no documented substitute there for all personal monthly pools, weekly Bot limits,
reset deadlines and available credits. Ask for dashboard access approval or corresponding
meter endpoints. Compare each meter and timestamp before switching. Only the monthly
pools should gate jobs. Verify upstream permissions for cached data too.

## Announced resets

[Adapters](../../internal/resetsignal/adapters.go) consume three public feeds. On December 27,
the first two returned HTTP 200 and the third returned HTTP 502 from this network.

- [Reset Beacon](https://resetbeacon.com/api/docs/) documents forecast reads. Preserve
  its event status, freshness and evidence links. Check terms for downstream display.
- [Codex Reset](https://codex-reset.com/developers) requires an identifying user agent and
  linked [Data: codex-reset.com](https://codex-reset.com/) credit where its data appears,
  with an exception for private use. Confirm whether the distributed app qualifies.
  Build 3 only names the announcing account on the iOS card. The updated
  [dashboard](../../internal/api/dashboard.go) sends contributing feed IDs. The revised
  [iOS card](../../mobile/ios/Sources/Redline/UsageScreen.swift) links the known sources
  beside the announcement and labels all three as possible sources for older hosts.
  Verify this on a new build. [Alerts](../../internal/resetsignal/announcement.go) carry
  credits separately. Check other clients, multi-feed alerts and truncated notifications.
  Obtain guidance for surfaces without link support.
- [Will Codex Reset](https://www.willreset.com/developers) lists `/api/notify` in indexed
  developer documentation. Both the page and feed failed the live check. Recheck availability,
  polling terms and reuse rights before relying on this source.

Separate permission to reuse post text from permission to read a feed. Retain the original
link, deadline and uncertainty. Do not treat forecasts or stale evidence as authorization
to start work. See [reset signal behavior](../reset-signal-preview.md).

## Other collectors

- **Antigravity.** [Redline](../../internal/agyusage/source.go) already uses the
  [documented scripting interface](https://antigravity.google/docs/cli/commands/usage/)
  `agy usage --json`. Preserve sign-in identity checks and freshness limits. Confirm any
  separate restrictions on redistribution of quota data.
- **Muse.** [The beta collector](../../internal/muse/usage.go) uses exported session
  cookies, a session read and a web app action for subscription usage.
  [Muse connector guidance](https://platform.muse.ai/docs) covers tools offered to Muse.
  It does not establish permission to read subscription details this way. Request a
  supported meter or written permission covering the session and action. Verify assistant
  identity, weekly usage, reset time and top-ups before migration.
