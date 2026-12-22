package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// readyMistralResolver returns a resolver seam that resolves a ready env
// credential, so appendMistral proceeds to the billing call.
func readyMistralResolver() func() mistralCredential {
	return func() mistralCredential {
		return mistralCredential{state: mistralCredReady, kind: mistralCredEnv, token: mistralTestToken}
	}
}

func stateMistralResolver(state mistralCredState) func() mistralCredential {
	return func() mistralCredential { return mistralCredential{state: state} }
}

func stateMistralResolverVibeDetected(state mistralCredState, detected bool) func() mistralCredential {
	return func() mistralCredential { return mistralCredential{state: state, vibeDetected: detected} }
}

func mistralBillingGetter(status int) jsonGetter {
	return fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {status, mistralBudgetSample},
	})
}

func findProvider(report *AllProvidersReport, id string) *ProviderUsage {
	for i := range report.Providers {
		if report.Providers[i].Provider == id {
			return &report.Providers[i]
		}
	}
	return nil
}

func findUnavailable(report *AllProvidersReport, id string) *ProviderError {
	for i := range report.Unavailable {
		if report.Unavailable[i].Provider == id {
			return &report.Unavailable[i]
		}
	}
	return nil
}

// --- RED 1: Mistral appears beside Augment in both collection paths -----------

func TestHandleWebhook_ProvidersIncludesMistral(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers": "codex",
		"augment_api_token":  "tok",
		"augment_email":      "a@b.com",
	})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))
	p.now = midMonth
	p.httpPost = fakePoster(nil, map[string]postResp{
		"/cost-analytics":            {200, augCostSample},
		"/get-user-budget-overrides": {200, `{"overrides":[]}`},
	})
	p.mistralResolve = readyMistralResolver()
	p.httpGet = mistralBillingGetter(200)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))

	aug := findProvider(&report, "augment")
	require.NotNil(t, aug, "augment still appears")
	m := findProvider(&report, "mistral")
	require.NotNil(t, m, "mistral appears beside augment in the normal path")
	require.Equal(t, "vibe-pro", m.Plan)
	require.Len(t, m.Windows, 2)
	require.Equal(t, "Vibe Code", m.Windows[0].Label)
	require.False(t, m.Windows[0].Scoped)
	require.Equal(t, "API", m.Windows[1].Label)
	require.True(t, m.Windows[1].Scoped, "API budget stays a separate scoped window")
}

func TestHandleWebhook_DegradedPathIncludesMistral(t *testing.T) {
	// No codexbar_command and no PATH lookup: the resolve fails cleanly and
	// the report is degraded, but independent API readings must still appear.
	p := newTestPlugin(t, map[string]any{}, nil, func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("no codexbar in tests")
	})
	p.now = midMonth
	p.mistralResolve = readyMistralResolver()
	p.httpGet = mistralBillingGetter(200)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.False(t, report.Codexbar.Installed, "test setup must produce a degraded report")
	m := findProvider(&report, "mistral")
	require.NotNil(t, m, "mistral appears in the degraded path too")
	require.Len(t, m.Windows, 2)
}

// --- RED 1b: Mistral never reaches the codexbar provider list ------------------

func TestProviderList_ExcludesMistral(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{
		"codexbar_providers": "mistral,codex,augment",
	}), nil, perProviderRunner(nil))
	providers := p.providerList(context.Background())
	require.Equal(t, []string{"codex"}, providers,
		"mistral and augment are independent-API providers, never codexbar targets")
}

// --- RED 5: a Mistral failure does not block other providers -------------------

func TestHandleWebhook_MistralFailureDoesNotBlockOthers(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers": "codex",
		"augment_api_token":  "tok",
		"augment_email":      "a@b.com",
	})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))
	p.now = midMonth
	p.httpPost = fakePoster(nil, map[string]postResp{
		"/cost-analytics":            {200, augCostSample},
		"/get-user-budget-overrides": {200, `{"overrides":[]}`},
	})
	p.mistralResolve = readyMistralResolver()
	p.httpGet = mistralBillingGetter(500)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.NotNil(t, findProvider(&report, "augment"), "augment still polled")
	require.NotNil(t, findProvider(&report, "codex"), "codexbar providers still polled")
	un := findUnavailable(&report, "mistral")
	require.NotNil(t, un, "mistral failure is an explicit unavailable entry")
	require.Equal(t, "provider_unavailable", un.Kind)
	require.Nil(t, findProvider(&report, "mistral"), "a failed read is never a measured zero")
}

