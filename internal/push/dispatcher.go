package push

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

type Store interface {
	ActivePushRegistrations(context.Context, string) ([]store.PushRegistration, error)
	ActivePushRegistration(ctx context.Context, issuer, id string) (store.PushRegistration, bool, error)
	DeletePushRegistrationToken(context.Context, string, string) error
}
type Stats struct {
	Dropped   uint64 `json:"dropped"`
	Coalesced uint64 `json:"coalesced"`
}
type outcome struct {
	woken      bool
	configured bool
}

type job struct {
	allowIOS     bool
	registration store.PushRegistration
	hint         WakeHint
	category     string
	// waiters receive this wake's outcome exactly once. A follow-up wake can
	// carry several, one per waited dispatch merged into it.
	waiters []chan outcome
}

// answer reports the wake's outcome to every waited dispatch counting on it.
func (j job) answer(result outcome) {
	for _, done := range j.waiters {
		done <- result
	}
}

type Dispatcher struct {
	// AllowIOS is installed by the desktop before dispatch begins.
	AllowMobile func(domain.NotificationEvent) bool
	AllowIOS    func(context.Context, domain.NotificationEvent) bool
	store       Store
	issuer      string
	transport   Transport
	logger      *log.Logger
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	queue       chan job
	pending     map[string]bool
	// inFlight marks devices whose wake is being sent. A delivery that
	// arrives then may postdate the device's fetch, so it records one
	// follow-up wake instead of being dropped. A waited dispatch always
	// records the follow-up for a pending device, so the wake it counts
	// carries its hint. Guarded by mu.
	inFlight map[string]bool
	followUp map[string]job
	closed   bool
	started  bool
	stats    Stats
	workers  sync.WaitGroup
	// unavailable marks providers known to be unconfigured, so each outage
	// logs once; that provider's next successful wake clears it. Guarded by mu.
	unavailable map[string]bool
}

// noteUnavailable logs the first "not configured" signal of an outage.
func (d *Dispatcher) noteUnavailable(provider string, reason error) {
	d.mu.Lock()
	first := !d.unavailable[provider]
	d.unavailable[provider] = true
	d.mu.Unlock()
	if first {
		d.logger.Print(reason)
	}
}

// describe identifies a wake in logs by its content-free hint.
func (h WakeHint) describe() string {
	return fmt.Sprintf("delivery %d (%s)", h.DeliveryID, h.Kind)
}

// drop counts and logs a wake that found the queue full. Callers hold mu.
func (d *Dispatcher) drop(item job) {
	d.stats.Dropped++
	d.logger.Printf("push queue full (%d pending); dropped wake for %s to device %s, %d dropped since start",
		cap(d.queue), item.hint.describe(), item.registration.DeviceSessionID, d.stats.Dropped)
}

func (d *Dispatcher) noteAvailable(provider string) {
	d.mu.Lock()
	delete(d.unavailable, provider)
	d.mu.Unlock()
}

func NewDispatcher(s Store, issuer string, t Transport, logger *log.Logger) *Dispatcher {
	if t == nil {
		t = Disabled{}
	}
	if logger == nil {
		logger = log.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Dispatcher{store: s, issuer: issuer, transport: t, logger: logger, ctx: ctx, cancel: cancel, queue: make(chan job, 256), pending: map[string]bool{}, inFlight: map[string]bool{}, followUp: map[string]job{}, unavailable: map[string]bool{}}
	return d
}

// Configured reports whether this desktop loaded a push transport at startup.
// A configured transport does not guarantee an upstream provider can deliver.
func (d *Dispatcher) Configured() bool {
	_, disabled := d.transport.(Disabled)
	return !disabled
}

func (d *Dispatcher) Stats() Stats { d.mu.Lock(); defer d.mu.Unlock(); return d.stats }
func (d *Dispatcher) Close() {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		d.cancel()
		close(d.queue)
	}
	d.mu.Unlock()
	d.workers.Wait()
}
func kind(event string) string {
	switch strings.SplitN(event, ".", 2)[0] {
	case "reset":
		return "reset"
	case "firesale":
		return "firesale"
	case "test":
		return "test"
	default:
		return "job"
	}
}
func (d *Dispatcher) Dispatch(ctx context.Context, id int64, event string, wait bool) domain.PushResult {
	// A category alone cannot establish account eligibility. All real
	// deliveries pass the complete event through DispatchEvent.
	return d.dispatch(ctx, id, event, category(event, ""), wait, domain.NotificationEvent{Type: event})
}

