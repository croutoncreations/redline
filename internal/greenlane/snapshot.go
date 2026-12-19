package greenlane

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// Details and receipt text are base64 in the digest's wire format, avoiding
// differences between Go and JavaScript JSON string escaping.
type CheckEvidence struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Head       string `json:"head"`
	AppID      int64  `json:"app"`
	Details    string `json:"details"`
	Text       string `json:"text"`
}

func NewCheckEvidence(id int64, name, status, conclusion, head string, app int64, details, text string) CheckEvidence {
	return CheckEvidence{id, name, status, conclusion, head, app, snapshotText(details), snapshotText(text)}
}

func CheckSnapshot(evidence []CheckEvidence) string {
	rows := append([]CheckEvidence{}, evidence...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return snapshotDigest(rows)
}

// ReviewSnapshot hashes only GitHub-owned review/thread state. The publisher
// repeats this collection immediately before publishing, including changes
// which do not bump the PR's updated_at timestamp.
func ReviewSnapshot(pr PRInfo) string {
	type review struct {
		ID     int64  `json:"id"`
		User   string `json:"user"`
		State  string `json:"state"`
		Commit string `json:"commit"`
		Body   string `json:"body"`
	}
	type thread struct {
		ID       string `json:"id"`
		Resolved bool   `json:"resolved"`
		Outdated bool   `json:"outdated"`
	}
	state := struct {
		Automated []AutomatedReviewComment `json:"automated"`
		Threads   []thread                 `json:"threads"`
		Reviews   []review                 `json:"reviews"`
	}{Threads: []thread{}, Reviews: []review{}, Automated: []AutomatedReviewComment{}}
	for _, c := range pr.AutomatedReviews {
		if TrustedAutomatedSummary(c) {
			c.Body = snapshotText(c.Body)
			state.Automated = append(state.Automated, c)
		}
	}
	sort.Slice(state.Automated, func(i, j int) bool { return state.Automated[i].ID < state.Automated[j].ID })
	for _, r := range pr.Reviews {
		state.Reviews = append(state.Reviews, review{r.ID, r.User, r.State, r.CommitID, snapshotText(r.Body)})
	}
	for _, r := range pr.ReviewThreads {
		state.Threads = append(state.Threads, thread{r.ID, r.Resolved, r.Outdated})
	}
	sort.Slice(state.Reviews, func(i, j int) bool { return state.Reviews[i].ID < state.Reviews[j].ID })
	sort.Slice(state.Threads, func(i, j int) bool { return state.Threads[i].ID < state.Threads[j].ID })
	return snapshotDigest(state)
}

func snapshotText(value string) string {
	return base64.StdEncoding.EncodeToString([]byte(value))
}

func snapshotDigest(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
