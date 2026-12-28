package memorysvc

import (
	"path/filepath"
	"strings"
	"testing"

	"or3-intern/internal/db"
	"or3-intern/internal/memory"
)

func TestAddNotePreservesMultibyteTextThroughCharacterLimit(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "notes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	svc := &Service{DB: database}
	text := strings.Repeat("山", memory.MaxNoteTextLen)
	note, err := svc.AddNote(t.Context(), AddNoteRequest{SessionKey: "s", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := database.SQL.QueryRow("SELECT text FROM memory_notes WHERE id=?", note.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != text {
		t.Errorf("stored %d bytes, want all %d", len(stored), len(text))
	}
	if _, err := svc.AddNote(t.Context(), AddNoteRequest{SessionKey: "s", Text: text + "山"}); err == nil {
		t.Error("expected overlong note to be rejected")
	}
}
