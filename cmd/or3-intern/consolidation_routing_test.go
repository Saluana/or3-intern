package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"or3-intern/internal/config"
	"or3-intern/internal/db"
	"or3-intern/internal/memory"
	"or3-intern/internal/providers"
)

func TestConsolidationRoutesEmbeddingsToEmbeddingProvider(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/summary/chat/completions":
			io.WriteString(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"type":"function","function":{"name":"record_consolidated_memory","arguments":"{\"summary\":\"Project notes\",\"facts\":[\"Uses SQLite\"]}"}}]}}]}`)
		case "/vectors/embeddings":
			var req providers.EmbeddingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "vector-model" || req.Dimensions != 2 {
				t.Errorf("unexpected embedding request: %+v err=%v", req, err)
			}
			calls.Add(1)
			io.WriteString(w, `{"data":[{"embedding":[1,0]}]}`)
		default:
			t.Errorf("unexpected provider route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.ConsolidationEnabled = true
	cfg.Providers = config.ProviderProfiles{
		"summary": {APIBase: server.URL + "/summary"},
		"vectors": {APIBase: server.URL + "/vectors"},
	}
	cfg.ModelRouting = config.ModelRoutingConfig{
		Summarization: config.ModelRoleConfig{Primary: config.ModelRef{Provider: "summary", Model: "summary-model"}},
		Embeddings:    config.ModelRoleConfig{Primary: config.ModelRef{Provider: "vectors", Model: "vector-model"}, EmbedDimensions: 2},
	}
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.AppendMessage(t.Context(), "s", "user", "Uses SQLite", nil); err != nil {
		t.Fatal(err)
	}
	c, _ := startMemoryConsolidation(t.Context(), cfg, d, nil)
	if _, err := c.RunOnce(t.Context(), "s", 1, memory.RunMode{ArchiveAll: true}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("got %d requests to embedding role, want summary and fact", calls.Load())
	}
}
