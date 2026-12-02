package dcai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agy-dc-ai/internal/config"
)

// Quota / billing integration with the DC AI gateway, mirroring the endpoint
// contract used by dc-ai-copilot (dabeecao/dsh-dc-ai-api lib/catalog.js):
//   - subscription: /v1/dashboard/billing/subscription → /dashboard/...
//   - usage:        /v1/usage → /usage → /v1/dashboard/billing/usage → /dashboard/...
//
// Every numeric value is optional: a missing value stays nil (rendered as "—")
// rather than a fabricated zero, because a wrong quota is worse than none.

// BillingWindow is the current rate-limit / spend window.
type BillingWindow struct {
	LimitUSD       *float64 `json:"limitUsd,omitempty"`
	UsedUSD        *float64 `json:"usedUsd,omitempty"`
	RemainingUSD   *float64 `json:"remainingUsd,omitempty"`
	TotalRequests  *float64 `json:"totalRequests,omitempty"`
	Tokens         *float64 `json:"tokens,omitempty"`
	ResetsAt       string   `json:"resetsAt,omitempty"`
	ResetInSeconds *float64 `json:"resetInSeconds,omitempty"`
}

// BillingCostWindow is one historical window's spend.
type BillingCostWindow struct {
	ID       string   `json:"id,omitempty"`
	StartsAt string   `json:"startsAt,omitempty"`
	EndsAt   string   `json:"endsAt,omitempty"`
	Requests *float64 `json:"requests,omitempty"`
	Tokens   *float64 `json:"tokens,omitempty"`
	CostUSD  *float64 `json:"costUsd,omitempty"`
}

// BillingInfo is the normalized quota/billing snapshot shown in DC AI Studio.
type BillingInfo struct {
	AccountName           string              `json:"accountName,omitempty"`
	Plan                  string              `json:"plan,omitempty"`
	QuotaPeriod           string              `json:"quotaPeriod,omitempty"`
	HardLimitUSD          *float64            `json:"hardLimitUsd,omitempty"`
	SoftLimitUSD          *float64            `json:"softLimitUsd,omitempty"`
	RemainingSpendableUSD *float64            `json:"remainingSpendableUsd,omitempty"`
	DailyLimitUSD         *float64            `json:"dailyLimitUsd,omitempty"`
	DailyUsedUSD          *float64            `json:"dailyUsedUsd,omitempty"`
	DailyRemainingUSD     *float64            `json:"dailyRemainingUsd,omitempty"`
	DailyResetsAt         string              `json:"dailyResetsAt,omitempty"`
	DailyUsedTokens       *float64            `json:"dailyUsedTokens,omitempty"`
	Window                BillingWindow       `json:"window"`
	WindowCosts           []BillingCostWindow `json:"windowCosts"`
	FetchedAt             time.Time           `json:"fetchedAt"`
	// Warnings lists endpoints that failed while the other one still succeeded.
	Warnings []string `json:"warnings,omitempty"`
}

var (
	subscriptionPaths = []string{"/v1/dashboard/billing/subscription", "/dashboard/billing/subscription"}
	usagePaths        = []string{"/v1/usage", "/usage", "/v1/dashboard/billing/usage", "/dashboard/billing/usage"}
	reVersionTail     = regexp.MustCompile(`/v?\d+(?:/.*)?$`)
	reBetaTail        = regexp.MustCompile(`/v1beta?$`)
)

// GatewayRoot strips any API version suffix so billing paths attach to the gateway root.
func GatewayRoot(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		trimmed = config.DefaultBaseURL
	}
	// Only look past the host so a numeric host label is never stripped.
	scheme, rest, ok := strings.Cut(trimmed, "://")
	if !ok {
		return trimmed
	}
	host, path, _ := strings.Cut(rest, "/")
	if path == "" {
		return trimmed
	}
	p := reBetaTail.ReplaceAllString(reVersionTail.ReplaceAllString("/"+path, ""), "")
	return scheme + "://" + host + p
}

// FetchBilling queries subscription and usage concurrently. It only fails when
// both endpoints are unavailable; a single failure is reported in Warnings.
func FetchBilling(ctx context.Context, client *http.Client, baseURL, apiKey string) (*BillingInfo, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("no DC AI API key configured")
	}
	if client == nil {
		client = http.DefaultClient
	}
	root := GatewayRoot(baseURL)
	type result struct {
		raw map[string]any
		err error
	}
	subCh := make(chan result, 1)
	useCh := make(chan result, 1)
	go func() {
		r, err := tryPaths(ctx, client, root, subscriptionPaths, apiKey, "billing subscription")
		subCh <- result{r, err}
	}()
	go func() {
		r, err := tryPaths(ctx, client, root, usagePaths, apiKey, "usage")
		useCh <- result{r, err}
	}()
	sub, use := <-subCh, <-useCh
	if sub.err != nil && use.err != nil {
		return nil, fmt.Errorf("DC AI quota unavailable: %v; %v", sub.err, use.err)
	}
	info := ParseBilling(sub.raw, use.raw)
	for _, r := range []result{sub, use} {
		if r.err != nil {
			info.Warnings = append(info.Warnings, r.err.Error())
		}
	}
	return info, nil
}

