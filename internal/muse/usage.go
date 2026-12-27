// Package muse meters the Muse personal assistant and submits side chats via muse-cli.
package muse

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

const Guidance = "Muse requires muse-cli on the computer running Redline. Install it separately, run muse-cli auth export and verify muse-cli status."

type Source struct {
	Next interface {
		Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error)
	}
	Now func() time.Time
}

func (Source) Name() string { return "native" }

func (s Source) Fetch(ctx context.Context, p config.Provider) (decision.UsageSnapshot, []byte, error) {
	if !p.IsMuse() {
		return s.Next.Fetch(ctx, p)
	}
	if p.MuseIdentity == "" {
		return decision.UsageSnapshot{}, nil, errors.New("Muse account is not linked")
	}
	snap, _, err := Check(ctx, p.MuseIdentity, s.Now)
	return snap, nil, err
}

type signedOutError struct{}

func (signedOutError) Error() string  { return "Muse session unavailable. " + Guidance }
func (signedOutError) Reason() string { return "signed_out" }

var loginError signedOutError

// Only accept the CLI's standard local cookie file. Never take a path,
// host or cookie from the API, profile or task.
func login() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", loginError
	}
	dir := filepath.Join(home, ".config", "muse-cli")
	path := filepath.Join(dir, "cookies.txt")
	var cfg struct {
		CookiesFile string `json:"cookies_file"`
		VM          string `json:"vm_id"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if (err != nil && !os.IsNotExist(err)) || (err == nil && json.Unmarshal(data, &cfg) != nil) {
		return "", errors.New("cannot read muse-cli configuration")
	}
	if (cfg.CookiesFile != "" && cfg.CookiesFile != path) || cfg.VM != "" {
		return "", errors.New("Muse requires the default muse-cli cookie file and no VM override")
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return "", loginError
	}
	return cookieHeader(string(data))
}

func cookieHeader(data string) (string, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(data, "\ufeff"))
	if strings.Contains(raw, "\t") {
		var pairs []string
		for _, line := range strings.Split(raw, "\n") {
			fields := strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "#HttpOnly_"), "\r"), "\t")
			if len(fields) == 7 && strings.TrimPrefix(fields[0], ".") == "muse.ai" {
				pairs = append(pairs, fields[5]+"="+fields[6])
			}
		}
		raw = strings.Join(pairs, "; ")
	}
	if strings.ContainsAny(raw, "\r\n") {
		return "", loginError
	}
	for _, part := range strings.Split(raw, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "hatch_sess="); ok && v != "" {
			return raw, nil
		}
	}
	return "", loginError
}

// The Next action is public deployment metadata. Cache only its ID, never
// the login, page contents, or subscription response.
var actionCache struct {
	sync.Mutex
	id string
}
var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func request(ctx context.Context, path, cookie, action string) ([]byte, int, error) {
	method := "GET"
	var body io.Reader
	if action != "" {
		method = "POST"
		body = strings.NewReader(`[{"includeAgreement":true}]`)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://muse.ai"+path, body)
	if err != nil {
		return nil, 0, errors.New("invalid Muse request")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36")
	if action != "" {
		req.Header.Set("Next-Action", action)
		req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
		req.Header.Set("Accept", "text/x-component")
		req.Header.Set("Origin", "https://muse.ai")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		req.Header.Set("Sec-Fetch-Dest", "empty")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.New("Muse request failed")
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode/100 == 3 {
		return nil, res.StatusCode, loginError
	}
	if res.StatusCode != 200 {
		return nil, res.StatusCode, fmt.Errorf("Muse returned HTTP %d", res.StatusCode)
	}
	const limit = 8 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit {
		return nil, 200, errors.New("invalid Muse response")
	}
	return b, 200, nil
}

// See also CodexBar’s MuseAI provider for the subscription page protocol.
var chunkRE = regexp.MustCompile(`static/(?:immutable/)?chunks/[\w~.-]+\.js`)

// Only the subscription read action is eligible. No downloaded code is executed.
var actionRE = regexp.MustCompile(`"([0-9a-f]{40,80})",[^"]{0,200}"fetchSubscriptionAction"`)

func discover(ctx context.Context, cookie string) (string, error) {
	page, _, err := request(ctx, "/", cookie, "")
	if err != nil {
		return "", err
	}
	seen := map[string]bool{}
	var paths []string
	for _, path := range chunkRE.FindAllString(string(page), -1) {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
		if len(paths) == 192 {
			break
		}
	}
	// Page-specific chunks tend to follow the shared runtime.
	for i := len(paths) - 1; i >= 0 && ctx.Err() == nil; i-- {
		chunk, status, err := request(ctx, "/_next/"+paths[i], "", "")
		if err != nil {
			if status == 404 {
				continue
			}
			return "", err
		}
		if match := actionRE.FindSubmatch(chunk); match != nil {
			return string(match[1]), nil
		}
	}
	return "", errors.New("cannot locate Muse subscription action")
}

func subscription(ctx context.Context, cookie string) ([]byte, error) {
	actionCache.Lock()
	id := actionCache.id
	actionCache.Unlock()
	if id != "" {
		data, status, err := request(ctx, "/", cookie, id)
		if status != 400 && status != 404 && status != 409 {
			return data, err
		}
	}
	id, err := discover(ctx, cookie)
	if err != nil {
		return nil, err
	}
	data, _, err := request(ctx, "/", cookie, id)
	if err == nil {
		actionCache.Lock()
		actionCache.id = id
		actionCache.Unlock()
	}
	return data, err
}

func digest(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func Check(ctx context.Context, expected string, now func() time.Time) (decision.UsageSnapshot, string, error) {
	var empty decision.UsageSnapshot
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cookie, err := login()
	if err != nil {
		return empty, "", err
	}
	data, _, err := request(ctx, "/api/session", cookie, "")
	if err != nil {
		return empty, "", err
	}
	var session struct {
		VM string `json:"vm_id"`
	}
	if json.Unmarshal(data, &session) != nil || session.VM == "" {
		return empty, "", errors.New("Muse assistant unavailable. Check muse-cli status")
	}
	id := digest(session.VM)
	if expected != "" && expected != id {
		return empty, "", errors.New("Muse assistant changed. Verify the login and link the account again")
	}
	data, err = subscription(ctx, cookie)
	if err != nil {
		return empty, "", err
	}
	if now == nil {
		now = time.Now
	}
	snap, err := parse(data, now().UTC())
	return snap, id, err
}

// Parse only numbered React Flight rows. Top-ups have no weekly reset.
var flightRow = regexp.MustCompile(`^[0-9a-f]+$`)

func parse(data []byte, now time.Time) (decision.UsageSnapshot, error) {
	const week = 7 * 24 * time.Hour
	for _, line := range strings.Split(string(data), "\n") {
		key, body, ok := strings.Cut(line, ":")
		var row struct {
			Success      bool
			Subscription struct {
				Usage struct {
					PercentUsed *float64
					ResetsAt    int64
				}
			}
		}
		if !ok || !flightRow.MatchString(key) || json.Unmarshal([]byte(body), &row) != nil || !row.Success {
			continue
		}
		u := row.Subscription.Usage
		reset := time.Unix(u.ResetsAt, 0).UTC()
		if u.ResetsAt > 1e12 {
			reset = time.UnixMilli(u.ResetsAt).UTC()
		}
		if u.PercentUsed == nil || *u.PercentUsed < 0 || *u.PercentUsed > 100 || !reset.After(now) || reset.After(now.Add(week+time.Hour)) {
			break
		}
		remaining := (100 - *u.PercentUsed) / 100
		const period = int64(week / time.Second)
		return decision.UsageSnapshot{
			Provider: "muse", Source: "native", Confidence: "high", ObservedAt: now,
			Weekly: decision.UsageWindow{Remaining: remaining, ResetsAt: reset, PeriodSeconds: period},
			Allowances: []decision.AllowanceWindow{{
				Key: "weekly", Role: "weekly", Scope: "account", SourceLabel: "Muse weekly allowance",
				Remaining: remaining, ResetsAt: reset, PeriodDurationSeconds: period,
			}},
		}, nil
	}
	return decision.UsageSnapshot{}, errors.New("missing or invalid Muse weekly allowance or reset")
}
