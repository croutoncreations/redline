// Package accounting converts immutable token observations into versioned,
// provider-native allowance proxies. Codex uses official subscription credits;
// Claude and Antigravity use current API-dollar-equivalent pricing as an
// explicit proxy.
package accounting

import (
	"strings"
	"time"
)

type Unit string
type Quality string

const (
	UnitCodexCredits     Unit    = "codex_credits"
	UnitUSDAPIEquivalent Unit    = "usd_api_equivalent"
	QualityExact         Quality = "exact_token_classes"
	QualityRange         Quality = "collapsed_context_range"
)

type Usage struct {
	Provider            string
	Model               string
	Source              string
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
}

type QuoteResult struct {
	Priced          bool    `json:"priced"`
	Unit            Unit    `json:"unit,omitempty"`
	Low             float64 `json:"low"`
	High            float64 `json:"high"`
	Quality         Quality `json:"quality,omitempty"`
	RateCardVersion string  `json:"rate_card_version,omitempty"`
	Reason          string  `json:"reason,omitempty"`
}

type rate struct {
	unit                          Unit
	version                       string
	input, cacheRead, output      float64
	cacheWriteLow, cacheWriteHigh float64
	// longContext, when set, holds the higher per-request prices a model
	// charges above a prompt-length threshold. Usage is aggregated across
	// requests, so quotes bound the cost between the standard and long rates.
	longContext *rate
}

// Quote applies rates per million tokens. The current cards are intentionally
// explicit and versioned; raw observations remain unchanged when cards evolve.
func Quote(usage Usage, observedAt time.Time) QuoteResult {
	rate, ok := lookupRate(usage.Provider, usage.Model, observedAt)
	if !ok {
		return QuoteResult{Reason: "unknown model"}
	}
	perMillion := func(tokens int64, price float64) float64 { return float64(tokens) * price / 1_000_000 }
	result := QuoteResult{Priced: true, Unit: rate.unit, Quality: QualityExact, RateCardVersion: rate.version}
	highRate := rate
	if rate.longContext != nil {
		highRate = *rate.longContext
		result.Quality = QualityRange
	}
	if usage.Source == "gatepost" {
		// Gatepost's broad Codex/Claude index stores context tokens but not the
		// cached subset. Bound that context between all-cached and all-uncached.
		result.Quality = QualityRange
		result.Low = perMillion(usage.InputTokens, rate.cacheRead) + perMillion(usage.OutputTokens, rate.output)
		highContextRate := highRate.input
		if highRate.cacheWriteHigh > highContextRate {
			highContextRate = highRate.cacheWriteHigh
		}
		result.High = perMillion(usage.InputTokens, highContextRate) + perMillion(usage.OutputTokens, highRate.output)
		return result
	}
	result.Low = perMillion(usage.InputTokens, rate.input) + perMillion(usage.CacheReadTokens, rate.cacheRead) +
		perMillion(usage.CacheCreationTokens, rate.cacheWriteLow) + perMillion(usage.OutputTokens, rate.output)
	result.High = perMillion(usage.InputTokens, highRate.input) + perMillion(usage.CacheReadTokens, highRate.cacheRead) +
		perMillion(usage.CacheCreationTokens, highRate.cacheWriteHigh) + perMillion(usage.OutputTokens, highRate.output)
	return result
}

func lookupRate(provider, model string, at time.Time) (rate, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	switch provider {
	case "codex":
		return codexRate(name)
	case "claude":
		return claudeRate(name, at)
	case "antigravity":
		return antigravityRate(name, at)
	default:
		return rate{}, false
	}
}

