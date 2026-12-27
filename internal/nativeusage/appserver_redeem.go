package nativeusage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/google/uuid"
)

// Keep the existing keys for retries of durable attempts, even after
// changing collectors. Never spend against a different signed-in account.
const MaxRedemptionGeneration = 1000

var redemptionGenerationNamespace = uuid.MustParse("5f0c2a8e-3b7d-4e0a-9c61-7a2d4b8e1f93")

func RedemptionRetryKey(first string, generation int) string {
	return uuid.NewSHA1(redemptionGenerationNamespace, []byte(fmt.Sprintf("%s:%d", first, generation))).String()
}

func codexRequestKey(account, credit string) string {
	return uuid.NewSHA1(redemptionNamespace, []byte(account+":"+credit)).String()
}

func matchesCodexRequest(account string, req RedeemRequest) bool {
	first := codexRequestKey(account, req.ResetID)
	if req.RequestID == first {
		return true
	}
	for i := 1; i <= MaxRedemptionGeneration; i++ {
		if req.RequestID == RedemptionRetryKey(first, i) {
			return true
		}
	}
	return false
}

func (s *codexSession) redemptionAccount() (string, error) {
	raw, err := s.call("account/rateLimits/read", nil)
	if err != nil {
		return "", err
	}
	var report struct {
		AccountID string `json:"accountId"`
	}
	if json.Unmarshal(raw, &report) != nil || strings.TrimSpace(report.AccountID) == "" {
		return "", errors.New("Codex did not identify the account for redemption")
	}
	return report.AccountID, nil
}

func (c CodexAppServer) redeem(ctx context.Context, p config.Provider, req RedeemRequest, result RedeemResult) (RedeemResult, error) {
	s, err := c.open(ctx, p)
	if err != nil {
		return result, err
	}
	defer s.close()
	account, err := s.redemptionAccount()
	if err != nil {
		return result, err
	}
	// The app server has no dry-run RPC. Validate login and read access only.
	if req.DryRun {
		result.Outcome = "dry_run_ok"
		result.Reason = "Codex account verified. No consumption request sent."
		return result, nil
	}
	if !matchesCodexRequest(account, req) {
		return result, errors.New("Codex login does not match the pending reset request")
	}
	raw, err := s.call("account/rateLimitResetCredit/consume", map[string]string{"creditId": req.ResetID, "idempotencyKey": req.RequestID})
	var reply struct{ Outcome string }
	if err != nil || json.Unmarshal(raw, &reply) != nil {
		return result, ErrIndeterminate
	}
	switch reply.Outcome {
	case "reset":
		result.Code, result.Outcome = "reset", "redeemed"
	case "alreadyRedeemed":
		result.Code, result.Outcome = "already_redeemed", "redeemed"
	case "nothingToReset":
		result.Code, result.Outcome = "nothing_to_reset", "nothing_to_reset"
	case "noCredit":
		result.Code, result.Outcome = "no_credit", "gone"
	default:
		return result, ErrIndeterminate
	}
	return result, nil
}
