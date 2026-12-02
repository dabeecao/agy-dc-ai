package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"agy-dc-ai/internal/updater"
)

const updateCheckTTL = 30 * time.Minute

type updateCache struct {
	mu        sync.Mutex
	res       *updater.CheckResult
	err       string
	checkedAt time.Time
}

// handleCheckUpdate queries GitHub Releases for a newer agy-dc-ai release,
// caching the result for updateCheckTTL. `?force=1` or POST bypasses the cache.
func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || strings.EqualFold(r.URL.Query().Get("force"), "true") || r.Method == http.MethodPost

	s.update.mu.Lock()
	if !force && !s.update.checkedAt.IsZero() && time.Since(s.update.checkedAt) < updateCheckTTL {
		res, errMsg, checkedAt := s.update.res, s.update.err, s.update.checkedAt
		s.update.mu.Unlock()
		writeUpdateCheck(w, res, errMsg, checkedAt, true)
		return
	}
	s.update.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var resPtr *updater.CheckResult
	var errMsg string
	if s.updateCheck == nil {
		errMsg = "update check unavailable"
	} else {
		res, err := s.updateCheck(ctx)
		if err != nil {
			errMsg = err.Error()
		} else {
			resPtr = &res
		}
	}

	now := time.Now().UTC()
	s.update.mu.Lock()
	s.update.res = resPtr
	s.update.err = errMsg
	s.update.checkedAt = now
	s.update.mu.Unlock()

	writeUpdateCheck(w, resPtr, errMsg, now, false)
}

func writeUpdateCheck(w http.ResponseWriter, res *updater.CheckResult, errMsg string, checkedAt time.Time, cached bool) {
	ts := checkedAt.UTC().Format(time.RFC3339)
	if res == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":             false,
			"cached":         cached,
			"checkedAt":      ts,
			"currentVersion": normalizeVersionString(Version),
			"error":          errMsg,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"cached":          cached,
		"checkedAt":       ts,
		"currentVersion":  res.CurrentVersion,
		"latestVersion":   res.LatestVersion,
		"updateAvailable": res.UpdateAvailable,
		"assetName":       res.AssetName,
		"releaseUrl":      res.ReleaseURL,
		"publishedAt":     res.PublishedAt,
	})
}

func normalizeVersionString(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v
	}
	return "v" + v
}
