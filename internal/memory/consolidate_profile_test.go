package memory

import (
	"testing"

	"or3-intern/internal/db"
)

func TestConsolidatorRebuildsProfileForFactWithoutSummary(t *testing.T) {
	d := openConsolidateTestDB(t)
	ctx := t.Context()
	if err := d.EnsureMemoryVecIndexWithProfile(ctx, 2, "old"); err != nil {
		t.Fatal(err)
	}
	id, err := d.AppendMessage(ctx, "sess", "user", "The project uses SQLite", nil)
	if err != nil {
		t.Fatal(err)
	}
	provider, _ := buildConsolidationProvider(t, `{"summary":"","facts":["The project uses SQLite"]}`, true)
	c := Consolidator{DB: d, Provider: provider, EmbedModel: "embed", EmbedFingerprint: "new"}
	didWork, err := c.RunOnce(ctx, "sess", 40, RunMode{ArchiveAll: true})
	if err != nil || !didWork {
		t.Fatalf("fact-only consolidation: didWork=%t err=%v", didWork, err)
	}
	cursor, _, err := d.GetConsolidationRange(ctx, "sess", 40)
	if err != nil || cursor != id {
		t.Fatalf("cursor=%d want %d err=%v", cursor, id, err)
	}
	rows, err := d.SearchVecScope(ctx, "sess", PackFloat32([]float32{0.1, 0.2}), 5)
	if err != nil || len(rows) != 1 || rows[0].Kind != db.MemoryKindFact {
		t.Fatalf("indexed facts=%+v err=%v", rows, err)
	}
}
