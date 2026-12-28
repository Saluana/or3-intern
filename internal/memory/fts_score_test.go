package memory

import (
	"database/sql"
	"fmt"
	"testing"
)

func TestRareFTSMatchesKeepPositiveScores(t *testing.T) {
	d := openRetrieveTestDB(t)
	ctx := t.Context()
	for i := 0; i < 10; i++ {
		text := fmt.Sprintf("ordinary note %d", i)
		if i == 0 {
			text = "rare zephyr note"
		}
		if _, err := d.InsertMemoryNote(ctx, "s", text, nil, sql.NullInt64{}, ""); err != nil {
			t.Fatal(err)
		}
		if err := UpsertDoc(ctx, d, "s", fmt.Sprintf("doc%d.md", i), "markdown", "page", "", text, nil, "", 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := NewRetriever(d).Retrieve(ctx, "s", "zephyr", nil, 0, 5, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Source != "fts" || notes[0].Score <= 0 {
		t.Errorf("expected a positive keyword-only note match, got %+v", notes)
	}
	docs, err := (&DocRetriever{DB: d}).RetrieveDocs(ctx, "s", "zephyr", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].Score <= 0 {
		t.Errorf("expected a positive document match, got %+v", docs)
	}
}