// antigravityRate prices an agy model id (as `agy models` lists it) in API
// dollars, as an explicit proxy for Antigravity plan quota: Google says plan
// quota is consumed "in proportion to the amount of work", without
// publishing a per-token rate.
//
// Gemini models use Gemini Developer API standard rates (ai.google.dev
// pricing, read 2026-12-13). Implicit caching only, so cache reads are 5% of
// input and there is no cache-write charge. The thinking level (-low, -high,
// …) changes how many tokens a turn spends, not the per-token rate.
// Orchestrator pairs a planner (Carbon, or Neon for -neon) with a Hydrogen
// executor, and agy does not split their tokens, so it is quoted as a range
// between the two. Claude models (the partner pool) use the Anthropic card.
func antigravityRate(model string, at time.Time) (rate, bool) {
	const version = "antigravity-gemini-api-2026-12-13"
	gemini := func(input, output float64) rate {
		return rate{unit: UnitUSDAPIEquivalent, version: version, input: input, cacheRead: input * .05,
			output: output, cacheWriteLow: input, cacheWriteHigh: input}
	}
	hydrogen := gemini(1.5, 7.5)
	family := func(name string) bool { return model == name || strings.HasPrefix(model, name+"-") }
	switch {
	case family("gemini-4-carbon"), family("gemini-4-argon"):
		return gemini(4, 20), true
	case family("gemini-4-neon"):
		return gemini(3, 15), true
	case family("gemini-4-hydrogen"):
		return hydrogen, true
	case family("gemini-pro-orchestrator-neon"):
		planner := gemini(3, 15)
		return orchestratorRange(hydrogen, planner), true
	case family("gemini-pro-orchestrator"):
		// gemini-pro-orchestrator is Carbon; -argon routes to Carbon too.
		planner := gemini(4, 20)
		return orchestratorRange(hydrogen, planner), true
	case strings.HasPrefix(model, "claude-"):
		return claudeRate(model, at)
	}
	return rate{}, false
}

// orchestratorRange quotes usage split between a cheaper executor and a
// dearer planner: low is all at the executor's rates, high all at the
// planner's.
func orchestratorRange(executor, planner rate) rate {
	executor.longContext = &planner
	return executor
}

func codexRate(model string) (rate, bool) {
	const version = "openai-codex-2026-04-02"
	// GPT-6 family rates from the Codex pricing page after the GPT-6.3 Astra
	// release (2026-12-11). Codex credit billing has no cache-write charge.
	const gpt6Version = "openai-codex-2026-12-11"
	makeRateVersion := func(v string, input, cached, output float64) rate {
		return rate{unit: UnitCodexCredits, version: v, input: input, cacheRead: cached,
			output: output, cacheWriteLow: input, cacheWriteHigh: input}
	}
	makeRate := func(input, cached, output float64) rate { return makeRateVersion(version, input, cached, output) }
	makeGPT6Rate := func(input, cached, output float64) rate {
		return makeRateVersion(gpt6Version, input, cached, output)
	}
	if slash := strings.LastIndexByte(model, '/'); slash >= 0 {
		model = model[slash+1:]
	}
	inFamily := func(name string) bool {
		return model == name || strings.HasPrefix(model, name+"-")
	}
	switch {
	case inFamily("gpt-6.3-astra"), inFamily("gpt-6.2-astra"):
		return makeGPT6Rate(200, 10, 1000), true
	case inFamily("gpt-6-astra"):
		return makeGPT6Rate(250, 25, 1250), true
	case inFamily("gpt-6.2-sol"), inFamily("gpt-6.1-sol"):
		return makeGPT6Rate(50, 2.5, 250), true
	case inFamily("gpt-6-sol"):
		return makeGPT6Rate(50, 5, 250), true
	case inFamily("gpt-6.1-terra"):
		return makeGPT6Rate(25, 1.25, 125), true
	case inFamily("gpt-6-luna"):
		return makeGPT6Rate(2.5, .25, 12.5), true
	case inFamily("gpt-5.6-sol"):
		return makeRate(125, 12.5, 750), true
	case inFamily("gpt-5.6-terra"):
		return makeRate(62.5, 6.25, 375), true
	case inFamily("gpt-5.6-luna"):
		return makeRate(25, 2.5, 150), true
	case inFamily("gpt-5.5-cyber"):
		return makeRate(500, 50, 3000), true
	case inFamily("gpt-5.5"):
		return makeRate(125, 12.5, 750), true
	case inFamily("gpt-5.4-mini"):
		return makeRate(18.75, 1.875, 113), true
	case inFamily("gpt-5.4"):
		return makeRate(62.5, 6.25, 375), true
	case inFamily("gpt-5.3-codex"):
		return makeRate(43.75, 4.375, 350), true
	case inFamily("gpt-5.2"):
		return makeRate(43.75, 4.375, 350), true
	default:
		return rate{}, false
	}
}

