package grokbot

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
)

type credentialDocument struct {
	BearerToken string `json:"bearer_token"`
	Token       string `json:"token"`
}

// LoadBearerToken resolves the Growth Bot webhook Authorization bearer from a
// runtime connection. Secrets live in an environment variable or a 0600 file,
// never in YAML. The env/file value may be a raw token or JSON with
// bearer_token / token.
func LoadBearerToken(connection domain.RuntimeConnection) (string, error) {
	switch connection.CredentialSource {
	case "", "environment":
		name := strings.TrimSpace(connection.CredentialRef)
		if name == "" {
			name = "GROK_BOT_WEBHOOK_TOKEN"
		}
		if connection.CredentialSource == "" && strings.TrimSpace(connection.CredentialRef) == "" {
			// Explicit empty source is refused: callers must opt into env/file.
			return "", fmt.Errorf("grok-bot credential_source must be environment or file")
		}
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return "", fmt.Errorf("grok-bot credential environment variable %q is empty", name)
		}
		return parseBearerCredential([]byte(value))
	case "file":
		path := strings.TrimSpace(connection.CredentialRef)
		if path == "" {
			return "", fmt.Errorf("credential_ref is required for file credentials")
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("read grok-bot credential file: %w", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("grok-bot credential file permissions must not allow group or other access")
		}
		if info.Size() > 64*1024 {
			return "", fmt.Errorf("grok-bot credential file exceeds 64 KiB")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read grok-bot credential file: %w", err)
		}
		return parseBearerCredential(data)
	default:
		return "", fmt.Errorf("unsupported grok-bot credential source %q", connection.CredentialSource)
	}
}

func parseBearerCredential(data []byte) (string, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return "", fmt.Errorf("grok-bot credential is empty")
	}
	if strings.HasPrefix(trimmed, "{") {
		var doc credentialDocument
		if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
			return "", fmt.Errorf("decode grok-bot credential: %w", err)
		}
		token := strings.TrimSpace(doc.BearerToken)
		if token == "" {
			token = strings.TrimSpace(doc.Token)
		}
		if token == "" {
			return "", fmt.Errorf("grok-bot credential JSON must contain bearer_token")
		}
		return token, nil
	}
	return trimmed, nil
}
