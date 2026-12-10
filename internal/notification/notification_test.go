package notification_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/notification"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

func TestCommandSinkSendsJSONOnStdinAndMetadataInEnvironment(t *testing.T) {
	runner := &captureNotificationRunner{}
	event := domain.NotificationEvent{
		Version: 1, Type: domain.EventRunCompleted, RunID: "run-1", TaskID: "task-1",
		ProviderAccountID: "codex-main", Message: "Run completed",
	}
	err := (notification.CommandSink{Command: "./notify", Runner: runner}).Deliver(context.Background(), event)
	if err != nil {
		t.Fatal(err)
	}
	wantName, wantArgs := redprocess.ShellCommand("./notify")
	if runner.command.Name != wantName || strings.Join(runner.command.Args, " ") != strings.Join(wantArgs, " ") ||
		!strings.Contains(runner.stdin, `"type":"run.completed"`) ||
		!containsNotificationEnv(runner.command.Env, "REDLINE_EVENT_TYPE=run.completed") {
		t.Fatalf("command=%#v stdin=%s", runner.command, runner.stdin)
	}
}

func TestRecordOnlyNotifications(t *testing.T) {
	store := &fakeNotificationStore{}
	s := notification.Service{Enabled: true, Events: map[string]bool{domain.EventResetExpiring: true}, Store: store, Sink: notification.CommandSink{}}
	if err := s.Notify(t.Context(), domain.NotificationEvent{Type: domain.EventResetExpiring}); err != nil || store.status != "delivered" {
		t.Fatalf("err=%v store=%+v", err, store)
	}
}

func TestExplicitTestBypassesSubscriptionsButNotDisabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		store := &fakeNotificationStore{}
		s := notification.Service{Enabled: enabled, Store: store, Sink: notification.CommandSink{}}
		record, err := s.Test(t.Context(), domain.NotificationEvent{Type: domain.EventResetExpiring})
		if enabled && (err != nil || record.ID != 1 || record.Status != "delivered" || !store.created) {
			t.Fatalf("record=%+v err=%v store=%+v", record, err, store)
		}
		if !enabled && (err == nil || store.created) {
			t.Fatalf("disabled record=%+v err=%v", record, err)
		}
	}
}

func TestExplicitTestReturnsFailedDelivery(t *testing.T) {
	store := &fakeNotificationStore{}
	s := notification.Service{Enabled: true, Store: store, Sink: failingSink{}}
	record, err := s.Test(t.Context(), domain.NotificationEvent{Type: domain.EventResetExpiring})
	if err == nil || record.ID != 1 || record.Status != "failed" || record.LastError != "offline" || store.status != "failed" {
		t.Fatalf("record=%+v err=%v store=%+v", record, err, store)
	}
}

func TestServicePersistsFailedDelivery(t *testing.T) {
	store := &fakeNotificationStore{}
	service := notification.Service{
		Enabled: true, Events: map[string]bool{domain.EventRunFailed: true}, Store: store,
		Sink: failingSink{}, Timeout: time.Second,
		Now: func() time.Time { return time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC) },
	}
	err := service.Notify(context.Background(), domain.NotificationEvent{Version: 1, Type: domain.EventRunFailed, Message: "failed"})
	if err == nil || store.status != "failed" || !strings.Contains(store.lastError, "offline") {
		t.Fatalf("err=%v store=%#v", err, store)
	}
}

func TestServiceIgnoresDisabledAndUnsubscribedEvents(t *testing.T) {
	store := &fakeNotificationStore{}
	service := notification.Service{Enabled: true, Events: map[string]bool{domain.EventRunFailed: true}, Store: store, Sink: failingSink{}}
	if err := service.Notify(context.Background(), domain.NotificationEvent{Type: domain.EventRunCompleted}); err != nil || store.created {
		t.Fatalf("err=%v created=%v", err, store.created)
	}
}

func TestServiceBoundsDeliveryWithTimeout(t *testing.T) {
	store := &fakeNotificationStore{}
	service := notification.Service{
		Enabled: true, Events: map[string]bool{domain.EventRunFailed: true}, Store: store,
		Sink: blockingSink{}, Timeout: 10 * time.Millisecond,
	}
	err := service.Notify(context.Background(), domain.NotificationEvent{Type: domain.EventRunFailed})
	if !errors.Is(err, context.DeadlineExceeded) || store.status != "failed" {
		t.Fatalf("err=%v store=%#v", err, store)
	}
}

type captureNotificationRunner struct {
	command redprocess.Command
	stdin   string
}

func (r *captureNotificationRunner) Run(_ context.Context, command redprocess.Command) (int, error) {
	r.command = command
	data, _ := io.ReadAll(command.Stdin)
	r.stdin = string(data)
	return 0, nil
}

type fakeNotificationStore struct {
	created   bool
	status    string
	lastError string
}

func (s *fakeNotificationStore) CreateNotificationDelivery(_ context.Context, _ string, payload json.RawMessage, _ time.Time) (int64, error) {
	s.created = len(payload) > 0
	return 1, nil
}

func (s *fakeNotificationStore) CompleteNotificationDelivery(_ context.Context, _ int64, status, lastError string, _ time.Time) error {
	s.status, s.lastError = status, lastError
	return nil
}

type failingSink struct{}

func (failingSink) Deliver(context.Context, domain.NotificationEvent) error {
	return errors.New("offline")
}

type blockingSink struct{}

func (blockingSink) Deliver(ctx context.Context, _ domain.NotificationEvent) error {
	<-ctx.Done()
	return ctx.Err()
}

func containsNotificationEnv(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestFollowupProposalsAreRecordedEvenWhenNotListedInEvents(t *testing.T) {
	store := &fakeNotificationStore{}
	s := notification.Service{Enabled: true, Events: map[string]bool{domain.EventResetExpiring: true}, Store: store, Sink: notification.CommandSink{}}
	event := domain.NotificationEvent{Type: domain.EventFollowupProposed, Data: map[string]string{"push": "false"}}
	if err := s.Notify(t.Context(), event); err != nil || !store.created || store.status != "delivered" {
		t.Fatalf("err=%v store=%+v", err, store)
	}
}

func TestExistingHooksDoNotReceiveFollowupProposalsUnlessListed(t *testing.T) {
	runner := &captureNotificationRunner{}
	store := &fakeNotificationStore{}
	s := notification.Service{Enabled: true, Events: map[string]bool{domain.EventRunFailed: true}, Store: store,
		Sink: notification.CommandSink{Command: "./notify", Runner: runner}}
	if err := s.Notify(t.Context(), domain.NotificationEvent{Type: domain.EventFollowupProposed}); err != nil {
		t.Fatal(err)
	}
	if !store.created || runner.stdin != "" {
		t.Fatalf("recorded=%v hook stdin=%q", store.created, runner.stdin)
	}
	s.Events[domain.EventFollowupProposed] = true
	if err := s.Notify(t.Context(), domain.NotificationEvent{Type: domain.EventFollowupProposed}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.stdin, "followup.proposed") {
		t.Fatalf("listed event should reach the hook: %q", runner.stdin)
	}
}
