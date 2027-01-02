package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/croutoncreations/redline/internal/artifacts"
	"github.com/croutoncreations/redline/internal/domain"
)

const maxOutputBytes = 512 * 1024

var urlPattern = regexp.MustCompile(`https?://[^\s<>"']+`)

// A pull request or issue URL ends in its number. GitHub's "/pull/new/<branch>"
// (printed by git push) and "/issues/new" are forms for one not yet created.
// All are anchored to the host: another site's path or query can mention GitHub.
var (
	pullRequestPattern = regexp.MustCompile(`^https?://(?:www\.)?github\.com/[^/?#]+/[^/?#]+/pull/[0-9]+`)
	issuePattern       = regexp.MustCompile(`^https?://(?:www\.)?github\.com/[^/?#]+/[^/?#]+/issues/[0-9]+`)
	creationPattern    = regexp.MustCompile(`^https?://(?:www\.)?github\.com/[^/?#]+/[^/?#]+/(?:pull|issues)/new(?:[/?#]|$)`)
)

type Input struct {
	State      domain.RunState
	Error      string
	OutputFile string
	ResultFile string
	Workspace  domain.Workspace
	Metadata   map[string]any
	Provider   string
	Model      string
}

type Result struct {
	Summary        string
	Outcome        string
	Artifacts      []domain.RunArtifact
	Warnings       []string
	ActualProvider string
	ActualModel    string
}

type manifest struct {
	Summary        string               `json:"summary"`
	Outcome        string               `json:"outcome"`
	Artifacts      []domain.RunArtifact `json:"artifacts"`
	Warnings       []string             `json:"warnings"`
	ActualProvider string               `json:"actual_provider"`
	ActualModel    string               `json:"actual_model"`
}

// Build creates a small durable description of a run. A structured result manifest
// is authoritative when present; otherwise common JSONL harness output is summarized.
func Build(input Input) Result {
	result := Result{}
	if input.ResultFile != "" {
		if data, err := artifacts.ReadFileTail(input.ResultFile, maxOutputBytes); err == nil {
			var value manifest
			if json.Unmarshal(data, &value) == nil {
				result = Result(value)
			}
		}
	}
	outputSummary, outputArtifacts := outputDetails(input.OutputFile)
	if result.Summary == "" {
		result.Summary = outputSummary
	}
	for _, artifact := range outputArtifacts {
		result.Artifacts = appendUniqueArtifact(result.Artifacts, artifact)
	}
	if result.ActualProvider == "" {
		result.ActualProvider, _ = input.Metadata["actual_provider"].(string)
		if result.ActualProvider == "" {
			result.ActualProvider = input.Provider
		}
	}
	if result.ActualModel == "" {
		result.ActualModel, _ = input.Metadata["actual_model"].(string)
		if result.ActualModel == "" && input.Model != "default" {
			result.ActualModel = input.Model
		}
	}
	if input.State == domain.RunFailed {
		result.Outcome = "failed"
		if result.Summary == "" {
			result.Summary = input.Error
		}
		if input.Error != "" {
			result.Warnings = appendUnique(result.Warnings, input.Error)
		}
	} else {
		if result.Outcome == "" {
			result.Outcome = "completed"
		}
		if result.Summary == "" {
			result.Summary = "Run completed successfully."
		}
	}
	for _, artifact := range links(result.Summary) {
		result.Artifacts = appendUniqueArtifact(result.Artifacts, artifact)
	}
	if input.Workspace.Directory != "" {
		result.Artifacts = appendUniqueArtifact(result.Artifacts, domain.RunArtifact{
			Type: "workspace", Label: "Workspace", Path: input.Workspace.Directory,
		})
	}
	if input.Workspace.Branch != "" {
		result.Artifacts = appendUniqueArtifact(result.Artifacts, domain.RunArtifact{
			Type: "branch", Label: input.Workspace.Branch,
		})
	}
	return result
}

func outputDetails(path string) (string, []domain.RunArtifact) {
	// Read one byte more than the window so the byte before it shows whether
	// the window starts on a line boundary or in the middle of a line.
	data, err := artifacts.ReadFileTail(path, maxOutputBytes+1)
	if err != nil {
		return "", nil
	}
	// A log longer than the window may be read from mid-line; that leading
	// fragment is not a message, so drop everything up to the first newline.
	// When the extra byte is itself a newline only that byte is dropped and the
	// complete first line is kept.
	// A log exactly one byte over the window is read from offset 0, so nothing
	// precedes the first line and it is complete.
	if info, statErr := os.Stat(path); len(data) > maxOutputBytes && (statErr != nil || info.Size() > int64(len(data))) {
		if newline := bytes.IndexByte(data, '\n'); newline >= 0 {
			data = data[newline+1:]
		} else {
			data = nil
		}
	}
	var last string
	var artifacts []domain.RunArtifact
	publishedChange := false
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	// One byte above the read size, so a full unterminated read still fits
	// as a single token.
	scanner.Buffer(make([]byte, 64*1024), maxOutputBytes+2)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var value any
		if json.Unmarshal([]byte(line), &value) == nil {
			if isCodeChangePublished(value) {
				publishedChange = true
				continue
			}
			if text := summaryFromJSON(value); text != "" {
				// What the agent was given (tool output, the echoed prompt, a
				// system prompt) is searched for links but is never the
				// summary.
				if !isAgentInput(value) {
					last = text
				}
				for _, artifact := range publicationLinks(text) {
					artifacts = appendUniqueArtifact(artifacts, artifact)
				}
				if publishedChange {
					for _, artifact := range links(text) {
						artifacts = appendUniqueArtifact(artifacts, artifact)
					}
					publishedChange = false
				}
			}
		} else {
			last = line
		}
	}
	return strings.TrimSpace(last), artifacts
}

