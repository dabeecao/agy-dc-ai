package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"agy-dc-ai/internal/config"
	"agy-dc-ai/internal/dcai"
	"agy-dc-ai/internal/router"
	"agy-dc-ai/internal/telemetry"
	"agy-dc-ai/internal/updater"
)

// Version is the agy-dc-ai release reported by the admin API.
var Version = "dev"

type Server struct {
	store          *config.Store
	guard          *router.Guard
	telemetry      *telemetry.Store
	cloudCode      *cloudCodeClient
	httpClient     *http.Client
	startedAt      time.Time
	mux            *http.ServeMux
	billing        billingCache
	update         updateCache
	updateCheck    func(ctx context.Context) (updater.CheckResult, error)
	modelsDevFetch func(ctx context.Context) (*dcai.ModelsDevIndex, error)
}

func New(store *config.Store, tel *telemetry.Store) *Server {
	cfg := store.Get()
	headerTimeout := time.Duration(cfg.Server.UpstreamTimeout) * time.Second
	if headerTimeout <= 0 {
		headerTimeout = 120 * time.Second
	}
	s := &Server{
		store:     store,
		guard:     router.NewGuard(cfg.Guardrails),
		telemetry: tel,
		cloudCode: newCloudCodeClient(),
		startedAt: time.Now().UTC(),
		mux:       http.NewServeMux(),
	}
	s.httpClient = &http.Client{
		// Timeout=0 so long streaming responses are never killed mid-stream;
		// ResponseHeaderTimeout guards stalled upstreams before first byte.
		Timeout: 0,
		Transport: &http.Transport{
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: headerTimeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			if req.URL == nil {
				return errors.New("redirect missing target URL")
			}
			allowLAN := s.store.Get().Server.AllowInsecureLAN
			if err := config.ValidateUpstreamURL(req.URL.String(), allowLAN); err != nil {
				return fmt.Errorf("blocked unsafe redirect target %q: %w", req.URL.Host, err)
			}
			if len(via) > 0 && via[0].URL != nil {
				// Prevent remote upstreams from pivoting via redirect into loopback/private hosts
				if !isLoopbackHostname(via[0].URL.Hostname()) && (isLoopbackHostname(req.URL.Hostname()) || isPrivateOrLocalHostname(req.URL.Hostname())) {
					return fmt.Errorf("blocked cross-boundary redirect to local address %q", req.URL.Hostname())
				}
				if !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
					req.Header.Del("Authorization")
					req.Header.Del("x-api-key")
					req.Header.Del("Cookie")
					for k := range req.Header {
						lk := strings.ToLower(k)
						if strings.Contains(lk, "key") || strings.Contains(lk, "token") || strings.Contains(lk, "auth") || strings.Contains(lk, "secret") {
							req.Header.Del(k)
						}
					}
				}
			}
			return nil
		},
	}

	s.modelsDevFetch = func(ctx context.Context) (*dcai.ModelsDevIndex, error) {
		return dcai.FetchModelsDev(ctx, s.modelsDevClient())
	}
	s.updateCheck = func(ctx context.Context) (updater.CheckResult, error) {
		res, _, err := updater.Check(ctx, updater.Options{
			CurrentVersion: Version,
		})
		return res, err
	}

	store.OnChange(func(next config.Config) {
		s.guard.UpdateConfig(next.Guardrails)
	})

	s.registerRoutes()
	return s
}

func (s *Server) modelsDevClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			if req.URL == nil {
				return errors.New("redirect missing target URL")
			}
			return config.ValidateUpstreamURL(req.URL.String(), false)
		},
	}
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) ListenAddr() string {
	cfg := s.store.Get()
	host := cfg.Server.Host
	if host == "" {
		host = config.DefaultListenHost
	}
	port := cfg.Server.Port
	if port == 0 {
		port = config.DefaultListenPort
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func (s *Server) registerRoutes() {
	// Health check
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"uptimeSec": int64(time.Since(s.startedAt).Seconds()),
		})
	})

	// Admin REST API (Host + Origin + Sec-Fetch-Site + method-protected)
	s.mux.HandleFunc("/api/v1/overview", s.protectAdminAPI(requireMethod(http.MethodGet, s.handleOverview)))
	s.mux.HandleFunc("/api/v1/config", s.protectAdminAPI(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.handleGetConfig(w, r)
		case http.MethodPut, http.MethodPost:
			s.handleUpdateConfig(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	}))
	s.mux.HandleFunc("/api/v1/config/reload", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleReloadConfig)))
	s.mux.HandleFunc("/api/v1/providers/test", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleTestProvider)))
	s.mux.HandleFunc("/api/v1/providers/test-tools", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleTestTools)))
	s.mux.HandleFunc("/api/v1/providers/models", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleDiscoverModels)))
	s.mux.HandleFunc("/api/v1/dcai/billing", s.protectAdminAPI(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodPost:
			s.handleDCAIBilling(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	}))
	s.mux.HandleFunc("/api/v1/dcai/refresh", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleDCAIRefresh)))
	s.mux.HandleFunc("/api/v1/update", s.protectAdminAPI(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodPost:
			s.handleCheckUpdate(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	}))
	s.mux.HandleFunc("/api/v1/antigravity/sync", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleAntigravitySync)))
	s.mux.HandleFunc("/api/v1/events", s.protectAdminAPI(requireMethod(http.MethodGet, s.handleLiveEvents)))
	s.mux.HandleFunc("/api/v1/metrics/reset", s.protectAdminAPI(requireMethod(http.MethodPost, s.handleResetMetrics)))

	// Gemini wire proxy endpoints
	s.mux.HandleFunc("/v1beta/", s.handleGeminiProxy)
	s.mux.HandleFunc("/v1/", s.handleGeminiProxy)
	s.mux.HandleFunc("/models", s.handleGeminiProxy)
	s.mux.HandleFunc("/models/", s.handleGeminiProxy)

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if isCloudCodePath(r.URL.Path) {
			s.handleCloudCode(w, r)
			return
		}
		if isAICodePath(r.URL.Path) {
			s.handleAICode(w, r)
			return
		}
		if r.URL.Path == "/" {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"service": "agy-dc-ai",
				"ui":      "Use the DC AI Studio plugin inside Antigravity (or CLI agy-dc-ai)",
				"version": Version,
				"health":  "/healthz",
			})
			return
		}
		http.NotFound(w, r)
	})
}

func requireMethod(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		next(w, r)
	}
}

func isLoopbackHostname(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isPrivateOrLocalHostname(hostname string) bool {
	ip := net.ParseIP(strings.TrimSpace(hostname))
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
