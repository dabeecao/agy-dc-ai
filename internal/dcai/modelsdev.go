package dcai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"agy-dc-ai/internal/config"
)

// ModelsDevURL is the fixed public capability catalog endpoint.
const ModelsDevURL = "https://models.dev/api.json"

const modelsDevTTL = 6 * time.Hour

// ModelsDevModalities lists input and output modalities declared by models.dev.
type ModelsDevModalities struct {
	Input  []string `json:"input,omitempty"`
	Output []string `json:"output,omitempty"`
}

// ModelsDevLimit lists token context and output limits from models.dev.
type ModelsDevLimit struct {
	Context int `json:"context,omitempty"`
	Input   int `json:"input,omitempty"`
	Output  int `json:"output,omitempty"`
}

// ModelsDevRecord is a single normalized model entry from models.dev.
type ModelsDevRecord struct {
	ID         string               `json:"id"`
	Provider   string               `json:"provider"`
	Name       string               `json:"name,omitempty"`
	Reasoning  *bool                `json:"reasoning,omitempty"`
	Modalities *ModelsDevModalities `json:"modalities,omitempty"`
	Limit      *ModelsDevLimit      `json:"limit,omitempty"`
}

type modelsDevRawProvider struct {
	Models map[string]ModelsDevRecord `json:"models"`
}

// ModelsDevIndex indexes models.dev entries by exact and normalized model ID.
type ModelsDevIndex struct {
	Exact      map[string][]*ModelsDevRecord
	Normalized map[string][]*ModelsDevRecord
}

var preferredModelsDevProviders = map[string]bool{
	"openai":     true,
	"anthropic":  true,
	"google":     true,
	"deepseek":   true,
	"xai":        true,
	"zhipuai":    true,
	"alibaba":    true,
	"moonshotai": true,
	"minimax":    true,
	"mistral":    true,
}

var (
	reNormSep      = regexp.MustCompile(`[._]`)
	reNormStrip    = regexp.MustCompile(`[^a-z0-9-]`)
	reNormCollapse = regexp.MustCompile(`-+`)
)

