package memorysvc

import (
	"path/filepath"
	"testing"

	"or3-intern/internal/config"
	"or3-intern/internal/db"
)

func TestLinkedSessionMemoryUsesSharedScope(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "linked.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := t.Context()
	for _, session := range []string{"chat:a", "chat:b"} {
		if err := database.LinkSession(ctx, session, "project", nil); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(config.Default(), database, nil, "")
	if _, err := svc.AddNote(ctx, AddNoteRequest{SessionKey: "chat:a", Text: "alpine checklist"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPinned(ctx, SetPinnedRequest{SessionKey: "chat:a", Key: "color", Content: "blue"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		session string
		global  bool
		want    int
	}{
		{"chat:b", false, 1},
		{"project", false, 1},
		{"chat:c", false, 0},
		{"chat:a", true, 0},
	} {
		got, err := svc.Search(ctx, SearchRequest{SessionKey: tc.session, GlobalOnly: tc.global, Query: "alpine"})
		if err != nil || len(got.Hits) != tc.want {
			t.Errorf("%+v search=%+v err=%v", tc, got, err)
		}
		pins, err := svc.GetPinned(ctx, tc.session, "color", tc.global)
		if err != nil || len(pins) != tc.want {
			t.Errorf("%+v pins=%+v err=%v", tc, pins, err)
		}
	}
}
