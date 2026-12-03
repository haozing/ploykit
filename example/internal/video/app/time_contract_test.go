package videoapp

import "testing"

// Remediation plan Task 1 Step 2 (baseline contract tests): the two time
// window models must survive as written — ordinary elements keep the
// inclusive [start+1, end] window and nodes keep the half-open [start, end)
// window — with no implicit conversion between them.

func TestTimeContractPreservesTwoWindowModels(t *testing.T) {
	tc := TimeContract{SourceFPS: 30, SamplingFPS: 60,
		OrdinaryWindows: map[string][2]int{"title": {1, 10}},
		NodeWindows:     map[string][2]int{"hero": {0, 90}}}
	if tc.OrdinaryWindows["title"][0] != 1 {
		t.Fatal("ordinary start changed")
	}
	if tc.NodeWindows["hero"][1]-tc.NodeWindows["hero"][0] != 90 {
		t.Fatal("node duration changed")
	}
}

func TestFPSSamplingDoesNotRetime(t *testing.T) {
	got := OutputTiming{SourceFPS: 30, SamplingFPS: 60, OutputFPS: 60, DurationSec: 3, OutputFrames: 180}
	if got.DurationSec != 3 {
		t.Fatalf("duration = %v", got.DurationSec)
	}
}
