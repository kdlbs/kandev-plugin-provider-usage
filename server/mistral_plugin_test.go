package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kdlbs/kandev/pluginsdk"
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

func TestHandleWebhook_ProvidersIncludesMistral(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers":   "codex",
		"mistral_vibe_enabled": "on",
		"augment_api_token":    "tok",
		"augment_email":        "a@b.com",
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
	p := newTestPlugin(t, map[string]any{"mistral_vibe_enabled": "on"}, nil, func(context.Context, string, ...string) ([]byte, error) {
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

func TestProviderList_LeavesMistralToCodexbar(t *testing.T) {
	for _, vibe := range []string{"off", "on"} {
		p := newTestPlugin(t, codexbarConfig(map[string]any{
			"codexbar_providers": "mistral,codex,augment", "mistral_vibe_enabled": vibe,
		}), nil, perProviderRunner(nil))
		require.Equal(t, []string{"mistral", "codex"}, p.providerList(context.Background()))
	}
}

func TestHandleWebhook_MistralFailureDoesNotBlockOthers(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers":   "codex",
		"mistral_vibe_enabled": "on",
		"augment_api_token":    "tok",
		"augment_email":        "a@b.com",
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

// --- opt-in and login states ----------------------------------------------------

func TestMistralVibeOffNeverReadsTheLogin(t *testing.T) {
	// Naming mistral for CodexBar is not an opt-in to the Vibe login.
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "mistral,codex"}), nil, perProviderRunner(nil))
	p.mistralResolve = func() mistralCredential {
		t.Error("the Vibe login must not be read while the setting is off")
		return mistralCredential{}
	}
	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(p.providersJSON(context.Background(), true), &report))
}

func TestHandleWebhook_MistralVibeOnShowsLoginStates(t *testing.T) {
	for state, kind := range map[mistralCredState]string{mistralCredSetup: "not_configured", mistralCredUnavailable: "provider_unavailable"} {
		p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex", "mistral_vibe_enabled": "on"}), nil, perProviderRunner(nil))
		p.mistralResolve = stateMistralResolver(state)
		var report AllProvidersReport
		require.NoError(t, json.Unmarshal(p.providersJSON(context.Background(), true), &report))
		un := findUnavailable(&report, "mistral")
		require.NotNil(t, un, state)
		require.Equal(t, kind, un.Kind)
	}
}

func TestMergeMistralKeepsOneEntry(t *testing.T) {
	codexbar := ProviderUsage{Provider: "mistral", Source: "web"}
	vibe := ProviderUsage{Provider: "mistral", Source: "billing"}
	failure := ProviderError{Provider: "mistral", Kind: "not_configured"}
	for _, tt := range []struct {
		name                string
		report, vibe        AllProvidersReport
		source              string
		failures, providers int
	}{
		{"both read", AllProvidersReport{Providers: []ProviderUsage{codexbar}}, AllProvidersReport{Providers: []ProviderUsage{vibe}}, "billing", 0, 1},
		{"only Vibe reads", AllProvidersReport{Unavailable: []ProviderError{failure}}, AllProvidersReport{Providers: []ProviderUsage{vibe}}, "billing", 0, 1},
		{"only CodexBar reads", AllProvidersReport{Providers: []ProviderUsage{codexbar}}, AllProvidersReport{Unavailable: []ProviderError{failure}}, "web", 0, 1},
		{"neither reads", AllProvidersReport{Unavailable: []ProviderError{failure}}, AllProvidersReport{Unavailable: []ProviderError{failure}}, "", 1, 0},
		{"Vibe off", AllProvidersReport{Providers: []ProviderUsage{codexbar}}, AllProvidersReport{}, "web", 0, 1},
	} {
		mergeMistral(&tt.report, tt.vibe)
		require.Len(t, tt.report.Providers, tt.providers, tt.name)
		require.Len(t, tt.report.Unavailable, tt.failures, tt.name)
		if tt.providers > 0 {
			require.Equal(t, tt.source, tt.report.Providers[0].Source, tt.name)
		}
	}
}

func TestHandleWebhook_MistralExpiredLoginShowsReauth(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex", "mistral_vibe_enabled": "on"}), nil, perProviderRunner(nil))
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

func TestMistralSessionResolvesOnlyWhenMistralIsRead(t *testing.T) {
	sessions := []pluginsdk.Session{{ID: "s", TaskID: "t", AgentRegistryID: "mistral-vibe-acp"}}
	for name, tc := range map[string]struct {
		cfg  map[string]any
		want string
	}{
		"not read":         {map[string]any{}, ""},
		"Vibe login":       {map[string]any{"mistral_vibe_enabled": "on"}, "mistral"},
		"CodexBar list":    {map[string]any{"codexbar_providers": "claude,mistral"}, "mistral"},
		"CodexBar all":     {map[string]any{"codexbar_providers": "all"}, "mistral"},
		"extra provider":   {map[string]any{"codexbar_providers": "claude", "codexbar_extra_providers": "mistral"}, "mistral"},
		"extra all":        {map[string]any{"codexbar_extra_providers": "all"}, "mistral"},
		"paused in a list": {map[string]any{"codexbar_providers": "mistral", "disabled_providers": "mistral"}, ""},
		"paused as extra":  {map[string]any{"codexbar_extra_providers": "mistral", "disabled_providers": "mistral"}, ""},
	} {
		p := newTestPlugin(t, tc.cfg, sessions, nil)
		require.Equal(t, tc.want, p.resolveProvider(context.Background(), "t", "s"), name)
	}
}