// NormalizeCatalogID normalizes a model ID so dotted gateway spellings match
// hyphenated models.dev IDs (e.g. deepseek-v4.1-flash -> deepseek-v4-1-flash),
// and namespaced IDs match their bare tail.
func NormalizeCatalogID(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	s = reNormSep.ReplaceAllString(s, "-")
	s = reNormStrip.ReplaceAllString(s, "")
	s = reNormCollapse.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// IndexModelsDev builds an exact and normalized lookup index from a raw catalog.
func IndexModelsDev(raw map[string]modelsDevRawProvider) *ModelsDevIndex {
	idx := &ModelsDevIndex{
		Exact:      make(map[string][]*ModelsDevRecord),
		Normalized: make(map[string][]*ModelsDevRecord),
	}
	for providerID, prov := range raw {
		for modelID, rec := range prov.Models {
			copyRec := rec
			if copyRec.ID == "" {
				copyRec.ID = modelID
			}
			copyRec.Provider = providerID
			ptr := &copyRec
			idx.Exact[modelID] = append(idx.Exact[modelID], ptr)
			if norm := NormalizeCatalogID(modelID); norm != "" {
				idx.Normalized[norm] = append(idx.Normalized[norm], ptr)
			}
		}
	}
	return idx
}

// Lookup finds the most informative models.dev record for a gateway model ID.
func (idx *ModelsDevIndex) Lookup(id string) *ModelsDevRecord {
	if idx == nil {
		return nil
	}
	if exact := idx.Exact[id]; len(exact) > 0 {
		return pickBestModelsDevRecord(exact)
	}
	if norm := NormalizeCatalogID(id); norm != "" {
		if list := idx.Normalized[norm]; len(list) > 0 {
			return pickBestModelsDevRecord(list)
		}
	}
	return nil
}

func pickBestModelsDevRecord(candidates []*ModelsDevRecord) *ModelsDevRecord {
	var best *ModelsDevRecord
	bestScore := -1
	for _, c := range candidates {
		if c == nil {
			continue
		}
		score := 0
		if c.Modalities != nil && len(c.Modalities.Input) > 0 {
			score += 4
		}
		if c.Limit != nil && c.Limit.Context > 0 {
			score += 2
		}
		if c.Limit != nil && c.Limit.Output > 0 {
			score += 1
		}
		if c.Reasoning != nil {
			score += 1
		}
		if preferredModelsDevProviders[strings.ToLower(c.Provider)] {
			score += 1
		}
		if score > bestScore {
			bestScore = score
			best = c
		}
	}
	return best
}

type modelsDevCacheEntry struct {
	index     *ModelsDevIndex
	etag      string
	fetchedAt time.Time
}

var (
	modelsDevMu    sync.Mutex
	modelsDevCache = map[string]*modelsDevCacheEntry{}
)

// ResetModelsDevCacheForTest clears the in-memory models.dev cache.
func ResetModelsDevCacheForTest() {
	modelsDevMu.Lock()
	defer modelsDevMu.Unlock()
	modelsDevCache = map[string]*modelsDevCacheEntry{}
}

// FetchModelsDev fetches and caches the public models.dev catalog (6h TTL + ETag).
func FetchModelsDev(ctx context.Context, client *http.Client) (*ModelsDevIndex, error) {
	return FetchModelsDevFromURL(ctx, client, ModelsDevURL, false)
}

// FetchModelsDevFromURL fetches a models.dev-formatted catalog from rawURL.
func FetchModelsDevFromURL(ctx context.Context, client *http.Client, rawURL string, allowPrivate bool) (*ModelsDevIndex, error) {
	if err := config.ValidateUpstreamURL(rawURL, allowPrivate); err != nil {
		return nil, err
	}

	modelsDevMu.Lock()
	cached := modelsDevCache[rawURL]
	if cached != nil && time.Since(cached.fetchedAt) < modelsDevTTL {
		idx := cached.index
		modelsDevMu.Unlock()
		return idx, nil
	}
	var etag string
	if cached != nil {
		etag = cached.etag
	}
	modelsDevMu.Unlock()

	if client == nil {
		client = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many redirects")
				}
				return config.ValidateUpstreamURL(req.URL.String(), allowPrivate)
			},
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := client.Do(req)
	if err != nil {
		if cached != nil {
			return cached.index, nil
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cached != nil {
		modelsDevMu.Lock()
		cached.fetchedAt = time.Now()
		idx := cached.index
		modelsDevMu.Unlock()
		return idx, nil
	}

	if resp.StatusCode >= 400 {
		if cached != nil {
			return cached.index, nil
		}
		return nil, fmt.Errorf("models.dev returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		if cached != nil {
			return cached.index, nil
		}
		return nil, err
	}

	var parsed map[string]modelsDevRawProvider
	if err := json.Unmarshal(body, &parsed); err != nil {
		if cached != nil {
			return cached.index, nil
		}
		return nil, fmt.Errorf("models.dev invalid JSON: %w", err)
	}
	if !isUsableModelsDevCatalog(parsed) {
		if cached != nil {
			return cached.index, nil
		}
		return nil, errors.New("models.dev returned an empty or unusable catalog")
	}

	idx := IndexModelsDev(parsed)
	modelsDevMu.Lock()
	modelsDevCache[rawURL] = &modelsDevCacheEntry{
		index:     idx,
		etag:      resp.Header.Get("ETag"),
		fetchedAt: time.Now(),
	}
	modelsDevMu.Unlock()
	return idx, nil
}

func isUsableModelsDevCatalog(raw map[string]modelsDevRawProvider) bool {
	for _, prov := range raw {
		if len(prov.Models) > 0 {
			return true
		}
	}
	return false
}