func tryPaths(ctx context.Context, client *http.Client, root string, paths []string, apiKey, label string) (map[string]any, error) {
	var lastErr error
	for _, p := range paths {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, root+p, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("%s: %w", label, err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			lastErr = fmt.Errorf("%s returned HTTP 404", label)
			continue
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("%s returned HTTP %d", label, resp.StatusCode)
		}
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("%s did not return a JSON object", label)
		}
		return out, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s is unavailable", label)
	}
	return nil, lastErr
}

func numVal(v any) *float64 {
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case json.Number:
		p, err := t.Float64()
		if err != nil {
			return nil
		}
		f = p
	case string:
		p, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return nil
		}
		f = p
	default:
		return nil
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

func strVal(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func objVal(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func firstNum(vals ...*float64) *float64 {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func cents(v any) *float64 {
	n := numVal(v)
	if n == nil {
		return nil
	}
	d := *n / 100
	return &d
}

// ParseBilling normalizes raw gateway payloads (either may be nil).
func ParseBilling(sub, usage map[string]any) *BillingInfo {
	subWin := objVal(sub["window_limit"])
	useWin := objVal(usage["window_usage"])

	dailyUsed := firstNum(numVal(sub["used_today_usd"]), numVal(usage["used_today_usd"]))
	dailyLimit := firstNum(numVal(sub["daily_limit_usd"]), numVal(usage["daily_limit_usd"]))
	dailyRemaining := numVal(sub["remaining_today_usd"])
	if dailyRemaining == nil && dailyUsed != nil && dailyLimit != nil {
		r := math.Max(0, *dailyLimit-*dailyUsed)
		dailyRemaining = &r
	}

	return &BillingInfo{
		AccountName:           strVal(sub["account_name"]),
		Plan:                  strVal(objVal(sub["plan"])["title"]),
		QuotaPeriod:           strVal(sub["quota_period"]),
		HardLimitUSD:          numVal(sub["hard_limit_usd"]),
		SoftLimitUSD:          numVal(sub["soft_limit_usd"]),
		RemainingSpendableUSD: firstNum(numVal(sub["remaining_spendable_usd"]), numVal(usage["remaining_spendable_usd"])),
		DailyLimitUSD:         dailyLimit,
		DailyUsedUSD:          dailyUsed,
		DailyRemainingUSD:     dailyRemaining,
		DailyResetsAt:         firstStr(strVal(sub["daily_resets_at"]), strVal(usage["daily_resets_at"])),
		DailyUsedTokens:       numVal(usage["used_today_tokens"]),
		Window: BillingWindow{
			// Usage's live counter wins for spend; subscription wins for limits/counters.
			UsedUSD:        firstNum(numVal(useWin["used_usd"]), numVal(subWin["used_usd"]), cents(usage["total_usage"])),
			LimitUSD:       firstNum(numVal(subWin["limit_usd"]), numVal(useWin["limit_usd"]), numVal(sub["hard_limit_usd"])),
			RemainingUSD:   firstNum(numVal(subWin["remaining_usd"]), numVal(useWin["remaining_usd"]), numVal(sub["remaining_spendable_usd"])),
			TotalRequests:  firstNum(numVal(subWin["total_requests"]), numVal(useWin["total_requests"])),
			Tokens:         firstNum(numVal(subWin["tokens"]), numVal(useWin["tokens"])),
			ResetsAt:       firstStr(strVal(subWin["resets_at"]), strVal(useWin["resets_at"])),
			ResetInSeconds: firstNum(numVal(subWin["reset_in_seconds"]), numVal(useWin["reset_in_seconds"])),
		},
		WindowCosts: parseWindowCosts(usage["window_costs"]),
		FetchedAt:   time.Now().UTC(),
	}
}

func parseWindowCosts(v any) []BillingCostWindow {
	arr, _ := v.([]any)
	out := make([]BillingCostWindow, 0, len(arr))
	for _, raw := range arr {
		item := objVal(raw)
		if item == nil {
			continue
		}
		out = append(out, BillingCostWindow{
			ID:       strVal(item["window_id"]),
			StartsAt: strVal(item["starts_at"]),
			EndsAt:   strVal(item["ends_at"]),
			Requests: numVal(item["requests"]),
			Tokens:   numVal(item["tokens"]),
			// The gateway's `cost` field is in cents.
			CostUSD: firstNum(numVal(item["cost_usd"]), cents(item["cost"])),
		})
	}
	return out
}
