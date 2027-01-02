package grokbot

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrUnknownCallback = errors.New("no pending grok-bot callback for this job")
	ErrCallbackAuth    = errors.New("grok-bot callback token rejected")
	ErrCallbackDone    = errors.New("grok-bot callback already delivered")
)

// Registry holds in-flight waiters keyed by Redline job/run id. The HTTP
// callback handler completes them; the harness waits on the channel.
type Registry struct {
	mu      sync.Mutex
	waiters map[string]*waiter
}

type waiter struct {
	token        string
	connectionID string
	result       chan CallbackPayload
	done         bool
	created      time.Time
}

func NewRegistry() *Registry {
	return &Registry{waiters: make(map[string]*waiter)}
}

// Register creates a pending waiter for jobID and returns a high-entropy
// callback token. The returned channel receives at most one payload.
func (r *Registry) Register(jobID string) (token string, results <-chan CallbackPayload, err error) {
	return r.RegisterFor(jobID, "")
}

// RegisterFor is Register, and records the runtime connection that owns the
// waiter so callback admission can be limited per connection.
func (r *Registry) RegisterFor(jobID, connectionID string) (token string, results <-chan CallbackPayload, err error) {
	if jobID == "" {
		return "", nil, fmt.Errorf("job id is required")
	}
	token, err = newCallbackToken()
	if err != nil {
		return "", nil, err
	}
	w := &waiter{
		token:        token,
		connectionID: connectionID,
		result:       make(chan CallbackPayload, 1),
		created:      time.Now().UTC(),
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.waiters[jobID]; ok && !existing.done {
		return "", nil, fmt.Errorf("grok-bot callback already pending for job %q", jobID)
	}
	r.waiters[jobID] = w
	return token, w.result, nil
}

// AcceptsToken reports whether bearerToken matches a pending callback.
// The public callback handler uses this before reading the request body so
// an unauthenticated client cannot hold the connection open.
func (r *Registry) AcceptsToken(bearerToken string) bool {
	if bearerToken == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	matched := 0
	token := []byte(bearerToken)
	for _, w := range r.waiters {
		if w.done {
			continue
		}
		matched |= subtle.ConstantTimeCompare([]byte(w.token), token)
	}
	return matched == 1
}

// ConnectionForToken returns the runtime connection recorded for a pending
// callback token. The callback handler uses it to cap in-flight reads per
// connection.
func (r *Registry) ConnectionForToken(bearerToken string) (string, bool) {
	if bearerToken == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	matched := 0
	connectionID := ""
	token := []byte(bearerToken)
	for _, w := range r.waiters {
		if w.done {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(w.token), token) == 1 {
			matched++
			connectionID = w.connectionID
		}
	}
	if matched != 1 {
		return "", false
	}
	return connectionID, true
}

// Complete delivers a callback for jobID when the Bearer token matches.
func (r *Registry) Complete(jobID, bearerToken string, payload CallbackPayload) error {
	if jobID == "" || bearerToken == "" {
		return ErrCallbackAuth
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	w, ok := r.waiters[jobID]
	if !ok {
		return ErrUnknownCallback
	}
	if subtle.ConstantTimeCompare([]byte(w.token), []byte(bearerToken)) != 1 {
		return ErrCallbackAuth
	}
	if w.done {
		return ErrCallbackDone
	}
	w.done = true
	payload.JobID = jobID
	select {
	case w.result <- payload:
	default:
	}
	close(w.result)
	delete(r.waiters, jobID)
	return nil
}

// Cancel removes a waiter without delivering a result (timeout / cancel).
func (r *Registry) Cancel(jobID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w, ok := r.waiters[jobID]; ok {
		if !w.done {
			w.done = true
			close(w.result)
		}
		delete(r.waiters, jobID)
	}
}

// Pending reports whether a waiter exists for jobID (tests / diagnostics).
func (r *Registry) Pending(jobID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	w, ok := r.waiters[jobID]
	return ok && !w.done
}

func newCallbackToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate grok-bot callback token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}