func publicationLinks(text string) []domain.RunArtifact {
	lower := strings.ToLower(text)
	markers := []string{
		"draft pr created", "draft pr opened", "draft pr #", "opened draft pr",
		"pull request created", "pull request opened", "opened a draft pull request",
	}
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return links(text)
		}
	}
	return nil
}

func isCodeChangePublished(value any) bool {
	object, ok := value.(map[string]any)
	if !ok || object["type"] != "system" {
		return false
	}
	return object["subtype"] == "code_change_published"
}

// isAgentInput reports a record holding what the agent was given. Claude Code
// and Cursor say so in the record type; pi writes every message as a
// "message_end" or similar record and names the author in message.role.
func isAgentInput(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	if object["type"] == "user" {
		return true
	}
	message, _ := object["message"].(map[string]any)
	role, ok := message["role"].(string)
	return ok && role != "assistant"
}

func summaryFromJSON(value any) string {
	object, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	for _, key := range []string{"result", "output", "summary"} {
		if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	// agy's terminal event: {"event":"result","result":{"response":"…"}}.
	if object["event"] == "result" {
		if result, ok := object["result"].(map[string]any); ok {
			if text, ok := result["response"].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
		return ""
	}
	if item, ok := object["item"]; ok {
		if text := summaryFromJSON(item); text != "" {
			return text
		}
	}
	if message, ok := object["message"]; ok {
		if text := summaryFromJSON(message); text != "" {
			return text
		}
	}
	for _, key := range []string{"text", "content"} {
		switch value := object[key].(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		case []any:
			for index := len(value) - 1; index >= 0; index-- {
				if text := summaryFromJSON(value[index]); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func links(summary string) []domain.RunArtifact {
	var result []domain.RunArtifact
	// A markdown link whose text is a URL, "[url](url)", has no space between
	// the two, so separate them or they are read as one broken URL.
	summary = strings.ReplaceAll(summary, "](", "] (")
	for _, raw := range urlPattern.FindAllString(summary, -1) {
		url := trimLinkPunctuation(raw)
		artifactType, label := "link", "Link"
		switch {
		case pullRequestPattern.MatchString(url):
			artifactType, label = "pull_request", "Pull request"
		case issuePattern.MatchString(url):
			artifactType, label = "issue", "Issue"
		case creationPattern.MatchString(url):
			// A creation form stays a plain link, even if its branch or
			// query mentions "/artifacts/".
		case strings.Contains(url, "/artifacts/"):
			artifactType, label = "report", "Report"
		}
		result = appendUniqueArtifact(result, domain.RunArtifact{Type: artifactType, Label: label, URL: url})
	}
	return result
}

// trimLinkPunctuation removes trailing prose punctuation and unmatched
// closing delimiters while keeping closers that balance an opener in the URL.
func trimLinkPunctuation(raw string) string {
	const closers = ")]}"
	var opens, closes [len(closers)]int
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '(':
			opens[0]++
		case '[':
			opens[1]++
		case '{':
			opens[2]++
		case ')':
			closes[0]++
		case ']':
			closes[1]++
		case '}':
			closes[2]++
		}
	}
	url := raw
	for {
		url = strings.TrimRight(url, ".,;:!?*_`”’…")
		if url == "" {
			return url
		}
		k := strings.IndexByte(closers, url[len(url)-1])
		if k < 0 || opens[k] >= closes[k] {
			return url
		}
		closes[k]--
		url = url[:len(url)-1]
	}
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func appendUniqueArtifact(values []domain.RunArtifact, value domain.RunArtifact) []domain.RunArtifact {
	for _, existing := range values {
		if value.URL != "" && existing.URL == value.URL {
			return values
		}
		if value.Path != "" && existing.Path == value.Path {
			return values
		}
		if existing.Type == value.Type && existing.Label == value.Label &&
			existing.URL == value.URL && existing.Path == value.Path {
			return values
		}
	}
	return append(values, value)
}
