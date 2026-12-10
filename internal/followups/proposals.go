package followups

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
)

// Limits on what one run may propose.
const (
	MaxPerRun        = 10
	MaxTitle         = 80
	MaxSummary       = 600
	MaxEvidenceLines = 8
	MaxEvidenceLine  = 300
	MaxImpact        = 300
	MaxPrompt        = 16 * 1024
	maxFileBytes     = 256 * 1024
)

var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// FileName is where a run writes its proposals, inside its artifact folder.
const FileName = "followups.json"

type proposalFile struct {
	Version   int    `json:"version"`
	ReportURL string `json:"report_url"`
	Summary   string `json:"summary"`
	Followups []struct {
		domain.FollowupProposal
	} `json:"followups"`
}

// Rejection explains why one proposed item was not accepted.
type Rejection struct {
	Key    string `json:"id"`
	Reason string `json:"reason"`
}

// Proposals is the outcome of reading a run's proposals file.
type Proposals struct {
	Present   bool
	Summary   string
	ReportURL string
	Accepted  []domain.FollowupProposal
	Rejected  []Rejection
}

// ReadProposals reads and validates the file a run wrote. A missing file
// means the run proposed nothing. Items are checked one by one; a bad item
// is rejected with its reason and the rest are kept. Proposals must target a
// repository or profile Redline already knows; an item naming neither runs
// in the repository of the profile that proposed it (sourceProfile).
func ReadProposals(path string, profiles []domain.ExecutionProfile, sourceProfile string) (Proposals, error) {
	var out Proposals
	// The run controls this path: refuse symlinks (which could point outside
	// the artifact folder) and anything but a regular file (a FIFO would
	// block the executor forever).
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("check follow-ups file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return out, fmt.Errorf("follow-ups file must be a regular file, not a symlink or device")
	}
	file, err := openNoFollow(path)
	if err != nil {
		return out, fmt.Errorf("open follow-ups file: %w", err)
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() {
		return out, fmt.Errorf("follow-ups file must be a regular file")
	}
	out.Present = true
	raw, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return out, fmt.Errorf("read follow-ups file: %w", err)
	}
	if len(raw) > maxFileBytes {
		return out, fmt.Errorf("follow-ups file is larger than %d KiB", maxFileBytes/1024)
	}
	var doc proposalFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return out, fmt.Errorf("follow-ups file is not valid JSON: %w", err)
	}
	if doc.Version != 1 {
		return out, fmt.Errorf("follow-ups file version must be 1")
	}
	if doc.ReportURL != "" {
		parsed, err := url.Parse(doc.ReportURL)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return out, fmt.Errorf("report_url must be an https link")
		}
	}
	out.Summary = truncate(strings.TrimSpace(doc.Summary), MaxSummary)
	out.ReportURL = doc.ReportURL
	repos := map[string]bool{}
	byProfile := map[string]string{}
	for _, profile := range profiles {
		if repo := cleanRepo(profile.Repository); repo != "" {
			repos[repo] = true
		}
		byProfile[profile.ID] = cleanRepo(profile.Repository)
	}
	seen := map[string]bool{}
	for _, wrapped := range doc.Followups {
		p := wrapped.FollowupProposal
		reject := func(reason string) { out.Rejected = append(out.Rejected, Rejection{Key: p.Key, Reason: reason}) }
		if len(out.Accepted) >= MaxPerRun {
			reject(fmt.Sprintf("more than %d follow-ups in one run", MaxPerRun))
			continue
		}
		if !keyPattern.MatchString(p.Key) {
			reject("id must be lowercase letters, digits and hyphens")
			continue
		}
		if seen[p.Key] {
			reject("duplicate id")
			continue
		}
		p.Title = strings.TrimSpace(p.Title)
		p.Finding.Summary = strings.TrimSpace(p.Finding.Summary)
		p.Prompt = strings.TrimSpace(p.Prompt)
		switch {
		case p.Title == "" || len([]rune(p.Title)) > MaxTitle:
			reject(fmt.Sprintf("title is required and at most %d characters", MaxTitle))
			continue
		case p.Finding.Summary == "" || len([]rune(p.Finding.Summary)) > MaxSummary:
			reject(fmt.Sprintf("finding summary is required and at most %d characters", MaxSummary))
			continue
		case len([]rune(p.Finding.Impact)) > MaxImpact:
			reject(fmt.Sprintf("impact is at most %d characters", MaxImpact))
			continue
		case p.Prompt == "" || len(p.Prompt) > MaxPrompt:
			reject(fmt.Sprintf("prompt is required and at most %d KiB", MaxPrompt/1024))
			continue
		case !p.Severity.Valid():
			reject("severity must be critical, high, medium or low")
			continue
		}
		if len(p.Finding.Evidence) > MaxEvidenceLines {
			reject(fmt.Sprintf("at most %d evidence lines", MaxEvidenceLines))
			continue
		}
		tooLong := false
		for i, line := range p.Finding.Evidence {
			p.Finding.Evidence[i] = strings.TrimSpace(line)
			if len([]rune(line)) > MaxEvidenceLine {
				tooLong = true
			}
		}
		if tooLong {
			reject(fmt.Sprintf("evidence lines are at most %d characters", MaxEvidenceLine))
			continue
		}
		if p.ProfileID == "" && strings.TrimSpace(p.Repository) == "" && byProfile[sourceProfile] != "" {
			p.Repository = byProfile[sourceProfile]
		}
		if p.ProfileID != "" {
			repo, ok := byProfile[p.ProfileID]
			if !ok {
				reject("profile is not a Redline profile")
				continue
			}
			if p.Repository != "" && cleanRepo(p.Repository) != repo {
				reject("repository must match the selected profile")
				continue
			}
			if p.Repository == "" {
				p.Repository = repo
			}
		}
		if p.Repository != "" {
			p.Repository = cleanRepo(p.Repository)
			if !repos[p.Repository] {
				reject("repository has no Redline profile")
				continue
			}
		}
		if p.Repository == "" && p.ProfileID == "" {
			reject("repository or profile is required")
			continue
		}
		p.Kind = truncate(strings.TrimSpace(p.Kind), 20)
		p.Size = truncate(strings.TrimSpace(p.Size), 20)
		p.ReportURL = doc.ReportURL
		seen[p.Key] = true
		out.Accepted = append(out.Accepted, p)
	}
	return out, nil
}

func truncate(value string, limit int) string {
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}
