package server

import (
	"context"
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
	cacheKey := prov.BaseURL + "|" + prov.APIKey.Masked()

	s.billing.mu.Lock()
	defer s.billing.mu.Unlock()
	if !force && s.billing.key == cacheKey && time.Since(s.billing.fetched) < billingTTL {
		writeBilling(w, s.billing.info, s.billing.err, true)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	info, err := dcai.FetchBilling(ctx, s.noRedirectClient(), prov.BaseURL, prov.APIKey.Expose())
	s.billing.key = cacheKey
	s.billing.fetched = time.Now()
	s.billing.info = info
	s.billing.err = ""
	if err != nil {
		s.billing.err = redactProviderSecrets(err.Error(), *prov)
	}
	writeBilling(w, s.billing.info, s.billing.err, false)
}

func writeBilling(w http.ResponseWriter, info *dcai.BillingInfo, errMsg string, cached bool) {
	if info == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "hasKey": true, "error": errMsg, "cached": cached})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hasKey": true, "billing": info, "cached": cached})
}
