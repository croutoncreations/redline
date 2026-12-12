package greenlane

import "testing"

func TestCheckSnapshotWireFormat(t *testing.T) {
	evidence := []CheckEvidence{
		NewCheckEvidence(2, "test", "queued", "", "abc", 8, "", ""),
		NewCheckEvidence(1, "lint", "completed", "success", "abc", 7, "details", "output"),
	}
	const want = "2623e90f865b63e85f864b8691c68f371ccb2f3470a4ed146e3507ef91f26fae"
	if got := CheckSnapshot(evidence); got != want {
		t.Fatalf("check snapshot: got %s want %s", got, want)
	}
}
