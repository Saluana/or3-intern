package memory

import "testing"

func TestParseConsolidationOutputBracesInStrings(t *testing.T) {
	for _, raw := range []string{
		`{"summary":"Remove the extra } from the template","facts":["Go project"]}`,
		`Result: {"summary":"Insert a \"{\" here","facts":["Go project"]} done`,
	} {
		got, err := parseConsolidationOutput(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if len(got.Facts) != 1 || got.Facts[0] != "Go project" {
			t.Fatalf("lost facts following summary: %+v", got)
		}
	}
}