func claudeRate(model string, at time.Time) (rate, bool) {
	makeRate := func(version string, input, cacheWrite5m, cacheWrite1h, cacheRead, output float64) rate {
		return rate{unit: UnitUSDAPIEquivalent, version: version, input: input, cacheRead: cacheRead,
			output: output, cacheWriteLow: cacheWrite5m, cacheWriteHigh: cacheWrite1h}
	}
	const version = "anthropic-api-2026-07-17"
	const version5x = "anthropic-api-2026-12-12"
	const version56 = "anthropic-api-2026-12-24"
	// hasRelease matches a release name not followed by a digit, so a dated
	// base ID such as claude-fable-5-20260701 is not mistaken for fable-5-2.
	hasRelease := func(name string) bool {
		for rest := model; ; {
			i := strings.Index(rest, name)
			if i < 0 {
				return false
			}
			rest = rest[i+len(name):]
			if rest == "" || rest[0] < '0' || rest[0] > '9' {
				return true
			}
		}
	}
	switch {
	// Point releases must be matched before their base family's substring.
	case hasRelease("fable-5-2") || hasRelease("mythos-5-2"):
		return makeRate(version5x, 8, 10, 16, .2, 40), true
	case hasRelease("opus-5-6"):
		return makeRate(version56, 4, 5, 8, .2, 20), true
	case hasRelease("sonnet-5-6"):
		return makeRate(version56, 2, 2.5, 4, .1, 10), true
	case hasRelease("opus-5-5"):
		return makeRate(version5x, 4, 5, 8, .2, 20), true
	case hasRelease("sonnet-5-5"):
		return makeRate(version5x, 2, 2.5, 4, .1, 10), true
	case hasRelease("haiku-5-5"):
		// Requests with prompts over 100k tokens pay 5x on every token class.
		long := makeRate(version5x, .5, .625, 1, .05, 2.5)
		short := makeRate(version5x, .1, .125, .2, .01, .5)
		short.longContext = &long
		return short, true
	case hasRelease("opus-5"):
		return makeRate(version5x, 5, 6.25, 10, .5, 25), true
	case strings.Contains(model, "fable-5") || strings.Contains(model, "mythos-5"):
		return makeRate(version, 10, 12.5, 20, 1, 50), true
	case strings.Contains(model, "opus-4-8") || strings.Contains(model, "opus-4-7") ||
		strings.Contains(model, "opus-4-6") || strings.Contains(model, "opus-4-5"):
		return makeRate(version, 5, 6.25, 10, .5, 25), true
	case strings.Contains(model, "sonnet-5"):
		if at.Before(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
			return makeRate("anthropic-api-sonnet5-intro-2026-07-17", 2, 2.5, 4, .2, 10), true
		}
		return makeRate("anthropic-api-sonnet5-2026-09-01", 3, 3.75, 6, .3, 15), true
	case strings.Contains(model, "sonnet-4-6") || strings.Contains(model, "sonnet-4-5"):
		return makeRate(version, 3, 3.75, 6, .3, 15), true
	case strings.Contains(model, "haiku-4-5"):
		return makeRate(version, 1, 1.25, 2, .1, 5), true
	default:
		return rate{}, false
	}
}
