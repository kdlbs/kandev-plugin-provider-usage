package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAntigravityWebhookRetainsLastPercentageAcrossPartialPolls(t *testing.T) {
	const partial = `"secondary":{"usedPercent":0}`
	const resetAt = "2026-12-03T08:00:00Z"
	now := time.Date(2026, 12, 3, 7, 0, 0, 0, time.UTC)
	fixtures := map[string][]byte{}
	setUsage := func(accountID, windows string) {
		fixtures["antigravity"] = []byte(fmt.Sprintf(
			`[{"provider":"antigravity","source":"cli","usage":{"identity":{"accountID":%q},%s}}]`, accountID, windows))
	}
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "antigravity"}), nil, providerRunner(nil, fixtures))
	p.now = func() time.Time { return now }
	read := func(query string) ProviderUsage {
		t.Helper()
		resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, query))
		require.NoError(t, err)
		require.Equal(t, int32(200), resp.Status)
		var report AllProvidersReport
		require.NoError(t, json.Unmarshal(resp.Body, &report))
		require.Len(t, report.Providers, 1)
		return report.Providers[0]
	}

	setUsage("account-1", partial)
	require.Nil(t, read("").AntigravityLastReported)

	setUsage("account-1", `"primary":{"usedPercent":40.7},"secondary":{"usedPercent":51.85,"resetsAt":"`+resetAt+`"}`)
	last := read("refresh=1").AntigravityLastReported
	require.NotNil(t, last)
	require.Equal(t, 51.85, last.UtilizationPct)

	setUsage("account-1", partial)
	usage := read("refresh=1")
	require.Equal(t, last, usage.AntigravityLastReported)
	require.Len(t, usage.AntigravityQuotaGroups, 1)
	require.Equal(t, 0.0, usage.AntigravityQuotaGroups[0].Limits[0].UtilizationPct)

	setUsage("account-1", `"primary":{"resetsAt":"`+resetAt+`"},`+partial)
	usage = read("refresh=1")
	require.Equal(t, last, usage.AntigravityLastReported)
	require.True(t, usage.AntigravityQuotaGroups[0].Limits[0].UsageUnknown)
	require.Equal(t, last, read("").AntigravityLastReported)

	now = last.ResetAt
	require.Equal(t, resetAt, now.Format(time.RFC3339))
	require.Nil(t, read("refresh=1").AntigravityLastReported)

	setUsage("account-1", `"primary":{"usedPercent":0},`+partial)
	last = read("refresh=1").AntigravityLastReported
	require.NotNil(t, last)
	require.Zero(t, last.UtilizationPct)
	setUsage("account-1", partial)
	require.Equal(t, last, read("refresh=1").AntigravityLastReported)
	setUsage("account-2", partial)
	require.Nil(t, read("refresh=1").AntigravityLastReported)
}

func TestAntigravityWindowsCachedPercentageExpiresAtReset(t *testing.T) {
	const gemini = `{"id":"model-gemini-3-1-pro","title":"Gemini 3.1 Pro","usage_known":true,
		"window":{"used_percent":52,"reset_description":"2026-12-03T08:00:00Z"}}`
	const partner = `{"id":"model-claude-sonnet-5-5","title":"Claude Sonnet 5.5","usage_known":true,
		"window":{"used_percent":0}}`
	fixtures := map[string][]byte{}
	setWindows := func(windows string) {
		fixtures["antigravity"] = []byte(`[{"provider":"antigravity","usage":{"extra_rate_windows":[` + windows + `]}}]`)
	}
	reset := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	now := reset.Add(-time.Minute)
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "antigravity"}), nil, providerRunner(nil, fixtures))
	p.now = func() time.Time { return now }
	read := func() *antigravityQuotaReading {
		t.Helper()
		report := p.pollOnce(context.Background(), 0)
		require.Len(t, report.Providers, 1)
		return report.Providers[0].AntigravityLastReported
	}

	setWindows(gemini + "," + partner)
	last := read()
	require.NotNil(t, last)
	require.Equal(t, 52.0, last.UtilizationPct)
	require.Equal(t, reset, last.ResetAt)

	setWindows(partner)
	now = reset.Add(-time.Millisecond)
	require.Equal(t, last, read())
	now = reset
	require.Nil(t, read())
}

