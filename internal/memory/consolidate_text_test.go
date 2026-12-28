package memory

import (
	"strings"
	"testing"
	"unicode/utf8"

	"or3-intern/internal/db"
)

func TestConsolidationCharacterLimitsPreserveUnicode(t *testing.T) {
	text := strings.Repeat("山", 200)
	msgs := []db.ConsolidationMessage{{ID: 1, Role: "user", Content: text}, {ID: 2, Role: "assistant", Content: text}}
	transcript, id := buildConsolidationTranscript(msgs, 1000)
	if id != 2 || strings.Count(transcript, "山") != 400 {
		t.Errorf("both messages fit, cursor stopped at %d", id)
	}
	if got := sanitizeItems([]string{text}); len(got) != 1 || got[0] != text {
		t.Error("short fact was truncated")
	}
	msgs[0].Content = strings.Repeat("山", 2000)
	transcript, id = buildConsolidationTranscript(msgs, 1001)
	if id != 1 || !utf8.ValidString(transcript) || utf8.RuneCountInString(transcript) != 1001 || !strings.HasSuffix(transcript, "…") {
		t.Errorf("invalid bounded transcript: id=%d chars=%d valid=%t", id, utf8.RuneCountInString(transcript), utf8.ValidString(transcript))
	}
}
