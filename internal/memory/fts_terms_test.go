package memory

import (
	"database/sql"
	"testing"
)

func TestRetrievalQuotesPunctuatedTermsIndividually(t *testing.T) {
	ctx := t.Context()
	d := openRetrieveTestDB(t)
	const text = "deploy using the shared config.yaml file"
	if _, err := d.InsertMemoryNote(ctx, "s", text, nil, sql.NullInt64{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := UpsertDoc(ctx, d, "s", "readme.md", "markdown", "Guide", "", text, nil, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	const query = "deploy config.yaml?"
	docs, err := (&DocRetriever{DB: d}).RetrieveDocs(ctx, "s", query, 5)
	if err != nil || len(docs) != 1 {
		t.Errorf("document matches=%v, err=%v", docs, err)
	}
	notes, err := NewRetriever(d).Retrieve(ctx, "s", query, nil, 0, 5, 5)
	if err != nil || len(notes) != 1 {
		t.Errorf("note matches=%v, err=%v", notes, err)
	}
}