// DispatchEvent keeps the detailed category local, including for test pushes.
func (d *Dispatcher) DispatchEvent(ctx context.Context, id int64, event domain.NotificationEvent, test bool) domain.PushResult {
	name := event.Type
	if test {
		name = "test"
	}
	return d.dispatch(ctx, id, name, category(event.Type, event.Data["outcome"]), test, event)
}

func (d *Dispatcher) dispatch(ctx context.Context, id int64, event, topic string, wait bool, detail domain.NotificationEvent) domain.PushResult {
	result := domain.PushResult{Configured: true}
	hint := WakeHint{DeliveryID: id, Kind: kind(event)}
	if disabled, ok := d.transport.(Disabled); ok {
		d.noteUnavailable("", disabled.Wake(ctx, Wake{}))
		result.Configured = false
		return result
	}
	if d.AllowMobile != nil && !d.AllowMobile(detail) {
		return result
	}
	registrations, err := d.store.ActivePushRegistrations(ctx, d.issuer)
	if err != nil {
		d.logger.Printf("push wake skipped for %s: list push registrations: %v", hint.describe(), err)
		return result
	}
	// Never perform visibility lookups while holding the dispatcher mutex
	// or for a desktop without iOS registrations.
	allowIOS := d.AllowIOS == nil
	if !allowIOS {
		for _, r := range registrations {
			if r.Platform == "ios" {
				allowIOS = d.AllowIOS(ctx, detail)
				break
			}
		}
	}
	var completions []chan outcome
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return result
	}
	if !d.started {
		d.started = true
		for range 4 {
			d.workers.Add(1)
			go d.worker()
		}
	}
	for _, registration := range registrations {
		if (!allowIOS && registration.Platform == "ios") || muted(registration.Muted, topic) {
			continue
		}
		device := registration.DeviceSessionID
		item := job{allowIOS: allowIOS, registration: registration, hint: hint, category: topic}
		var done chan outcome
		if wait {
			done = make(chan outcome, 1)
			item.waiters = []chan outcome{done}
		}
		if d.pending[device] {
			d.stats.Coalesced++
			if wait || d.inFlight[device] {
				// The latest hint wins; earlier waiters still get an answer.
				item.waiters = append(d.followUp[device].waiters, item.waiters...)
				d.followUp[device] = item
				if done != nil {
					completions = append(completions, done)
				}
			}
			continue
		}
		select {
		case d.queue <- item:
			d.pending[device] = true
			if done != nil {
				completions = append(completions, done)
			}
		default:
			d.drop(item)
		}
	}
	d.mu.Unlock()
	for _, done := range completions {
		select {
		case sent := <-done:
			if !sent.configured {
				result.Configured = false
			}
			if sent.woken {
				result.Woken++
			}
		case <-ctx.Done():
			return result
		}
	}
	return result
}

// FCM can reject a wake sent immediately after the SDK issues a new token.
// Hold only the remainder of this short registration window, never retry a
// rejected token, and recheck rotation, revocation and mutes before sending.
const fcmRegistrationWindow = 2 * time.Second

func (d *Dispatcher) readyRegistration(ctx context.Context, id string) (store.PushRegistration, bool, error) {
	for {
		r, active, err := d.store.ActivePushRegistration(ctx, d.issuer, id)
		if err != nil || !active || r.Platform != "android" || r.Provider != "fcm" {
			return r, active, err
		}
		age := time.Since(r.UpdatedAt)
		if age < 0 || age >= fcmRegistrationWindow {
			return r, true, nil
		}
		timer := time.NewTimer(fcmRegistrationWindow - age)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return store.PushRegistration{}, false, ctx.Err()
		}
	}
}

