package accounting_test

import (
	"math"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/accounting"
)

func TestClaudeQuotesModelAndCacheClassesAsAPIDollarEquivalent(t *testing.T) {
	usage := accounting.Usage{Provider: "claude", Model: "claude-fable-5", Source: "gatepost-pi",
		InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheCreationTokens: 1_000_000}
	got := accounting.Quote(usage, time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC))
	if !got.Priced || got.Unit != accounting.UnitUSDAPIEquivalent || got.Low != 73.5 || got.High != 81 || got.RateCardVersion != "anthropic-api-2026-07-17" {
		t.Fatalf("quote = %#v", got)
	}
	haiku := usage
	haiku.Model = "claude-haiku-4-5-20251001"
	cheap := accounting.Quote(haiku, time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC))
	if math.Abs(cheap.Low*10-got.Low) > .000001 || math.Abs(cheap.High*10-got.High) > .000001 {
		t.Fatalf("fable=%#v haiku=%#v", got, cheap)
	}
}

func TestCodexQuotesOfficialSubscriptionCredits(t *testing.T) {
	got := accounting.Quote(accounting.Usage{Provider: "codex", Model: "gpt-5.5", Source: "gatepost-pi",
		InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheCreationTokens: 1_000_000}, time.Now())
	if !got.Priced || got.Unit != accounting.UnitCodexCredits || got.Low != 1012.5 || got.High != 1012.5 || got.RateCardVersion != "openai-codex-2026-04-02" {
		t.Fatalf("quote = %#v", got)
	}
}

func TestCollapsedContextProducesCachedToUncachedRange(t *testing.T) {
	got := accounting.Quote(accounting.Usage{Provider: "codex", Model: "gpt-5.5", Source: "gatepost", InputTokens: 1_000_000}, time.Now())
	if !got.Priced || got.Low != 12.5 || got.High != 125 || got.Quality != accounting.QualityRange {
		t.Fatalf("quote = %#v", got)
	}
}

func TestUnknownModelRemainsUnpriced(t *testing.T) {
	got := accounting.Quote(accounting.Usage{Provider: "claude", Model: "private-model", InputTokens: 100}, time.Now())
	if got.Priced || got.Reason != "unknown model" {
		t.Fatalf("quote = %#v", got)
	}
}

func TestSonnetFiveUsesDateVersionedIntroductoryRate(t *testing.T) {
	usage := accounting.Usage{Provider: "claude", Model: "claude-sonnet-5", Source: "gatepost-pi", InputTokens: 1_000_000}
	intro := accounting.Quote(usage, time.Date(2026, 8, 31, 0, 0, 0, 0, time.UTC))
	standard := accounting.Quote(usage, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if intro.Low != 2 || standard.Low != 3 || intro.RateCardVersion == standard.RateCardVersion {
		t.Fatalf("intro=%#v standard=%#v", intro, standard)
	}
}

// TestCodexRateCardCoversAllModelTiers exercises every branch of codexRate so
// that a pricing mistake (e.g. a model added to the wrong tier, or a copy-paste
// error in the credit multiplier) is caught before it silently miscounts
// subscription credits for users.
func TestCodexRateCardCoversAllModelTiers(t *testing.T) {
	const version = "openai-codex-2026-04-02"
	at := time.Now()
	oneMillion := int64(1_000_000)

	cases := []struct {
		model      string
		wantInput  float64 // credits per 1M input tokens (uncached)
		wantCached float64 // credits per 1M cache-read tokens
		wantOutput float64 // credits per 1M output tokens
	}{
		// gpt-5.6-sol family — highest 5.6 tier
		{model: "gpt-5.6-sol", wantInput: 125, wantCached: 12.5, wantOutput: 750},
		{model: "gpt-5.6-sol-20260601", wantInput: 125, wantCached: 12.5, wantOutput: 750},
		{model: "openai-codex/gpt-5.6-sol", wantInput: 125, wantCached: 12.5, wantOutput: 750},

		// gpt-5.6-terra
		{model: "gpt-5.6-terra", wantInput: 62.5, wantCached: 6.25, wantOutput: 375},
		{model: "gpt-5.6-terra-20260601", wantInput: 62.5, wantCached: 6.25, wantOutput: 375},

		// gpt-5.6-luna
		{model: "gpt-5.6-luna", wantInput: 25, wantCached: 2.5, wantOutput: 150},
		{model: "gpt-5.6-luna-20260601", wantInput: 25, wantCached: 2.5, wantOutput: 150},

		// gpt-5.5-cyber — premium variant inside 5.5 family
		{model: "gpt-5.5-cyber", wantInput: 500, wantCached: 50, wantOutput: 3000},

		// gpt-5.5 default (also covered by existing test; verified here for completeness)
		{model: "gpt-5.5", wantInput: 125, wantCached: 12.5, wantOutput: 750},
		{model: "gpt-5.5-standard", wantInput: 125, wantCached: 12.5, wantOutput: 750},

		// gpt-5.4-mini — cheapest 5.4 variant
		{model: "gpt-5.4-mini", wantInput: 18.75, wantCached: 1.875, wantOutput: 113},
		{model: "gpt-5.4-mini-20260501", wantInput: 18.75, wantCached: 1.875, wantOutput: 113},

		// gpt-5.4 default
		{model: "gpt-5.4", wantInput: 62.5, wantCached: 6.25, wantOutput: 375},
		{model: "gpt-5.4-standard", wantInput: 62.5, wantCached: 6.25, wantOutput: 375},

		// 5.3-codex family
		{model: "gpt-5.3-codex", wantInput: 43.75, wantCached: 4.375, wantOutput: 350},
		{model: "gpt-5.3-codex-mini", wantInput: 43.75, wantCached: 4.375, wantOutput: 350},

		// gpt-5.2 family
		{model: "gpt-5.2", wantInput: 43.75, wantCached: 4.375, wantOutput: 350},
		{model: "gpt-5.2-standard", wantInput: 43.75, wantCached: 4.375, wantOutput: 350},
	}

	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			usage := accounting.Usage{
				Provider:            "codex",
				Model:               tc.model,
				Source:              "gatepost-pi",
				InputTokens:         oneMillion,
				OutputTokens:        oneMillion,
				CacheReadTokens:     oneMillion,
				CacheCreationTokens: oneMillion,
			}
			got := accounting.Quote(usage, at)
			if !got.Priced {
				t.Fatalf("model %q: not priced (reason=%q)", tc.model, got.Reason)
			}
			if got.Unit != accounting.UnitCodexCredits {
				t.Fatalf("model %q: unit=%q, want %q", tc.model, got.Unit, accounting.UnitCodexCredits)
			}
			if got.RateCardVersion != version {
				t.Fatalf("model %q: version=%q, want %q", tc.model, got.RateCardVersion, version)
			}
			// For non-gatepost source, cache writes cost the same as uncached input
			// (codexRate sets cacheWriteLow == cacheWriteHigh == input), so Low == High.
			wantLow := tc.wantInput + tc.wantCached + tc.wantInput + tc.wantOutput
			if math.Abs(got.Low-wantLow) > 0.001 {
				t.Fatalf("model %q: Low=%v, want %v (quote=%#v)", tc.model, got.Low, wantLow, got)
			}
			if math.Abs(got.High-wantLow) > 0.001 {
				t.Fatalf("model %q: High=%v, want %v (quote=%#v)", tc.model, got.High, wantLow, got)
			}
		})
	}
}

