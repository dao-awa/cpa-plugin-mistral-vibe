package mistral

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const quotaSubscriptionFixture = `{"plan_name":"Vibe Premium","vibe_payg_enabled":false}`

const quotaBudgetFixture = `{"vibe_budget":{"initial_budget":300,"usage_percentage":41.5,"currency":"USD","reset_at":"2027-01-01T00:00:00Z","payg_enabled":false},"api_budget":{"initial_budget":30,"usage_percentage":100,"currency":"USD","reset_at":"2027-01-01T00:00:00Z","payg_enabled":false}}`

const quotaBudgetPaygFixture = `{"vibe_budget":{"initial_budget":300,"usage_percentage":100,"currency":"USD","reset_at":"2027-01-01T00:00:00Z","payg_enabled":true},"api_budget":{"initial_budget":30,"usage_percentage":10,"currency":"USD","reset_at":"2027-01-01T00:00:00Z","payg_enabled":false}}`

func quotaTestServer(t *testing.T, subscriptionStatus, budgetStatus int, subscription, budget string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/billing/subscription", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer quota-test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		w.WriteHeader(subscriptionStatus)
		_, _ = w.Write([]byte(subscription))
	})
	mux.HandleFunc("/billing/budget", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(budgetStatus)
		_, _ = w.Write([]byte(budget))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func quotaTestAuth() StoredAuth {
	return StoredAuth{Type: Provider, APIKey: "quota-test-key", Label: "Account 1", Plan: "INDIVIDUAL", KeyType: "vibe"}
}

func quotaTestConfig(base string) Config {
	config := DefaultConfig()
	config.BaseURL = base
	return config
}

func TestDescribeQuota(t *testing.T) {
	describe := DescribeQuota()
	if describe.DisplayName != "Mistral Vibe" || describe.SupportsReset {
		t.Fatalf("describe = %+v", describe)
	}
	if len(describe.SupportedProviders) != 1 || describe.SupportedProviders[0] != Provider {
		t.Fatalf("supported providers = %+v", describe.SupportedProviders)
	}
}

func TestFetchQuotaDualPools(t *testing.T) {
	server := quotaTestServer(t, http.StatusOK, http.StatusOK, quotaSubscriptionFixture, quotaBudgetFixture)
	quota, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.Plan != "Vibe Premium" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	if len(quota.Groups) != 1 || len(quota.Groups[0].Buckets) != 2 {
		t.Fatalf("groups = %+v", quota.Groups)
	}
	vibe := quota.Groups[0].Buckets[0]
	if vibe.RemainingFraction < 0.584 || vibe.RemainingFraction > 0.586 {
		t.Fatalf("vibe remaining = %f", vibe.RemainingFraction)
	}
	if vibe.ResetTime != "2027-01-01T00:00:00Z" || vibe.Window != "monthly" {
		t.Fatalf("vibe bucket = %+v", vibe)
	}
	if !strings.Contains(vibe.Description, "124.50 of 300.00 USD used") {
		t.Fatalf("vibe description = %q", vibe.Description)
	}
	api := quota.Groups[0].Buckets[1]
	if api.RemainingFraction != 0 {
		t.Fatalf("api remaining = %f", api.RemainingFraction)
	}
	if len(quota.Summary) != 6 {
		t.Fatalf("summary = %+v", quota.Summary)
	}
	usedFound := false
	for _, metric := range quota.Summary {
		if metric.Key == "vibe_budget_used" && metric.Value > 124.49 && metric.Value < 124.51 && metric.Currency == "USD" {
			usedFound = true
		}
	}
	if !usedFound {
		t.Fatalf("summary metrics = %+v", quota.Summary)
	}
}

func TestFetchQuotaBudgetForbidden(t *testing.T) {
	server := quotaTestServer(t, http.StatusOK, http.StatusForbidden, quotaSubscriptionFixture, `{"detail":"missing permission"}`)
	quota, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription == nil || quota.Subscription.Plan != "Vibe Premium" {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	if len(quota.Groups) != 0 || len(quota.Summary) != 0 {
		t.Fatalf("quota = %+v", quota)
	}
}

func TestFetchQuotaSubscriptionMissing(t *testing.T) {
	server := quotaTestServer(t, http.StatusNotFound, http.StatusOK, `{"detail":"not found"}`, quotaBudgetFixture)
	quota, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if quota.Subscription != nil {
		t.Fatalf("subscription = %+v", quota.Subscription)
	}
	if len(quota.Groups) != 1 || len(quota.Groups[0].Buckets) != 2 {
		t.Fatalf("groups = %+v", quota.Groups)
	}
}

func TestFetchQuotaAllFail(t *testing.T) {
	server := quotaTestServer(t, http.StatusUnauthorized, http.StatusUnauthorized, `{"detail":"bad key"}`, `{"detail":"bad key"}`)
	_, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchQuotaEmptyCredential(t *testing.T) {
	_, err := FetchQuota(context.Background(), StoredAuth{Type: Provider}, quotaTestConfig("https://api.mistral.ai/v1"), http.DefaultClient)
	if err == nil || !strings.Contains(err.Error(), "missing Mistral Vibe credential") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchQuotaSinglePool(t *testing.T) {
	server := quotaTestServer(t, http.StatusOK, http.StatusOK, quotaSubscriptionFixture, `{"vibe_budget":{"initial_budget":300,"usage_percentage":41.5,"currency":"USD","reset_at":"2027-01-01T00:00:00Z","payg_enabled":false}}`)
	quota, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if len(quota.Groups) != 1 || len(quota.Groups[0].Buckets) != 1 {
		t.Fatalf("groups = %+v", quota.Groups)
	}
	if len(quota.Summary) != 3 {
		t.Fatalf("summary = %+v", quota.Summary)
	}
}

func TestFetchQuotaPaygOverage(t *testing.T) {
	server := quotaTestServer(t, http.StatusOK, http.StatusOK, quotaSubscriptionFixture, quotaBudgetPaygFixture)
	quota, err := FetchQuota(context.Background(), quotaTestAuth(), quotaTestConfig(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	vibe := quota.Groups[0].Buckets[0]
	if vibe.RemainingFraction != 0 {
		t.Fatalf("vibe remaining = %f", vibe.RemainingFraction)
	}
	if !strings.Contains(vibe.Description, "PAYG overage enabled") {
		t.Fatalf("vibe description = %q", vibe.Description)
	}
}
