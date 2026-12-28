package heartbeat

import "testing"

func TestActiveInstructionsAroundComments(t *testing.T) {
	for _, tc := range []struct {
		text   string
		active bool
	}{
		{"<!-- note --> review open issues", true},
		{"<!-- old task\n--> - check build status", true},
		{"<!-- a --> <!-- b --> # Heading", false},
		{"# Backlog <!-- paused\n- do not run\n-->", false},
		{"<!-- a --> <!-- paused\n- do not run\n-->", false},
	} {
		if got := HasActiveInstructions(tc.text); got != tc.active {
			t.Errorf("HasActiveInstructions(%q) = %v, want %v", tc.text, got, tc.active)
		}
	}
}
