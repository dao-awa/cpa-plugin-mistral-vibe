package mistral

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// DescribeQuota returns the quota provider descriptor for Mistral Vibe.
func DescribeQuota() pluginapi.QuotaDescribeResponse {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{Provider},
		DisplayName:        "Mistral Vibe",
		SupportsReset:      false,
	}
}

// billingPool mirrors one pool of Mistral's /billing/budget response.
// Pointer fields distinguish "absent" from zero.
type billingPool struct {
	InitialBudget   *float64 `json:"initial_budget"`
	UsagePercentage *float64 `json:"usage_percentage"`
	Currency        string   `json:"currency"`
	ResetAt         string   `json:"reset_at"`
	PaygEnabled     *bool    `json:"payg_enabled"`
}

type billingBudget struct {
	VibeBudget *billingPool `json:"vibe_budget"`
	APIBudget  *billingPool `json:"api_budget"`
}

type billingSubscription struct {
	PlanName        string `json:"plan_name"`
	VibePaygEnabled *bool  `json:"vibe_payg_enabled"`
}

// FetchQuota reads the two Mistral billing endpoints the official Vibe CLI
// uses (GET {base}/billing/subscription and GET {base}/billing/budget) and
// normalizes them into the CLIProxyAPI quota shape. A failing
// /billing/budget (403/404 is normal for keys without the budget
// permission) degrades to plan-only; a failing /billing/subscription
// degrades to pools-only. When both fail, the error is returned truthfully.
func FetchQuota(ctx context.Context, auth StoredAuth, config Config, client *http.Client) (pluginapi.QuotaFetchResponse, error) {
	key := auth.Credential()
	if key == "" {
		return pluginapi.QuotaFetchResponse{}, fmt.Errorf("missing Mistral Vibe credential")
	}
	ctx, cancel := ControlCallTimeout(ctx)
	defer cancel()

	subRaw, subErr := fetchBillingJSON(ctx, key, config.BaseURL+"/billing/subscription", config.UserAgent, client)
	budgetRaw, budgetErr := fetchBillingJSON(ctx, key, config.BaseURL+"/billing/budget", config.UserAgent, client)
	if subErr != nil && budgetErr != nil {
		return pluginapi.QuotaFetchResponse{}, fmt.Errorf("quota fetch failed (subscription: %v; budget: %v)", subErr, budgetErr)
	}

	response := pluginapi.QuotaFetchResponse{}
	if subErr == nil {
		var subscription billingSubscription
		if err := json.Unmarshal(subRaw, &subscription); err == nil && strings.TrimSpace(subscription.PlanName) != "" {
			response.Subscription = &pluginapi.QuotaSubscription{Plan: strings.TrimSpace(subscription.PlanName)}
		}
	}

	pools := []struct {
		key  string
		name string
		pool *billingPool
	}{
		{key: "vibe_budget", name: "Monthly Vibe", pool: nil},
		{key: "api_budget", name: "Platform API credits", pool: nil},
	}
	if budgetErr == nil {
		var budget billingBudget
		if err := json.Unmarshal(budgetRaw, &budget); err == nil {
			pools[0].pool = budget.VibeBudget
			pools[1].pool = budget.APIBudget
		}
	}

	group := pluginapi.QuotaGroup{DisplayName: "Mistral Vibe Billing"}
	for _, entry := range pools {
		if entry.pool == nil {
			continue
		}
		if bucket, ok := quotaBucket(entry.name, entry.pool); ok {
			group.Buckets = append(group.Buckets, bucket)
		}
		response.Summary = append(response.Summary, quotaMetrics(entry.key, entry.name, entry.pool)...)
	}
	if len(group.Buckets) > 0 {
		response.Groups = []pluginapi.QuotaGroup{group}
	}
	return response, nil
}

// quotaBucket turns a billing pool into a normalized quota bucket. Pools
// without a usable usage_percentage are skipped, mirroring billing.mjs.
func quotaBucket(name string, pool *billingPool) (pluginapi.QuotaBucket, bool) {
	if pool == nil || pool.UsagePercentage == nil {
		return pluginapi.QuotaBucket{}, false
	}
	usage := *pool.UsagePercentage
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	remaining := (100 - usage) / 100
	description := fmt.Sprintf("%s: %.1f%% used", name, usage)
	if pool.InitialBudget != nil && *pool.InitialBudget > 0 {
		currency := strings.TrimSpace(pool.Currency)
		if currency == "" {
			currency = "USD"
		}
		used := *pool.InitialBudget * usage / 100
		description = fmt.Sprintf("%s: %.2f of %.2f %s used", name, used, *pool.InitialBudget, currency)
	}
	if pool.PaygEnabled != nil && *pool.PaygEnabled {
		description += " (PAYG overage enabled)"
	}
	bucket := pluginapi.QuotaBucket{Window: "monthly", RemainingFraction: remaining, Description: description}
	if reset := strings.TrimSpace(pool.ResetAt); reset != "" {
		bucket.ResetTime = reset
	}
	return bucket, true
}

// quotaMetrics builds bounded summary metrics for one billing pool.
func quotaMetrics(key, name string, pool *billingPool) []pluginapi.QuotaMetric {
	metrics := make([]pluginapi.QuotaMetric, 0, 3)
	if pool.UsagePercentage == nil {
		return metrics
	}
	usage := *pool.UsagePercentage
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	remaining := (100 - usage) / 100
	metrics = append(metrics, pluginapi.QuotaMetric{
		Key: key + "_remaining", Label: name + " remaining", Value: remaining * 100, Unit: "%",
	})
	if pool.InitialBudget != nil && *pool.InitialBudget > 0 {
		currency := strings.TrimSpace(pool.Currency)
		if currency == "" {
			currency = "USD"
		}
		used := *pool.InitialBudget * usage / 100
		metrics = append(metrics,
			pluginapi.QuotaMetric{Key: key + "_used", Label: name + " used", Value: used, Format: "currency", Currency: currency},
			pluginapi.QuotaMetric{Key: key + "_budget", Label: name + " budget", Value: *pool.InitialBudget, Format: "currency", Currency: currency},
		)
	}
	return metrics
}

// fetchBillingJSON performs one GET against a Mistral billing endpoint with
// the same header hygiene the official CLI uses.
func fetchBillingJSON(ctx context.Context, key, url, userAgent string, client *http.Client) (json.RawMessage, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header = SanitizeHeaders(nil, HeaderOptions{Key: key, UserAgent: userAgent})
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", response.StatusCode, truncateBillingDetail(body))
	}
	return json.RawMessage(body), nil
}

func truncateBillingDetail(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}
