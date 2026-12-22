package harness

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
)

// ProfileCanResume reports whether runs of this profile leave a session that
// Redline can continue: only Claude Code is resumed, and not when the
// profile has turned session saving off.
func ProfileCanResume(profile domain.ExecutionProfile) bool {
	return profile.HarnessType == "claude-code" &&
		!slices.Contains(profile.HarnessArgs, "--no-session-persistence")
}

// claudeResumeRejected reports Claude Code's own refusal to reopen a session
// passed to --resume (checked against 2.1.318), e.g. because the session
// file is gone or belongs to another config directory. Claude Code exits
// before starting the session, so its stdout holds no stream events and the
// message is on stderr; any stream event means the session did open and
// later text is task output.
func claudeResumeRejected(stdoutPath, stderrPath string) bool {
	if data, err := readHead(stdoutPath, sessionHeadBytes); err == nil {
		started := false
		eachJSONLine(data, func(line map[string]json.RawMessage) bool {
			started = jsonString(line["type"]) != ""
			return !started
		})
		if started {
			return false
		}
	}
	data, err := readHead(stderrPath, 64*1024)
	if err != nil {
		return false
	}
	text := string(data)
	return strings.Contains(text, "No conversation found with session ID") ||
		strings.Contains(text, "--resume session load failed")
}

// ResumePrompt is sent to the continued session in place of the task prompt,
// which the session already holds.
const ResumePrompt = "Your previous turn in this session stopped because the account reached its usage limit. " +
	"The limit has now reset. Continue the original task from where you left off. " +
	"Check the workspace for work already done rather than repeating it."

const (
	sessionHeadBytes = 64 * 1024
)

// claudeSessionID reads Claude Code's session id from its stream-json
// output, where every event carries session_id.
func claudeSessionID(path string) string {
	data, err := readHead(path, sessionHeadBytes)
	if err != nil {
		return ""
	}
	var found string
	eachJSONLine(data, func(line map[string]json.RawMessage) bool {
		found = jsonString(line["session_id"])
		return found == ""
	})
	return found
}

func eachJSONLine(data []byte, fn func(map[string]json.RawMessage) bool) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), len(data)+1)
	for scanner.Scan() {
		var line map[string]json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		if !fn(line) {
			return
		}
	}
}

func jsonString(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func readHead(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}