func TestAntigravityQuotaGroupsUseNamedWindows(t *testing.T) {
	const raw = `[{"provider":"antigravity","usage":{
	  "primary":{"usedPercent":51.85,"windowMinutes":10080},
	  "secondary":{"usedPercent":0,"windowMinutes":300},
	  "extraRateWindows":[
	    {"id":"antigravity-quota-summary-gemini-5h","title":"Gemini 5-hour","usageKnown":true,"window":{"usedPercent":40.7,"windowMinutes":300}},
	    {"id":"antigravity-quota-summary-gemini-weekly","title":"Gemini weekly","usageKnown":true,"window":{"usedPercent":51.85,"windowMinutes":10080,"resetsAt":"2026-12-03T08:00:00Z"}},
	    {"id":"antigravity-quota-summary-3p-5h","title":"Claude/GPT 5-hour","usageKnown":true,"window":{"usedPercent":0,"windowMinutes":300}},
	    {"id":"antigravity-quota-summary-3p-weekly","title":"Claude/GPT weekly","usageKnown":false,"window":{"usedPercent":0,"windowMinutes":10080}},
	    {"id":"antigravity-quota-summary-gemini-4-argon-weekly","title":"Gemini 4 Argon weekly","usageKnown":true,"window":{"usedPercent":51.85,"windowMinutes":10080,"resetsAt":"2026-12-03T08:00:00Z"}}
	  ]}}]`
	var report struct {
		Groups []struct {
			Label  string `json:"label"`
			Limits []struct {
				Label        string
				Used         float64   `json:"utilization_pct"`
				UsageUnknown bool      `json:"usage_unknown"`
				ResetAt      time.Time `json:"reset_at"`
			}
		} `json:"antigravity_quota_groups"`
	}
	entries, err := parseCodexbarUsage([]byte(raw))
	require.NoError(t, err)
	body, err := json.Marshal(entries[0].toProviderUsage(time.Now()))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &report))
	require.Len(t, report.Groups, 3)
	gemini, partner, argon := report.Groups[0], report.Groups[1], report.Groups[2]
	require.Equal(t, "Gemini", gemini.Label)
	require.Equal(t, "Claude + GPT", partner.Label)
	require.Equal(t, "Gemini 4 Argon", argon.Label)
	require.Len(t, gemini.Limits, 2)
	require.Equal(t, "Weekly", gemini.Limits[0].Label)
	require.Equal(t, 51.85, gemini.Limits[0].Used)
	require.Equal(t, time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC), gemini.Limits[0].ResetAt)
	require.Equal(t, "5-hour", gemini.Limits[1].Label)
	require.Equal(t, 40.7, gemini.Limits[1].Used)
	require.Len(t, partner.Limits, 2)
	require.True(t, partner.Limits[0].UsageUnknown)
	require.False(t, partner.Limits[1].UsageUnknown)
	require.Len(t, argon.Limits, 1)
	require.Equal(t, gemini.Limits[0], argon.Limits[0])
}

func TestAntigravityQuotaGroupsCollapseLegacyVariants(t *testing.T) {
	const raw = `[{"provider":"antigravity","usage":{
	  "primary":{"usedPercent":19,"resetsAt":"2026-12-01T00:00:00Z"},
	  "secondary":{"usedPercent":19,"resetsAt":"2026-12-01T00:00:00Z"},
	  "extraRateWindows":[
	    {"id":"gemini-4-argon-high","title":"Gemini 4 Argon (High)","window":{"usedPercent":19}},
	    {"id":"gemini-4-argon-medium","title":"Gemini 4 Argon (Medium)","window":{"usedPercent":19}},
	    {"id":"gemini-4-neon-xhigh","title":"Gemini 4 Neon (XHigh)","window":{"usedPercent":19}},
	    {"id":"claude-opus-5-5","title":"Claude Opus 5.5 (Thinking)","window":{"usedPercent":19}},
	    {"id":"gpt-oss-120b","title":"GPT-OSS 120B (Medium)","window":{"usedPercent":19}}
	  ]}}]`
	var report struct {
		Groups []struct {
			Label  string
			Models []string
			Limits []UtilizationWindow
		} `json:"antigravity_quota_groups"`
	}
	entries, err := parseCodexbarUsage([]byte(raw))
	require.NoError(t, err)
	body, err := json.Marshal(entries[0].toProviderUsage(time.Now()))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &report))
	require.Len(t, report.Groups, 2)
	for _, group := range report.Groups {
		require.Len(t, group.Limits, 1)
		require.Equal(t, "Reported limit", group.Limits[0].Label)
		require.Equal(t, 19.0, group.Limits[0].UtilizationPct)
		require.Nil(t, group.Limits[0].WindowSeconds)
	}
	require.Equal(t, []string{"Gemini 4 Argon", "Gemini 4 Neon"}, report.Groups[0].Models)
	require.Equal(t, []string{"Claude Opus 5.5", "GPT-OSS 120B"}, report.Groups[1].Models)
}

