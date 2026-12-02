package dcai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fp(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestGatewayRoot(t *testing.T) {
	for in, want := range map[string]string{
		"https://dc-ai.dabeecao.org/v1":           "https://dc-ai.dabeecao.org",
		"https://dc-ai.dabeecao.org/v1/":          "https://dc-ai.dabeecao.org",
		"https://dc-ai.dabeecao.org":              "https://dc-ai.dabeecao.org",
		"https://example.com/proxy/v1":            "https://example.com/proxy",
		"https://example.com/api/v1beta":          "https://example.com/api",
		"https://example.com/v1/chat/completions": "https://example.com",
	} {
		if got := GatewayRoot(in); got != want {
			t.Fatalf("GatewayRoot(%q) = %q, want %q", in, got, want)
		}
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestParseBillingPrecedenceAndNoFabrication(t *testing.T) {
	sub := decode(t, `{"account_name":"acme","plan":{"title":"Pro"},"quota_period":"weekly","hard_limit_usd":100,"soft_limit_usd":80,
		"remaining_spendable_usd":42.5,"window_limit":{"limit_usd":10,"used_usd":2.5,"remaining_usd":7.5,"total_requests":12,"tokens":3400,"resets_at":"2026-11-23T00:00:00Z"}}`)
	usage := decode(t, `{"window_usage":{"used_usd":3,"total_requests":15},"used_today_usd":1.25,"daily_limit_usd":5,"used_today_tokens":900,
		"window_costs":[{"window_id":"w1","requests":4,"tokens":500,"cost":150},{"window_id":"w2","requests":6,"tokens":900,"cost":275}]}`)
	b := ParseBilling(sub, usage)
	if b.AccountName != "acme" || b.Plan != "Pro" || fp(b.HardLimitUSD) != 100.0 || fp(b.RemainingSpendableUSD) != 42.5 {
		t.Fatalf("account fields: %+v", b)
	}
	if fp(b.Window.UsedUSD) != 3.0 || fp(b.Window.LimitUSD) != 10.0 || fp(b.Window.RemainingUSD) != 7.5 || fp(b.Window.TotalRequests) != 12.0 {
		t.Fatalf("window precedence: %+v", b.Window)
	}
	if fp(b.DailyUsedUSD) != 1.25 || fp(b.DailyRemainingUSD) != 3.75 || fp(b.DailyUsedTokens) != 900.0 {
		t.Fatalf("daily: %+v", b)
	}
	if len(b.WindowCosts) != 2 || fp(b.WindowCosts[0].CostUSD) != 1.5 || fp(b.WindowCosts[1].CostUSD) != 2.75 {
		t.Fatalf("window costs: %+v", b.WindowCosts)
	}

	empty := ParseBilling(nil, nil)
	if empty.Window.UsedUSD != nil || empty.Window.LimitUSD != nil || empty.RemainingSpendableUSD != nil || empty.DailyRemainingUSD != nil || len(empty.WindowCosts) != 0 {
		t.Fatalf("missing values must stay nil: %+v", empty)
	}
	if got := ParseBilling(nil, decode(t, `{"total_usage":425}`)); fp(got.Window.UsedUSD) != 4.25 {
		t.Fatalf("total_usage cents: %v", fp(got.Window.UsedUSD))
	}
}

func TestFetchBillingFallsBackAcrossPathsAndToleratesOneFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/dashboard/billing/subscription":
			_, _ = w.Write([]byte(`{"remaining_spendable_usd":"9.5"}`))
		case "/v1/usage":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b, err := FetchBilling(context.Background(), srv.Client(), srv.URL+"/v1", "sk-1")
	if err != nil {
		t.Fatal(err)
	}
	if fp(b.RemainingSpendableUSD) != 9.5 || len(b.Warnings) != 1 {
		t.Fatalf("unexpected billing: %+v", b)
	}
	if _, err := FetchBilling(context.Background(), srv.Client(), srv.URL+"/v1", "bad"); err == nil {
		t.Fatal("expected error when both endpoints fail")
	}
}
