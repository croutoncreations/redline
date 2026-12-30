package tokenlog

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

type runUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CachedInputTokens        int64 `json:"cached_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	Input                    int64 `json:"input"`
	Output                   int64 `json:"output"`
	CacheRead                int64 `json:"cache_read"`
	CacheWrite               int64 `json:"cache_write"`
}

// hasNegative reports whether any raw counter is negative. It must run before
// subtraction, clamping or alias selection, which would otherwise hide a
// malformed counter from nonzeroObservations.
func (u runUsage) hasNegative() bool {
	return u.InputTokens < 0 || u.CachedInputTokens < 0 || u.OutputTokens < 0 ||
		u.CacheReadInputTokens < 0 || u.CacheCreationInputTokens < 0 ||
		u.Input < 0 || u.Output < 0 || u.CacheRead < 0 || u.CacheWrite < 0
}

type claudeModelUsage struct {
	InputTokens              int64 `json:"inputTokens"`
	OutputTokens             int64 `json:"outputTokens"`
	CacheReadInputTokens     int64 `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64 `json:"cacheCreationInputTokens"`
}

// cursorUsage is the usage block on cursor-agent's terminal result record.
type cursorUsage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

type runRecord struct {
	Type       string                      `json:"type"`
	Subtype    string                      `json:"subtype"`
	Usage      runUsage                    `json:"usage"`
	ModelUsage map[string]claudeModelUsage `json:"modelUsage"`
	Model      string                      `json:"model"`
	Provider   string                      `json:"provider"`
}

// LoadRunArtifact reads the terminal usage record emitted by a Redline-owned
// harness. It deliberately ignores per-message usage because terminal records
// contain run totals and counting both would inflate usage.
func LoadRunArtifact(path, harnessType, runID, configuredModel string, observedAt time.Time) ([]capacity.TokenObservation, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open run artifact: %w", err)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64*1024)
	var result []capacity.TokenObservation
	for {
		line, tooLong, err := readPiLine(context.Background(), reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read run artifact: %w", err)
		}
		// A line over the limit (a tool result embedding a huge file) is not
		// a usage record; skip it rather than lose the run's totals, which
		// would also stop usage recovery for every other run.
		if tooLong {
			continue
		}
		var record runRecord
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		switch harnessType {
		case "antigravity":
			if observation, ok := agyRunObservation(line, runID, configuredModel, observedAt); ok {
				result = []capacity.TokenObservation{observation}
			}
		case "cursor-agent":
			if record.Type != "result" {
				continue
			}
			var terminal struct {
				Usage cursorUsage `json:"usage"`
			}
			if json.Unmarshal(line, &terminal) != nil {
				continue
			}
			// The terminal record carries run totals. Cursor reports cache
			// reads separately from inputTokens.
			result = []capacity.TokenObservation{{
				Provider: "cursor", Source: "redline-run", SourceID: runID,
				ObservedAt: observedAt.UTC(), Model: configuredModel,
				InputTokens: terminal.Usage.InputTokens, OutputTokens: terminal.Usage.OutputTokens,
				CacheReadTokens: terminal.Usage.CacheReadTokens, CacheCreationTokens: terminal.Usage.CacheWriteTokens,
				Confidence: "high",
			}}
		case "claude-code":
			if record.Type != "result" {
				continue
			}
			result = claudeRunObservations(record, runID, configuredModel, observedAt)
		case "codex-cli":
			if record.Type != "turn.completed" || record.Usage.hasNegative() {
				continue
			}
			// Overwrite rather than accumulate. turn.completed.usage is
			// ThreadTokenUsage.total, a running session total, not that turn's
			// own usage: codex exec discards the per-request .last delta when
			// building the JSONL stream (openai/codex#17539). Summing across
			// records would therefore add cumulative totals to each other and
			// over-report by roughly N(N+1)/2 for N turns.
			//
			// Redline also runs `codex exec` once per run and never `exec
			// resume`, so a run is a single turn in practice. Both halves of
			// this have been proposed as bug fixes more than once; see
			// TestLoadRunArtifactKeepsLastCodexTotalRatherThanSumming.
			input := record.Usage.InputTokens - record.Usage.CachedInputTokens
			if input < 0 {
				input = 0
			}
			result = []capacity.TokenObservation{{
				Provider: "codex", Source: "redline-run", SourceID: runID,
				ObservedAt: observedAt.UTC(), Model: configuredModel, InputTokens: input,
				OutputTokens: record.Usage.OutputTokens, CacheReadTokens: record.Usage.CachedInputTokens,
				Confidence: "high",
			}}
		case "hermes":
			if record.Type != "hermes.result" || record.Usage.hasNegative() {
				continue
			}
			model := record.Model
			if model == "" {
				model = configuredModel
			}
			provider := normalizeHermesProvider(record.Provider, model)
			input := record.Usage.InputTokens
			if record.Usage.Input > 0 {
				input = record.Usage.Input
			}
			output := record.Usage.OutputTokens
			if record.Usage.Output > 0 {
				output = record.Usage.Output
			}
			cacheRead := record.Usage.CacheReadInputTokens
			if record.Usage.CachedInputTokens > cacheRead {
				cacheRead = record.Usage.CachedInputTokens
			}
			if record.Usage.CacheRead > cacheRead {
				cacheRead = record.Usage.CacheRead
			}
			cacheWrite := record.Usage.CacheCreationInputTokens
			if record.Usage.CacheWrite > cacheWrite {
				cacheWrite = record.Usage.CacheWrite
			}
			result = []capacity.TokenObservation{{
				Provider: provider, Source: "redline-run", SourceID: runID,
				ObservedAt: observedAt.UTC(), Model: model, InputTokens: input,
				OutputTokens: output, CacheReadTokens: cacheRead,
				CacheCreationTokens: cacheWrite, Confidence: "high",
			}}
		}
	}
	return nonzeroObservations(result), nil
}