func TestAntigravityQuotaGroupsWindowsLegacy(t *testing.T) {
	partnerReset := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	geminiReset := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		usage string
		want  []*antigravityQuotaGroup
	}{
		{
			name: "named balances identify the groups",
			usage: `{
			  "primary":{"used_percent":62,"reset_description":"2026-12-01T01:00:00Z"},
			  "secondary":{"used_percent":16.25,"reset_description":"2026-12-01T02:00:00Z"},
			  "model_specific":{"used_percent":37.5,"reset_description":"2026-12-01T03:00:00Z"},
			  "extra_rate_windows":[
			    {"id":"model-claude-sonnet-5-5","title":"Claude Sonnet 5.5","usage_known":true,
			      "window":{"used_percent":62,"reset_description":"2026-12-01T01:00:00Z"}},
			    {"id":"model-gemini-3-1-pro","title":"Gemini 3.1 Pro","usage_known":true,
			      "window":{"used_percent":16.25,"reset_description":"2026-12-01T02:00:00Z"}},
			    {"id":"model-gemini-3-8-flash","title":"Gemini 3.8 Flash","usage_known":true,
			      "window":{"used_percent":37.5,"reset_description":"2026-12-01T03:00:00Z"}}
			  ]}`,
			want: []*antigravityQuotaGroup{
				{
					Label:  "Gemini",
					Models: []string{"Gemini 3.1 Pro", "Gemini 3.8 Flash"},
					Limits: []UtilizationWindow{{
						Label: "Reported limit", UtilizationPct: 37.5,
						ResetAt: geminiReset, ResetDescription: "2026-12-01T03:00:00Z",
					}},
				},
				{
					Label:  "Claude + GPT",
					Models: []string{"Claude Sonnet 5.5"},
					Limits: []UtilizationWindow{{
						Label: "Reported limit", UtilizationPct: 62,
						ResetAt: partnerReset, ResetDescription: "2026-12-01T01:00:00Z",
					}},
				},
			},
		},
		{
			name: "secondary supplies Gemini when the named row is deduplicated",
			usage: `{
			  "primary":{"used_percent":62,"reset_description":"2026-12-01T01:00:00Z"},
			  "secondary":{"used_percent":62,"reset_description":"2026-12-01T01:00:00Z"},
			  "extra_rate_windows":[
			    {"id":"model-claude-sonnet-5-5","title":"Claude Sonnet 5.5","usage_known":true,
			      "window":{"used_percent":62,"reset_description":"2026-12-01T01:00:00Z"}}
			  ]}`,
			want: []*antigravityQuotaGroup{
				{
					Label: "Gemini",
					Limits: []UtilizationWindow{{
						Label: "Reported limit", UtilizationPct: 62,
						ResetAt: partnerReset, ResetDescription: "2026-12-01T01:00:00Z",
					}},
				},
				{
					Label:  "Claude + GPT",
					Models: []string{"Claude Sonnet 5.5"},
					Limits: []UtilizationWindow{{
						Label: "Reported limit", UtilizationPct: 62,
						ResetAt: partnerReset, ResetDescription: "2026-12-01T01:00:00Z",
					}},
				},
			},
		},
		{
			name: "missing usage retains reset context",
			usage: `{
			  "primary":{"used_percent":0,"reset_description":"2026-12-01T01:00:00Z"},
			  "extra_rate_windows":[
			    {"id":"model-claude-sonnet-5-5","title":"Claude Sonnet 5.5","usage_known":false,
			      "window":{"used_percent":0,"reset_description":"2026-12-01T01:00:00Z"}}
			  ]}`,
			want: []*antigravityQuotaGroup{
				{
					Label:  "Claude + GPT",
					Models: []string{"Claude Sonnet 5.5"},
					Limits: []UtilizationWindow{{
						Label: "Reported limit", UsageUnknown: true,
						ResetAt: partnerReset, ResetDescription: "2026-12-01T01:00:00Z",
					}},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := `[{"provider":"antigravity","usage":` + tc.usage + `}]`
			entries, err := parseCodexbarUsage([]byte(raw))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			usage := entries[0].toProviderUsage(time.Unix(0, 0))
			require.NotNil(t, usage)
			require.Equal(t, tc.want, usage.AntigravityQuotaGroups)
		})
	}
}
