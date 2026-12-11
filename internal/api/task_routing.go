package api

import (
	"context"
	"fmt"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
)

// Routing remains inside the normal provider admission path. Each approved
// profile gets its own model/pool checks; no task is pinned by an earlier read
// of whichever account looked best when the owner queued it.
func (s *Server) evaluateCandidate(ctx context.Context, provider string, task domain.Task, suppliedRevision string, snapshot decision.UsageSnapshot, base decision.Result, revisions map[string]profileRevision) (candidateVerdict, error) {
	ids := append([]string{task.ExecutionProfileID}, task.FallbackExecutionProfileIDs...)
	primary, err := s.store.GetProfile(ctx, task.ExecutionProfileID)
	if err != nil {
		return candidateVerdict{}, err
	}
	last := candidateVerdict{Result: base, Reason: "no approved profile belongs to this account"}
	for _, id := range ids {
		p, err := s.store.GetProfile(ctx, id)
		if err != nil {
			return last, err
		}
		if p.ProviderAccountID != provider {
			continue
		}
		if id != primary.ID {
			if err := domain.CompatibleExecutionProfiles(primary, p); err != nil {
				last.Reason = err.Error()
				continue
			}
		}
		routed := task
		routed.ExecutionProfileID = id
		v, err := s.evaluateCandidateProfile(ctx, provider, routed, suppliedRevision, snapshot, base, revisions)
		if err != nil {
			return v, err
		}
		if v.Eligible {
			return v, nil
		}
		last = v
	}
	return last, nil
}

func (s *Server) dispatchAcrossTaskProfiles(ctx context.Context, task domain.Task, trigger string) (schedulerResponse, bool, error) {
	var response schedulerResponse
	var firstErr error
	evaluated := false
	seen := map[string]bool{}
	for _, id := range append([]string{task.ExecutionProfileID}, task.FallbackExecutionProfileIDs...) {
		profile, err := s.store.GetProfile(ctx, id)
		if err != nil {
			if isContextCancellation(err) {
				return response, false, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if seen[profile.ProviderAccountID] {
			continue
		}
		seen[profile.ProviderAccountID] = true
		candidate, admitted, err := s.dispatch(ctx, schedulerRequest{ProviderAccountID: profile.ProviderAccountID, RequestedTaskID: task.ID}, trigger)
		if admitted {
			return candidate, true, err
		}
		if err != nil {
			if isContextCancellation(err) {
				return response, false, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// Keep the first valid evaluation when no route admits the task. A
		// later paused or failing fallback must not replace the primary's WAIT.
		if !evaluated {
			response = candidate
			evaluated = true
		}
	}
	if !evaluated && firstErr != nil {
		return response, false, firstErr
	}
	return response, false, nil
}

func (s *Server) validateTaskRouting(ctx context.Context, task domain.Task) error {
	for _, id := range append([]string{task.ExecutionProfileID}, task.FallbackExecutionProfileIDs...) {
		profile, err := s.store.GetProfile(ctx, id)
		if err != nil {
			return err
		}
		account, ok := s.config.Providers[profile.ProviderAccountID]
		if !ok {
			return fmt.Errorf("profile %q account is not configured", id)
		}
		if err := profileHarnessFitsAccount(profile, account); err != nil {
			return err
		}
	}
	return nil
}
