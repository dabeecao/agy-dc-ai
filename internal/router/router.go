package router

import (
	"errors"
	"fmt"
	"strings"

	"agy-dc-ai/internal/config"
)

type ResolvedTarget struct {
	Provider       config.ProviderConfig
	Model          config.ModelConfig
	Ref            string // "provider/model"
	Reason         string // "direct" or "orchestrator-placeholder"
	EffortOverride string
}

var (
	// ErrNoModels means DC AI has no enabled models (no key yet or all disabled).
	ErrNoModels = errors.New("no enabled DC AI models; add your API key and enable models in DC AI Studio")
	// ErrUnknownModel means the requested model is not an enabled DC AI model.
	ErrUnknownModel = errors.New("model is not an enabled DC AI model")
)

// Resolve maps the model Antigravity asked for to exactly that DC AI model.
// There is no implicit rerouting: an unknown or disabled model is an error,
// never silently replaced by another model.
func Resolve(cfg config.Config, requestedModel string) (ResolvedTarget, error) {
	reqClean := cleanRequestedModel(requestedModel, cfg.Antigravity.ModelPrefix)
	catalog := buildCatalog(cfg)
	if len(catalog) == 0 {
		return ResolvedTarget{}, ErrNoModels
	}
	if t, ok := lookupTarget(catalog, reqClean); ok {
		t.Reason = "direct"
		return t, nil
	}
	// Antigravity's tier-gated "Orchestrator" picker row is injected into the
	// catalog when unlockOrchestrator is on; it maps to the first enabled
	// orchestrator-role model (planner/executor pins override this).
	if cfg.Antigravity.UnlockOrchestrator && isOrchestratorPlaceholder(reqClean) {
		for _, p := range cfg.Providers {
			if !p.Enabled {
				continue
			}
			for _, m := range p.Models {
				if !m.Enabled || !m.AllowsRole("orchestrator") {
					continue
				}
				if t, ok := lookupTarget(catalog, p.ID+"/"+m.ID); ok {
					t.Reason = "orchestrator-placeholder"
					if m.Reasoning {
						t.EffortOverride = "high"
					}
					return t, nil
				}
			}
		}
	}
	return ResolvedTarget{}, fmt.Errorf("%w: %q (enable it in DC AI Studio → Models, then restart Antigravity if it is still listed)", ErrUnknownModel, requestedModel)
}

func buildCatalog(cfg config.Config) map[string]ResolvedTarget {
	out := make(map[string]ResolvedTarget)
	for _, p := range cfg.Providers {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			ref := p.ID + "/" + m.ID
			t := ResolvedTarget{
				Provider: p,
				Model:    m,
				Ref:      ref,
			}
			out[strings.ToLower(ref)] = t
			out[strings.ToLower(m.ID)] = t
			if m.Alias != "" {
				out[strings.ToLower(m.Alias)] = t
			}
		}
	}
	return out
}

func lookupTarget(catalog map[string]ResolvedTarget, key string) (ResolvedTarget, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return ResolvedTarget{}, false
	}
	t, ok := catalog[k]
	return t, ok
}

func cleanRequestedModel(raw, prefix string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "models/")
	if prefix != "" {
		s = strings.TrimPrefix(s, prefix)
	}
	s = strings.TrimPrefix(s, config.DefaultModelPrefix)
	return strings.TrimSpace(s)
}

// isOrchestratorPlaceholder reports whether req is Antigravity's special
// Orchestrator/coordinator mode selector rather than a real model.
func isOrchestratorPlaceholder(req string) bool {
	l := strings.ToLower(strings.TrimSpace(req))
	return l == "gemini-pro-coordinator" || l == "gemini-pro-orchestrator" ||
		strings.HasPrefix(l, "gemini-pro-orchestrator-")
}
