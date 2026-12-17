package main

import (
	"context"
	"testing"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
	"github.com/stretchr/testify/require"
)

func TestCodexCreditsAcrossCodexBarPayloads(t *testing.T) {
	tests := []struct {
		name, fields string
		want         *float64
	}{
		{"reported balance", `,"credits":{"remaining":12345.25,"balanceReadSucceeded":true}`, floatPtr(12345.25)},
		{"reported zero", `,"credits":{"remaining":0,"balanceReadSucceeded":true}`, floatPtr(0)},
		{"reported negative balance", `,"credits":{"remaining":-4.25,"balanceReadSucceeded":true}`, floatPtr(-4.25)},
		{"older CodexBar balance", `,"credits":{"remaining":25}`, floatPtr(25)},
		{"older CodexBar zero without provenance", `,"credits":{"remaining":0}`, nil},
		{"unavailable balance", `,"credits":{"remaining":0,"balanceReadSucceeded":false}`, nil},
		{"monthly remainder", `,"credits":{"remaining":75,"balanceReadSucceeded":true,"codexCreditLimit":{"remaining":75}}`, nil},
		{"workspace balance matching monthly remainder", `,"credits":{"remaining":75,"balanceReadSucceeded":true,"balanceIsWorkspace":true,"codexCreditLimit":{"remaining":75}}`, floatPtr(75)},
		{"malformed balance", `,"credits":{"remaining":"unavailable","balanceReadSucceeded":true}`, nil},
		{"missing balance", "", nil},
		{"Win-CodexBar balance", `,"cost":{"used":12345.25,"period":"Credits","currency_code":"USD"}`, floatPtr(12345.25)},
		{"Win-CodexBar ambiguous zero", `,"cost":{"used":0,"period":"Credits","currency_code":"USD"}`, nil},
		{"Win-CodexBar monthly spend", `,"cost":{"used":25,"limit":100,"period":"Monthly credits","currency_code":"USD"}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := `[{"provider":"codex","source":"oauth","usage":{"primary":{"usedPercent":42},"codexResetCredits":{"availableCount":1}}` +
				tt.fields + `},` + sampleClaudeInner() + `]`
			entries, err := parseCodexbarUsage([]byte(raw))
			require.NoError(t, err, "optional credits must not break usage parsing")
			require.Len(t, entries, 2)
			usage := entries[0].toProviderUsage(time.Now())
			require.Len(t, usage.Windows, 1)
			require.Equal(t, 42.0, usage.Windows[0].UtilizationPct)
			require.NotNil(t, usage.ResetCredits)
			require.Equal(t, new(1), usage.ResetCredits.AvailableCount)
			require.NotEmpty(t, entries[1].toProviderUsage(time.Now()).Windows)
			require.Equal(t, tt.want, usage.codexCreditBalance)
		})
	}
}

func TestCodexCreditsOnlyOnProvidersWebhook(t *testing.T) {
	raw := `[{"provider":"codex","usage":{"primary":{"usedPercent":42}},` +
		`"credits":{"remaining":12345,"balanceReadSucceeded":true}}]`
	cfg := codexbarConfig(map[string]any{configKeyProviders: "codex"})
	sessions := []pluginsdk.Session{session("codex-session", "Codex")}
	p := newTestPlugin(t, cfg, sessions, usageRunner(nil, []byte(raw), nil))

	for _, key := range []string{webhookKeyProviders, webhookKeyOverview, webhookKeySession} {
		t.Run(key, func(t *testing.T) {
			resp, err := p.HandleWebhook(context.Background(), webhookGet(key, "task_id=task-1&active=codex-session"))
			require.NoError(t, err)
			require.Equal(t, int32(200), resp.Status)
			require.Contains(t, string(resp.Body), `"utilization_pct":42`)
			if key == webhookKeyProviders {
				require.Contains(t, string(resp.Body), `"codex_credits_remaining":12345`)
			} else {
				require.NotContains(t, string(resp.Body), "codex_credits_remaining")
			}
		})
	}
}
