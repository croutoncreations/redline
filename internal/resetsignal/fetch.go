package resetsignal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTimeout                = 5 * time.Second
	defaultMaxBody                = int64(256 << 10)
	defaultBackoff                = 100 * time.Millisecond
	codexResetMinimumReadInterval = time.Minute
)

type Fetcher struct {
	HTTP      *http.Client
	Timeout   time.Duration
	MaxBody   int64
	UserAgent string
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) error
	// AllowHTTP is only for deterministic httptest servers.
	AllowHTTP bool
	// mediaType is the source's expected response type; empty means JSON.
	mediaType string
}

type fetchedDocument struct {
	Body     []byte
	Header   http.Header
	Metadata FetchMetadata
}

func (f Fetcher) get(ctx context.Context, feed, endpoint string) (fetchedDocument, *SourceError) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && !(f.AllowHTTP && parsed.Scheme == "http")) || parsed.User != nil {
		return fetchedDocument{}, sourceError(feed, "invalid_url", "source endpoint must be an absolute HTTPS URL", FetchMetadata{})
	}
	baseClient := f.HTTP
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	client := *baseClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	f.HTTP = &client
	if f.Timeout <= 0 {
		f.Timeout = defaultTimeout
	}
	if f.MaxBody <= 0 {
		f.MaxBody = defaultMaxBody
	}
	if f.Now == nil {
		f.Now = time.Now
	}
	if f.UserAgent == "" {
		f.UserAgent = "redline-reset-preview/dev (+https://github.com/croutoncreations/redline)"
	}
	if f.Sleep == nil {
		f.Sleep = sleepContext
	}
	if f.mediaType == "" {
		f.mediaType = "application/json"
	}

	ctx, cancel := context.WithTimeout(ctx, f.Timeout)
	defer cancel()
	metadata := FetchMetadata{}
	for attempt := 1; attempt <= 2; attempt++ {
		metadata.Attempts = attempt
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if requestErr != nil {
			return fetchedDocument{}, sourceError(feed, "request", requestErr.Error(), metadata)
		}
		req.Header.Set("Accept", f.mediaType)
		req.Header.Set("User-Agent", f.UserAgent)
		resp, requestErr := f.HTTP.Do(req)
		if requestErr != nil {
			if attempt == 1 && ctx.Err() == nil {
				metadata.BackoffApplied = retryFloor(feed)
				if canRetryWithinContext(ctx, metadata.BackoffApplied) {
					if err := f.Sleep(ctx, metadata.BackoffApplied); err == nil {
						continue
					}
				} else {
					return fetchedDocument{}, sourceError(feed, "retry_deferred", "transient fetch failure; retry delay exceeds bounded request budget", metadata)
				}
			}
			return fetchedDocument{}, sourceError(feed, "fetch", requestErr.Error(), metadata)
		}
		metadata.StatusCode = resp.StatusCode
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if retry && attempt == 1 {
			serverDelay, validRetryAfter := retryDelay(resp.Header.Get("Retry-After"), f.Now())
			if validRetryAfter {
				metadata.RetryAfter = serverDelay
			}
			delay := serverDelay
			if delay < retryFloor(feed) {
				delay = retryFloor(feed)
			}
			metadata.BackoffApplied = delay
			_ = resp.Body.Close()
			if !canRetryWithinContext(ctx, delay) {
				code := "retry_deferred"
				if resp.StatusCode == http.StatusTooManyRequests {
					code = "rate_limited"
				}
				return fetchedDocument{}, sourceError(feed, code, "source retry delay exceeds bounded request budget; no early retry was sent", metadata)
			}
			if err := f.Sleep(ctx, delay); err == nil {
				continue
			}
			code := "retry_deferred"
			if resp.StatusCode == http.StatusTooManyRequests {
				code = "rate_limited"
			}
			return fetchedDocument{}, sourceError(feed, code, "source retry wait was interrupted; no retry was sent", metadata)
		}
		if resp.StatusCode != http.StatusOK {
			// A final attempt can extend the lockout used by later poll cycles.
			if delay, valid := retryDelay(resp.Header.Get("Retry-After"), f.Now()); valid && delay > metadata.RetryAfter {
				metadata.RetryAfter = delay
			}
			_ = resp.Body.Close()
			code := "http_status"
			if resp.StatusCode == http.StatusTooManyRequests {
				code = "rate_limited"
			}
			return fetchedDocument{}, sourceError(feed, code, fmt.Sprintf("source returned HTTP %d", resp.StatusCode), metadata)
		}
		mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mediaErr != nil || mediaType != f.mediaType {
			_ = resp.Body.Close()
			code := "not_json"
			if f.mediaType != "application/json" {
				code = "unexpected_type"
			}
			return fetchedDocument{}, sourceError(feed, code, "source response is not "+f.mediaType, metadata)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, f.MaxBody+1))
		_ = resp.Body.Close()
		if readErr != nil {
			return fetchedDocument{}, sourceError(feed, "read", readErr.Error(), metadata)
		}
		if int64(len(body)) > f.MaxBody {
			return fetchedDocument{}, sourceError(feed, "oversized", fmt.Sprintf("source response exceeds %d bytes", f.MaxBody), metadata)
		}
		return fetchedDocument{Body: body, Header: resp.Header.Clone(), Metadata: metadata}, nil
	}
	return fetchedDocument{}, sourceError(feed, "fetch", "source retry budget exhausted", metadata)
}

func decodeOne(body []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func sourceError(feed, code, message string, metadata FetchMetadata) *SourceError {
	return &SourceError{Feed: feed, Code: code, Message: message, Metadata: metadata}
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryDelay(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}
		// A delay too large to represent is still a valid instruction to
		// wait: saturate rather than overflow into a negative duration that
		// the caller would replace with a short floor and retry early.
		if seconds > int64(math.MaxInt64/time.Second) {
			return time.Duration(math.MaxInt64), true
		}
		return time.Duration(seconds) * time.Second, true
	} else if errors.Is(err, strconv.ErrRange) && strings.Trim(value, "0123456789") == "" {
		// ParseInt reports ErrRange as soon as a digit prefix overflows, before
		// it reads the rest, so only an all-digit value is a valid delay.
		return time.Duration(math.MaxInt64), true
	}
	if date, err := http.ParseTime(value); err == nil && date.After(now) {
		return date.Sub(now), true
	}
	return 0, false
}

func retryFloor(feed string) time.Duration {
	if feed == "codex-reset" {
		return codexResetMinimumReadInterval
	}
	return defaultBackoff
}

func canRetryWithinContext(ctx context.Context, delay time.Duration) bool {
	deadline, ok := ctx.Deadline()
	if !ok {
		return true
	}
	return delay > 0 && time.Until(deadline) > delay
}
