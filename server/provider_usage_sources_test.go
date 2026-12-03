package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProviderUsageSources(t *testing.T) {
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	fixtures := map[string]string{
		"https://opencode.ai/inference/go/v1/usage":  `{"usage":{"rolling":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-03T10:00:00Z"}}}`,
		"https://opencode.ai/inference/go/v1/models": `{"data":[{"id":"paid","cost":{"input":1}},{"id":"free","cost":{"input":0}}]}`,
		"https://opencode.ai/zen/v1/models":          `{"data":[{"id":"big-pickle","cost":{"input":0}},{"id":"paid","cost":{"input":1}}]}`,
		"https://openrouter.ai/api/v1/key":           `{"data":{"usage":72,"limit":10,"limit_remaining":0,"limit_reset":"daily"}}`,
		"https://api.llmgateway.io/v1/key":           `{"data":{"usage":"75","devPlan":"dev","devPlanDailyCreditsUsed":"5","devPlanDailyLimit":"5","devPlanDayResetsAt":"2026-12-04T00:00:00Z"}}`,
	}
	get := func(_ context.Context, endpoint, _ string, target any) error {
		body, ok := fixtures[endpoint]
		if !ok {
			return fmt.Errorf("unexpected endpoint %s", endpoint)
		}
		return json.Unmarshal([]byte(body), target)
	}
	goUsage, err := fetchOpenCodeGoUsage(t.Context(), get, "fixture", at)
	require.NoError(t, err)
	zen, err := fetchOpenCodeZenModels(t.Context(), get, "", at)
	require.NoError(t, err)
	router, err := fetchOpenRouterUsage(t.Context(), get, "fixture", at)
	require.NoError(t, err)
	gateway, err := fetchLLMGatewayUsage(t.Context(), get, "fixture", at)
	require.NoError(t, err)

	goUsage.hostAccount, zen.hostAccount, router.hostAccount, gateway.hostAccount = "default", "public", "configured", "default"
	report := hostUsageSnapshot(&AllProvidersReport{Providers: []ProviderUsage{goUsage, zen, router, gateway}}, at)
	require.Len(t, report.Providers, 4)
	require.Equal(t, []string{"paid"}, report.Providers[0].Windows[0].Models)
	require.Equal(t, 1.0, report.Providers[0].Windows[0].GetUtilization())
	require.Empty(t, report.Providers[1].Windows)
	require.Contains(t, zen.Detail, "1 free")
	require.Equal(t, "configured", report.Providers[2].AccountKey)
	require.Equal(t, 10.0, report.Providers[2].Windows[0].GetUsed())
	require.Equal(t, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), report.Providers[3].Windows[0].ResetsAt.AsTime())
	require.Empty(t, hostUsageSnapshot(&AllProvidersReport{Providers: []ProviderUsage{goUsage}}, at.Add(hostUsageLifetime)).Providers)
}