func TestCodexGPT6RateCard(t *testing.T) {
	cases := []struct {
		model                 string
		input, cached, output float64
	}{
		{"gpt-6.3-astra", 200, 10, 1000},
		{"openai-codex/gpt-6.3-astra", 200, 10, 1000},
		{"gpt-6.3-astra-20261211", 200, 10, 1000},
		{"gpt-6.2-astra", 200, 10, 1000},
		{"gpt-6-astra", 250, 25, 1250},
		{"gpt-6.2-sol", 50, 2.5, 250},
		{"gpt-6.1-sol", 50, 2.5, 250},
		{"gpt-6.1-terra", 25, 1.25, 125},
		{"gpt-6-sol", 50, 5, 250},
		{"gpt-6-luna", 2.5, .25, 12.5},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			got := accounting.Quote(accounting.Usage{Provider: "codex", Model: tc.model, Source: "gatepost-pi",
				InputTokens: 1_000_000, CacheReadTokens: 1_000_000, OutputTokens: 1_000_000}, time.Now())
			want := tc.input + tc.cached + tc.output
			if !got.Priced || got.RateCardVersion != "openai-codex-2026-12-11" || math.Abs(got.Low-want) > .001 || got.High != got.Low {
				t.Fatalf("quote = %#v, want %v", got, want)
			}
		})
	}
	for _, model := range []string{"gpt-6.3-astral", "gpt-6.4-astra", "gpt-6"} {
		if got := accounting.Quote(accounting.Usage{Provider: "codex", Model: model, InputTokens: 100}, time.Now()); got.Priced {
			t.Fatalf("%s priced: %#v", model, got)
		}
	}
}

