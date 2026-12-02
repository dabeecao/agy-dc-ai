package dcai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestModelsDevFetchETagAndNormalizeLookup(t *testing.T) {
	ResetModelsDevCacheForTest()
	defer ResetModelsDevCacheForTest()

	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"cat-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"cat-v1"`)
		_, _ = w.Write([]byte(`{
			"deepseek": {
				"models": {
					"deepseek-v4-1-flash": {
						"id": "deepseek-v4-1-flash",
						"name": "DeepSeek V4.1 Flash",
						"reasoning": true,
						"modalities": {"input": ["text"], "output": ["text"]},
						"limit": {"context": 1000000, "output": 384000}
					}
				}
			},
			"google": {
				"models": {
					"imagen-4": {
						"id": "imagen-4",
						"name": "Imagen 4",
						"modalities": {"input": ["text"], "output": ["image"]}
					}
				}
			}
		}`))
	}))
	defer ts.Close()

	idx, err := FetchModelsDevFromURL(context.Background(), nil, ts.URL, true)
	if err != nil {
		t.Fatalf("FetchModelsDevFromURL: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", hits.Load())
	}

	// Second call within TTL must hit in-memory cache.
	_, err = FetchModelsDevFromURL(context.Background(), nil, ts.URL, true)
	if err != nil || hits.Load() != 1 {
		t.Fatalf("expected cached hit without HTTP call, hits=%d err=%v", hits.Load(), err)
	}

	// Dotted ID matches hyphenated models.dev ID.
	rec := idx.Lookup("deepseek-v4.1-flash")
	if rec == nil || rec.Name != "DeepSeek V4.1 Flash" || rec.Limit == nil || rec.Limit.Output != 384000 {
		t.Fatalf("unexpected lookup result: %+v", rec)
	}

	cfg := ToModelConfigWithCatalog(ModelItem{ID: "deepseek-v4.1-flash"}, rec)
	if cfg.SupportsMedia("image") {
		t.Fatalf("deepseek-v4.1-flash should be text-only via models.dev")
	}
	if !cfg.Reasoning || cfg.MaxTokens != 384000 {
		t.Fatalf("unexpected config enrichment: %+v", cfg)
	}

	// Non-text output modality flags image generation models.
	imgRec := idx.Lookup("imagen-4")
	if !IsImageModel(ModelItem{ID: "custom-gen"}, imgRec) {
		t.Fatalf("expected image-only output modality to be flagged as non-chat")
	}
}

func TestModelsDevRejectsEmptyCatalog(t *testing.T) {
	ResetModelsDevCacheForTest()
	defer ResetModelsDevCacheForTest()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"empty":{"models":{}}}`))
	}))
	defer ts.Close()

	if _, err := FetchModelsDevFromURL(context.Background(), nil, ts.URL, true); err == nil {
		t.Fatal("expected error for empty models.dev catalog")
	}
}
