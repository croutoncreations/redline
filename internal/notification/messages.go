package notification

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
)

// defaultTitle names events whose senders set only a message, so phones and
// the Mac app never show a blank heading or a raw event type.
func defaultTitle(event domain.NotificationEvent) string {
	title := ""
	switch event.Type {
	case domain.EventRunStarted:
		title = "Redline job started"
	case domain.EventRunCompleted:
		title = "Redline job completed"
	case domain.EventRunFailed:
		title = "Redline job failed"
		if event.Data["outcome"] == domain.RunOutcomeUsageLimited {
			title = "Redline job paused at usage limit"
		}
	case domain.EventSchedulerError:
		title = "Redline scheduler error"
	case domain.EventPrimerFailed:
		title = "Redline window primer failing"
	default:
		return ""
	}
	if event.ProviderAccountID != "" {
		title += " · " + event.ProviderAccountID
	}
	return title
}

// WithMessage renders reset and firesale events without changing their data.
// The Mac and Android apps find the "Mon 15:04 UTC" text of the matching data
// timestamp and replace it with the device's local time, so keep that format.
func WithMessage(event domain.NotificationEvent, provider string) domain.NotificationEvent {
	name := event.ProviderAccountID
	switch strings.ToLower(provider) {
	case "codex":
		name = "Codex"
	case "claude":
		name = "Claude"
	}
	d := event.Data
	// The account window is a billing month on Cursor and a week elsewhere.
	// Manual firesales pass the account label, so their data names the kind.
	kind := provider
	if d["provider"] != "" {
		kind = d["provider"]
	}
	period := "weekly"
	if strings.EqualFold(kind, "cursor") {
		period = "monthly"
	}
	if d["trigger"] == "manual" && provider != "" {
		name = provider
	}
	switch event.Type {
	case domain.EventAccountSessionKeyNeeded:
		label := d["label"]
		if label == "" {
			label = event.ProviderAccountID
		}
		if strings.EqualFold(provider, "anthropic-api-credits") {
			event.Title = label + " needs a fresh Claude Console session key"
			event.Message = "Claude API credits work is held on this account until you paste the sessionKey cookie from platform.claude.com " +
				"on the computer running Redline: pbpaste | redline account set-session-key " + event.ProviderAccountID
			break
		}
		event.Title = label + " needs a fresh OpenAI session key"
		event.Message = "OpenAI API credits work is held on this account until you paste one on the computer running Redline: " +
			"pbpaste | redline account set-session-key " + event.ProviderAccountID
	case domain.EventAccountNeedsLogin:
		label := d["label"]
		if label == "" {
			label = event.ProviderAccountID
		}
		dir := d["claude_config_dir"]
		event.Title = label + " needs to sign in to Claude Code"
		event.Message = "Its login can't be renewed in the background, so work is held on this account. Run CLAUDE_CONFIG_DIR=" +
			ShellPath(dir) + " claude and sign in with /login."
	case domain.EventResetExpiring:
		event.Title = name + " banked reset expiring"
		count, _ := strconv.Atoi(d["count"])
		if count < 1 {
			count = 1
		}
		noun, verb := "reset", "expires"
		if count > 1 {
			noun, verb = "resets", "expire"
		}
		expires, _ := time.Parse(time.RFC3339, d["expires_at"])
		duration := expires.Sub(event.OccurredAt)
		relative := fmt.Sprintf("%dh", int(math.Ceil(duration.Hours())))
		// Round minutes up first so 59m30s reads "1h", not "60m".
		if minutes := int(math.Ceil(duration.Minutes())); minutes < 60 {
			relative = fmt.Sprintf("%dm", max(0, minutes))
		}
		event.Message = fmt.Sprintf("%d %s %s in %s (%s).", count, noun, verb, relative, expires.UTC().Format("Mon 15:04 UTC"))
		if d["action"] == "redeem_now" {
			event.Message += " Redeem it now: redline reset redeem --provider " + event.ProviderAccountID
		}
	case domain.EventResetRedeemed:
		event.Title = name + " reset redeemed"
		event.Message = "Redeemed; the refill isn't visible yet. Check again in a few minutes."
		if d["verified"] == "true" {
			label, window := "Allowance", ""
			cleared := strings.Split(d["cleared"], ",")
			switch {
			case slices.Contains(cleared, "weekly"):
				label, window = "Weekly allowance", "weekly_remaining"
			case slices.Contains(cleared, "five_hour"):
				label, window = "5-hour window", "five_hour_remaining"
			}
			event.Message = label + " refilled."
			if remaining, err := strconv.ParseFloat(d[window], 64); window != "" && err == nil {
				event.Message = fmt.Sprintf("%s refilled (now %.0f%% remaining).", label, remaining*100)
			}
		}
	case domain.EventResetRedeemFailed:
		event.Title = name + " reset not redeemed"
		event.Message = d["reason"]
		switch event.Message {
		case "expired unused":
			event.Message = "Expired unused"
		case "redemption request outcome unknown at expiry; check the provider":
			event.Message = "Outcome unknown at expiry — check the provider"
		case "":
			event.Message = "Reset could not be redeemed. Check the provider."
		}
	case domain.EventFiresaleStarted:
		event.Title = name + " firesale started"
		if d["trigger"] == "manual" {
			deadline, _ := time.Parse(time.RFC3339Nano, d["deadline"])
			who := strings.TrimPrefix(d["started_by"], "device:")
			if d["started_by"] == "owner" {
				who = "you"
			}
			event.Message = name + " firesale started by " + who + " until " + deadline.UTC().Format("Mon 15:04 UTC") + ". Running queued work."
			break
		}
		if d["trigger"] == "reset_announcement" {
			deadline, _ := time.Parse(time.RFC3339Nano, d["deadline"])
			who := "Public trackers"
			switch d["account"] {
			case "thsottiaux":
				who = "Tibo"
			case "_mohansolo":
				who = "Varun Mohan"
			}
			event.Message = who + " announced a reset by " + deadline.UTC().Format("Mon 15:04 UTC") + ". Running queued work before it lands."
			if d["announcement_kind"] == "COMPLETED" {
				event.Message = who + " announced a reset that has not reached this account yet. Running queued work until it does, or " + deadline.UTC().Format("Mon 15:04 UTC") + " at the latest."
			}
			break
		}
		reset, _ := time.Parse(time.RFC3339, d["effective_reset_at"])
		deadline := reset.UTC().Format("Mon 15:04 UTC")
		// A credit balance has no weekly pace or capacity: its firesale is
		// about money that is about to lapse.
		if d["effective_reset_source"] == "credit_expiry" {
			event.Message = "Promotional API credit expires " + deadline + ". All job tiers unlocked."
			break
		}
		if source := d["effective_reset_source"]; source != "" && source != "weekly" {
			label := strings.ReplaceAll(source, "_", " ")
			switch source {
			case "predicted_global":
				label = "predicted global reset"
			case "session":
				label = "5-hour reset"
			}
			deadline = "the " + label + " at " + deadline
		}
		overflow, err := strconv.ParseFloat(d["overflow"], 64)
		if err == nil && d["overflow_available"] != "false" {
			event.Message = fmt.Sprintf("%.0f%% of %s capacity would go unused before %s.", overflow*100, period, deadline)
		} else {
			gap, _ := strconv.ParseFloat(d["pace_gap"], 64)
			event.Message = fmt.Sprintf("%.0f%% behind %s pace before %s.", gap*100, period, deadline)
		}
		event.Message += " All job tiers unlocked."
	case domain.EventFiresaleEnded:
		event.Title = name + " firesale ended"
		if d["trigger"] == "manual" {
			reason := map[string]string{"deadline_passed": "the deadline passed", "completed": "the " + period + " window reset", "stopped": "stopped by you"}[d["reason"]]
			event.Message = "Firesale ended: " + reason + ". Back to normal pacing."
			break
		}
		event.Message = "Back to normal pacing."
		if d["trigger"] == "reset_announcement" {
			reason := map[string]string{
				"deadline_passed": "The announced reset deadline passed.",
				"retracted":       "The reset announcement was retracted.",
				"completed":       "The reset was reported complete.",
				"stopped":         "Stopped by you.",
				"disabled":        "Reset announcement firesales are disabled.",
				"telemetry_gap":   "Usage readings were interrupted, so the reset may already have landed.",
			}[d["reason"]]
			if d["reason"] == "deadline_passed" && d["announcement_kind"] == "COMPLETED" {
				reason = "The announced reset did not reach this account in time."
			}
			if d["reason"] == "completed" && d["completion_source"] == "usage_refill" {
				reason = "Your weekly allowance refilled, so the reset has landed."
			}
			event.Message = reason + " " + event.Message
		}
	}
	return event
}

// ShellPath writes a path so it can be pasted into a shell: as is when it
// is plain, otherwise single-quoted with a leading "~/" left outside the
// quotes so the shell still expands it.
func ShellPath(path string) string {
	plain := true
	for _, r := range path {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("~/._-+", r)) {
			plain = false
			break
		}
	}
	if plain {
		return path
	}
	prefix := ""
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		prefix, path = "~/", rest
	}
	return prefix + "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