func TestClaudeFiveXRateCard(t *testing.T) {
	at := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		model                                 string
		input, write5m, write1h, read, output float64
	}{
		{"claude-fable-5-2", 8, 10, 16, .2, 40},
		{"claude-mythos-5-2", 8, 10, 16, .2, 40},
		{"claude-opus-5-5", 4, 5, 8, .2, 20},
		{"anthropic-cli/claude-opus-5-5", 4, 5, 8, .2, 20},
		{"claude-sonnet-5-5", 2, 2.5, 4, .1, 10},
		{"claude-opus-5-6", 4, 5, 8, .2, 20},
		{"anthropic-cli/claude-opus-5-6", 4, 5, 8, .2, 20},
		{"claude-opus-5-60", 5, 6.25, 10, .5, 25},
		{"claude-sonnet-5-6", 2, 2.5, 4, .1, 10},
		{"claude-sonnet-5-6-20261224", 2, 2.5, 4, .1, 10},
		{"claude-opus-5", 5, 6.25, 10, .5, 25},
		{"claude-fable-5-1", 10, 12.5, 20, 1, 50},
		// A dated base ID must not be read as a 5.2 point release.
		{"claude-fable-5-20260701", 10, 12.5, 20, 1, 50},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			got := accounting.Quote(accounting.Usage{Provider: "claude", Model: tc.model, Source: "gatepost-pi",
				InputTokens: 1_000_000, CacheReadTokens: 1_000_000, CacheCreationTokens: 1_000_000, OutputTokens: 1_000_000}, at)
			wantLow := tc.input + tc.write5m + tc.read + tc.output
			wantHigh := tc.input + tc.write1h + tc.read + tc.output
			if !got.Priced || math.Abs(got.Low-wantLow) > .001 || math.Abs(got.High-wantHigh) > .001 {
				t.Fatalf("quote = %#v, want %v..%v", got, wantLow, wantHigh)
			}
		})
	}
}

func TestClaudeHaikuFiveFiveBoundsLongContextPricing(t *testing.T) {
	got := accounting.Quote(accounting.Usage{Provider: "claude", Model: "claude-haiku-5-5", Source: "gatepost-pi",
		InputTokens: 1_000_000, OutputTokens: 1_000_000}, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if !got.Priced || got.Quality != accounting.QualityRange || math.Abs(got.Low-.6) > 1e-9 || math.Abs(got.High-3) > 1e-9 {
		t.Fatalf("quote = %#v, want 0.6..3 range", got)
	}
}

func TestCodexUnknownModelIsUnpriced(t *testing.T) {
	got := accounting.Quote(accounting.Usage{Provider: "codex", Model: "gpt-4o", InputTokens: 100}, time.Now())
	if got.Priced || got.Reason != "unknown model" {
		t.Fatalf("quote = %#v", got)
	}
}

func TestCodexLookalikeModelIsUnpriced(t *testing.T) {
	got := accounting.Quote(accounting.Usage{
		Provider: "codex", Model: "gpt-5.6-solarium", InputTokens: 1_000_000,
	}, time.Now())
	if got.Priced || got.Reason != "unknown model" {
		t.Fatalf("quote = %#v, want unknown model to remain unpriced", got)
	}
}

// Antigravity runs are priced at Gemini Developer API standard rates (and the
// Anthropic card for Claude models), as an API-dollar proxy for plan quota.
// agy reports cache reads apart from input.
func TestAntigravityRateCard(t *testing.T) {
	at := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	quote := func(model string, input, output, cacheRead int64) accounting.QuoteResult {
		return accounting.Quote(accounting.Usage{Provider: "antigravity", Model: model, Source: "redline-run",
			InputTokens: input, OutputTokens: output, CacheReadTokens: cacheRead}, at)
	}
	const m = 1_000_000
	for _, tc := range []struct {
		model     string
		low, high float64
	}{
		// input + output + cache read (5% of input) per million.
		{"gemini-4-hydrogen-low", 1.5 + 7.5 + .075, 1.5 + 7.5 + .075},
		{"gemini-4-hydrogen-xhigh", 9.075, 9.075},
		{"gemini-4-neon-medium", 3 + 15 + .15, 18.15},
		{"gemini-4-carbon-high", 4 + 20 + .2, 24.2},
		// Orchestrator: between its Hydrogen executor and its planner.
		{"gemini-pro-orchestrator", 9.075, 24.2},
		{"gemini-pro-orchestrator-argon", 9.075, 24.2},
		{"gemini-pro-orchestrator-neon", 9.075, 18.15},
		// Partner pool: the Anthropic card.
		{"claude-opus-5-5-high", 4 + 20 + .2, 24.2},
		{"claude-sonnet-5-5-medium", 2 + 10 + .1, 12.1},
	} {
		got := quote(tc.model, m, m, m)
		if !got.Priced || got.Unit != accounting.UnitUSDAPIEquivalent ||
			math.Abs(got.Low-tc.low) > 1e-9 || math.Abs(got.High-tc.high) > 1e-9 {
			t.Fatalf("%s: quote = %#v, want %v..%v", tc.model, got, tc.low, tc.high)
		}
	}
	if got := quote("gemini-4-neon-high", m, 0, 0); got.RateCardVersion != "antigravity-gemini-api-2026-12-13" || got.Quality != accounting.QualityExact {
		t.Fatalf("version/quality = %#v", got)
	}
	// The live Hydrogen Low smoke run: 17,435 input, 555 output, 21,457 cached.
	if got := quote("gemini-4-hydrogen-low", 17435, 555, 21457); math.Abs(got.Low-0.031924275) > 1e-9 {
		t.Fatalf("smoke run = %#v", got)
	}
	for _, model := range []string{"gemini-3.8-flash", "gpt-6-sol", "mystery", ""} {
		if got := quote(model, m, m, 0); got.Priced {
			t.Fatalf("%q priced: %#v", model, got)
		}
	}
}