// --- login states ---------------------------------------------------------------

func TestHandleWebhook_MistralNoLoginSilentUnlessEnabled(t *testing.T) {
	// No Vibe login anywhere and the operator never mentioned mistral: the
	// reading stays silent rather than nagging every plugin user.
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = stateMistralResolver(mistralCredSetup)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Nil(t, findProvider(&report, "mistral"))
	require.Nil(t, findUnavailable(&report, "mistral"))

	// Operator explicitly enabled mistral: the setup state becomes visible.
	p2 := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "mistral,codex"}), nil, perProviderRunner(nil))
	p2.mistralResolve = stateMistralResolver(mistralCredSetup)
	resp2, err := p2.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report2 AllProvidersReport
	require.NoError(t, json.Unmarshal(resp2.Body, &report2))
	un := findUnavailable(&report2, "mistral")
	require.NotNil(t, un, "explicitly enabled mistral shows its setup state")
	require.Equal(t, "not_configured", un.Kind)
}

func TestHandleWebhook_MistralExpiredLoginShowsReauth(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = stateMistralResolver(mistralCredReauth)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	un := findUnavailable(&report, "mistral")
	require.NotNil(t, un, "an expired login is an explicit state, not silence")
	require.Equal(t, "not_configured", un.Kind)
	require.Contains(t, un.Message, "re-login")
	require.NotContains(t, un.Message, mistralTestToken)
}

// --- RED 3: agent-tool projection keeps the windows separate --------------------

func TestMistralProjection_ScopedAPIWindowStaysOutOfPeak(t *testing.T) {
	usage := ProviderUsage{
		Provider: "mistral",
		Source:   "billing",
		Plan:     "vibe-pro",
		Windows: []UtilizationWindow{
			{Label: "Vibe Code", UtilizationPct: 37.5},
			{Label: "API", UtilizationPct: 100, Scoped: true},
		},
	}
	usage.FetchedAt = midMonth()
	report := &AllProvidersReport{
		Providers: []ProviderUsage{usage},
		Codexbar:  InstallStatus{Installed: true},
	}
	content := providerUsageProjection(report, midMonth(), midMonth(), "ws-1")
	providers, ok := content["providers"].([]any)
	require.True(t, ok)
	require.Len(t, providers, 1)
	record := providers[0].(map[string]any)
	require.Equal(t, "mistral", record["provider_id"])
	require.Equal(t, "available", record["availability_state"],
		"an exhausted scoped window must not exhaust the provider peak")
	windows := record["windows"].([]any)
	require.Len(t, windows, 2)
	vibe := windows[0].(map[string]any)
	api := windows[1].(map[string]any)
	require.Equal(t, "Vibe Code", vibe["window_name"])
	require.Equal(t, false, vibe["scoped"])
	require.Equal(t, "API", api["window_name"])
	require.Equal(t, true, api["scoped"])
	warnings, _ := record["warnings"].([]any)
	require.Contains(t, warnings, "A scoped usage window is exhausted.")
}

func TestHandleWebhook_MistralUnavailableSilentWithoutOptInOrVibe(t *testing.T) {
	// Keyring store unconsultable, operator never enabled mistral, and no
	// Vibe presence on the host: the reading stays silent instead of nagging
	// every plugin user.
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = stateMistralResolverVibeDetected(mistralCredUnavailable, false)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Nil(t, findProvider(&report, "mistral"))
	require.Nil(t, findUnavailable(&report, "mistral"))
}

func TestHandleWebhook_MistralUnavailableShownWhenVibeDetected(t *testing.T) {
	// The host visibly runs Vibe, so a credential store failure is
	// actionable and stays visible without an explicit opt-in.
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = stateMistralResolverVibeDetected(mistralCredUnavailable, true)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	un := findUnavailable(&report, "mistral")
	require.NotNil(t, un, "a Vibe host shows its credential store failure")
	require.Equal(t, "provider_unavailable", un.Kind)
}

func TestHandleWebhook_MistralUnavailableShownWhenEnabled(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "mistral,codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = stateMistralResolverVibeDetected(mistralCredUnavailable, false)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	un := findUnavailable(&report, "mistral")
	require.NotNil(t, un, "an explicitly enabled mistral shows its unavailable state")
	require.Equal(t, "provider_unavailable", un.Kind)
}
