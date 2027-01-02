package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// MCPHeader marks a request from the stdio MCP server. The API then hides
// secret-bearing Grok Bot remote text the same way it does for a paired device.
const MCPHeader = "X-Redline-MCP"

type Client struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
	// MCP asks the API for the restricted run view used by MCP tools.
	MCP bool
}

// StatusError is a non-2xx API response.
type StatusError struct {
	Method, Path string
	Code         int
	Message      string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Code, e.Message)
}

func (c Client) Do(ctx context.Context, method, path string, body, output any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%s %s: encode request body: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(
		ctx, method, strings.TrimRight(c.BaseURL, "/")+path, reader,
	)
	if err != nil {
		return fmt.Errorf("%s %s: build request: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.MCP {
		req.Header.Set(MCPHeader, "1")
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		if problem.Error == "" {
			// resp.Status already starts with the code, which StatusError prints.
			problem.Error = http.StatusText(resp.StatusCode)
			if problem.Error == "" {
				problem.Error = "unexpected status"
			}
		}
		return &StatusError{Method: method, Path: path, Code: resp.StatusCode, Message: problem.Error}
	}
	if output != nil {
		if err := json.NewDecoder(resp.Body).Decode(output); err != nil {
			return fmt.Errorf("%s %s: decode response: %w", method, path, err)
		}
	}
	return nil
}