// agyRunObservation reads agy's terminal result event. Its usage is the run
// total: total_tokens = input_tokens + output_tokens, with thinking counted
// inside output. cache_read_tokens is reported apart from input_tokens, as
// Cursor does (a live run reported 17293 input and 21441 cache reads), so
// both are recorded as they are.
func agyRunObservation(line []byte, runID, model string, observedAt time.Time) (capacity.TokenObservation, bool) {
	var event struct {
		Event  string `json:"event"`
		Result *struct {
			Usage struct {
				InputTokens     int64 `json:"input_tokens"`
				OutputTokens    int64 `json:"output_tokens"`
				CacheReadTokens int64 `json:"cache_read_tokens"`
			} `json:"usage"`
		} `json:"result"`
	}
	if json.Unmarshal(line, &event) != nil || event.Event != "result" || event.Result == nil {
		return capacity.TokenObservation{}, false
	}
	usage := event.Result.Usage
	if usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CacheReadTokens < 0 {
		return capacity.TokenObservation{}, false
	}
	return capacity.TokenObservation{
		Provider: "antigravity", Source: "redline-run", SourceID: runID,
		ObservedAt: observedAt.UTC(), Model: model, InputTokens: usage.InputTokens,
		OutputTokens: usage.OutputTokens, CacheReadTokens: usage.CacheReadTokens,
		Confidence: "high",
	}, true
}

func normalizeHermesProvider(provider, model string) string {
	switch provider {
	case "openai-codex":
		return "codex"
	case "anthropic", "anthropic-cli":
		return "claude"
	default:
		lowerModel := strings.ToLower(model)
		if strings.HasPrefix(provider, "custom:") && strings.Contains(lowerModel, "claude") {
			return "claude"
		}
		if strings.HasPrefix(provider, "custom:") &&
			(strings.Contains(lowerModel, "gpt-") || strings.Contains(lowerModel, "codex")) {
			return "codex"
		}
		return provider
	}
}

func claudeRunObservations(record runRecord, runID, configuredModel string, observedAt time.Time) []capacity.TokenObservation {
	if len(record.ModelUsage) == 0 {
		return []capacity.TokenObservation{{
			Provider: "claude", Source: "redline-run", SourceID: runID,
			ObservedAt: observedAt.UTC(), Model: configuredModel,
			InputTokens: record.Usage.InputTokens, OutputTokens: record.Usage.OutputTokens,
			CacheReadTokens:     record.Usage.CacheReadInputTokens,
			CacheCreationTokens: record.Usage.CacheCreationInputTokens, Confidence: "high",
		}}
	}
	models := make([]string, 0, len(record.ModelUsage))
	for model := range record.ModelUsage {
		models = append(models, model)
	}
	sort.Strings(models)
	result := make([]capacity.TokenObservation, 0, len(models))
	for _, model := range models {
		usage := record.ModelUsage[model]
		result = append(result, capacity.TokenObservation{
			Provider: "claude", Source: "redline-run", SourceID: runID + ":" + model,
			ObservedAt: observedAt.UTC(), Model: model, InputTokens: usage.InputTokens,
			OutputTokens: usage.OutputTokens, CacheReadTokens: usage.CacheReadInputTokens,
			CacheCreationTokens: usage.CacheCreationInputTokens, Confidence: "high",
		})
	}
	return result
}

func nonzeroObservations(items []capacity.TokenObservation) []capacity.TokenObservation {
	result := items[:0]
	for _, item := range items {
		if item.InputTokens < 0 || item.OutputTokens < 0 || item.CacheReadTokens < 0 || item.CacheCreationTokens < 0 {
			continue
		}
		if item.InputTokens > 0 || item.OutputTokens > 0 || item.CacheReadTokens > 0 || item.CacheCreationTokens > 0 {
			result = append(result, item)
		}
	}
	return result
}

type RunUsageRecorder struct{ Store *store.DB }

func (r RunUsageRecorder) RecordRunUsage(
	ctx context.Context,
	run domain.Run,
	profile domain.ExecutionProfile,
	outputFile string,
	observedAt time.Time,
) (int, error) {
	if r.Store == nil || outputFile == "" ||
		(profile.HarnessType != "claude-code" && profile.HarnessType != "codex-cli" &&
			profile.HarnessType != "cursor-agent" && profile.HarnessType != "hermes" &&
			profile.HarnessType != "antigravity") {
		return 0, nil
	}
	observations, err := LoadRunArtifact(outputFile, profile.HarnessType, run.ID, profile.Model, observedAt)
	if err != nil {
		return 0, err
	}
	// A run belongs to exactly one provider account; its tokens are that
	// account's, never pooled with another account of the same provider.
	for index := range observations {
		observations[index].Account = run.ProviderAccountID
	}
	return r.Store.SaveTokenObservations(ctx, observations)
}
