package memory

import (
	"testing"

	"or3-intern/internal/db"
)

func TestVectorFallbackRespectsRebuiltProfile(t *testing.T) {
	d := openRetrieveTestDB(t)
	ctx := t.Context()
	query := []float32{1, 0}
	_, err := d.InsertMemoryNoteTyped(ctx, "s", db.TypedNoteInput{
		Text: "old deployment notes", Embedding: PackFloat32(query), EmbedFingerprint: "model-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RebuildMemoryVecIndexWithProfile(ctx, 2, "model-b"); err != nil {
		t.Fatal(err)
	}

	r := NewRetriever(d)
	r.EmbedFingerprint = "model-b"
	got, err := r.Retrieve(ctx, "s", "unrelated", query, 5, 5, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("incompatible vector reappeared after rebuild: %+v", got)
	}
	got, err = r.Retrieve(ctx, "s", "deployment", query, 5, 5, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Source != "fts" {
		t.Errorf("wanted keyword recall only, got %+v", got)
	}
}
