package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
)

// billingTTL keeps the Studio's frequent polling from hammering DC AI.
const billingTTL = 60 * time.Second

type billingCache struct {
	mu      sync.Mutex
	key     string
	info    *dcai.BillingInfo
	err     string
	fetched time.Time
}

// handleDCAIBilling returns DC AI quota/billing (subscription + usage),
// cached for billingTTL. `?force=1` (or POST {"force":true}) bypasses the cache.
func (s *Server) handleDCAIBilling(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || strings.EqualFold(r.URL.Query().Get("force"), "true") || r.Method == http.MethodPost
	cfg := s.store.Get()
	var prov *config.ProviderConfig
	for i := range cfg.Providers {
		if cfg.Providers[i].ID == config.DefaultProviderID {
			prov = &cfg.Providers[i]
			break
		}
	}
	if prov == nil || prov.APIKey.IsEmpty() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "hasKey": false, "error": "no DC AI API key configured"})
		return
	}
	// Hash the full key: masked keys can collide (same first/last 4 chars).
	sum := sha256.Sum256([]byte(prov.BaseURL + "|" + prov.APIKey.Expose()))
	cacheKey := hex.EncodeToString(sum[:])

	s.billing.mu.Lock()
	if !force && s.billing.key == cacheKey && time.Since(s.billing.fetched) < billingTTL {
		info, errMsg := s.billing.info, s.billing.err
		s.billing.mu.Unlock()
		writeBilling(w, info, errMsg, true)
		return
	}
	s.billing.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	info, err := dcai.FetchBilling(ctx, s.noRedirectClient(), prov.BaseURL, prov.APIKey.Expose())
	errMsg := ""
	if err != nil {
		errMsg = redactProviderSecrets(err.Error(), *prov)
	}
	s.billing.mu.Lock()
	s.billing.key, s.billing.fetched, s.billing.info, s.billing.err = cacheKey, time.Now(), info, errMsg
	s.billing.mu.Unlock()
	writeBilling(w, info, errMsg, false)
}

func writeBilling(w http.ResponseWriter, info *dcai.BillingInfo, errMsg string, cached bool) {
	if info == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "hasKey": true, "error": errMsg, "cached": cached})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hasKey": true, "billing": info, "cached": cached})
}