func (d *Dispatcher) worker() {
	defer d.workers.Done()
	for item := range d.queue {
		d.mu.Lock()
		d.inFlight[item.registration.DeviceSessionID] = true
		d.mu.Unlock()
		ok := false
		configured := true
		if d.ctx.Err() == nil {
			ctx, cancel := context.WithTimeout(d.ctx, 10*time.Second)
			// Re-resolve at send time: while queued, the session may have been
			// revoked or rotated out (skip), or the device may have refreshed
			// its token (send to the current one; wakes are coalesced per device).
			r, active, err := d.readyRegistration(ctx, item.registration.DeviceSessionID)
			switch {
			case errors.Is(err, context.Canceled) && d.ctx.Err() != nil:
				// Normal shutdown while a registration was settling.
			case err != nil:
				d.logger.Printf("push wake failed for %s to device %s: look up push registration: %v",
					item.hint.describe(), item.registration.DeviceSessionID, err)
			case active && (r.Platform != "ios" || item.allowIOS) && !muted(r.Muted, item.category):
				err = d.transport.Wake(ctx, Wake{Provider: r.Provider, Token: r.Token, Platform: r.Platform, Hint: item.hint})
				switch {
				case err == nil:
					ok = true
					d.noteAvailable(r.Provider)
				case errors.Is(err, ErrNotConfigured):
					configured = false
					d.noteUnavailable(r.Provider, err)
				case errors.Is(err, ErrUnregistered):
					if err := d.store.DeletePushRegistrationToken(ctx, r.DeviceSessionID, r.Token); err != nil {
						d.logger.Printf("push registration removal failed for device %s after its token was reported unregistered on %s: %v",
							r.DeviceSessionID, item.hint.describe(), err)
					} else {
						d.logger.Printf("push token unregistered for device %s (%s/%s) on %s; dropped that token, the device must register again unless it already sent a new one",
							r.DeviceSessionID, r.Provider, r.Platform, item.hint.describe())
					}
				default:
					d.logger.Printf("push wake failed for %s to device %s (%s/%s): %v",
						item.hint.describe(), r.DeviceSessionID, r.Provider, r.Platform, err)
				}
			}
			cancel()
		}
		d.finish(item.registration.DeviceSessionID)
		item.answer(outcome{woken: ok, configured: configured})
	}
}

// finish releases a device after its wake and queues the follow-up wake
// recorded while that wake was pending, if any. A follow-up that cannot be
// queued answers its waiters as not woken.
func (d *Dispatcher) finish(device string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.inFlight, device)
	next, ok := d.followUp[device]
	delete(d.followUp, device)
	if ok && !d.closed {
		select {
		case d.queue <- next:
			return
		default:
			d.drop(next)
		}
	}
	if ok {
		next.answer(outcome{configured: true})
	}
	delete(d.pending, device)
}

// Keep these device-local names in sync with the mobile notification categories.
func category(event, outcome string) string {
	switch {
	case event == "followup.proposed":
		return "followups"
	case event == "reset.announced":
		return "reset_announcements"
	case strings.HasPrefix(event, "reset."):
		return "resets"
	case strings.HasPrefix(event, "account."):
		return "accounts"
	case strings.HasPrefix(event, "firesale."):
		return "firesale"
	case event == "run.failed" && outcome == "usage_limit_waiting":
		return "jobs"
	case event == "run.failed" || event == "scheduler.error" || event == "primer.failed":
		return "errors"
	default:
		return "jobs"
	}
}

func ValidMuted(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 96 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range strings.Split(value, ",") {
		switch name {
		case "resets", "reset_announcements", "accounts", "firesale", "errors", "jobs", "followups":
			if seen[name] {
				return false
			}
			seen[name] = true
		default:
			return false
		}
	}
	return true
}

func muted(value, category string) bool {
	return value != "" && slices.Contains(strings.Split(value, ","), category)
}
