package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
	"github.com/stretchr/testify/require"
)

func balanceFrom(t *testing.T, provider, usage string) *ProviderUsage {
	t.Helper()
	entries, err := parseCodexbarUsage([]byte(`[{"provider":"` + provider + `","source":"api","usage":` + usage + `}]`))
	require.NoError(t, err)
	return entries[0].toProviderUsage(time.Now())
}

func TestWindowBalances(t *testing.T) {
	tests := []struct {
		name, provider, text string
		pct                  string
		want                 *providerBalance
	}{
		{"positive", "deepseek", "$6.14 (Paid: $5.00 / Granted: $1.14)", "0",
			&providerBalance{Amount: "$6.14", Status: "available", Rows: []balanceRow{{"Paid", "$5.00"}, {"Granted", "$1.14"}}}},
		{"CNY", "deepseek", "¥42.25 (Paid: ¥40.00 / Granted: ¥2.25)", "0",
			&providerBalance{Amount: "¥42.25", Status: "available", Rows: []balanceRow{{"Paid", "¥40.00"}, {"Granted", "¥2.25"}}}},
		{"empty", "deepseek", "$0.00 — add credits at platform.deepseek.com", "100",
			&providerBalance{Amount: "$0.00", Status: "empty", Note: "Add credits at platform.deepseek.com"}},
		{"unusable", "deepseek", "Balance unavailable for API calls", "100",
			&providerBalance{Status: "unusable", Note: "Balance unavailable for API calls"}},
		{"unknown wording", "deepseek", "about $6 left", "0", nil},
		{"no currency", "deepseek", "6.14 (Paid: 5.00 / Granted: 1.14)", "0", nil},
		{"partly unreadable", "deepseek", "$6.14 (Paid: ? / Granted: $1.14)", "0", nil},
		{"text contradicts the percentage", "deepseek", "$6.14 (Paid: $5.00 / Granted: $1.14)", "100", nil},
		{"prepaid", "deepinfra", "$12.50 available · $3.20 spent this month", "0",
			&providerBalance{Amount: "$12.50", Status: "available", Rows: []balanceRow{{"Spent this month", "$3.20"}}}},
		{"owed", "deepinfra", "$4.00 owed · $4.00 spent this month", "100",
			&providerBalance{Amount: "$4.00 owed", Status: "empty", Rows: []balanceRow{{"Spent this month", "$4.00"}}}},
		{"suspended", "deepinfra", "Suspended: card · declined · $5.00 available · $1.00 spent this month", "100",
			&providerBalance{Amount: "$5.00", Status: "unusable", Note: "Suspended: card · declined", Rows: []balanceRow{{"Spent this month", "$1.00"}}}},
		{"spending limit is a real quota", "deepinfra", "$12.50 available · $3.20 spent this month", "42", nil},
		{"quota provider with money text", "claude", "$6.14 (Paid: $5.00 / Granted: $1.14)", "0", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, err := json.Marshal(tt.text)
			require.NoError(t, err)
			usage := balanceFrom(t, tt.provider, `{"primary":{"usedPercent":`+tt.pct+`,"resetDescription":`+string(text)+`}}`)
			require.Equal(t, tt.want, usage.balance)
			require.Len(t, usage.Windows, 1, "CodexBar's window stays available for the bar display")
			require.Equal(t, tt.text, usage.Windows[0].ResetDescription)
		})
	}
}

func TestDeepInfraSpendingLimitStaysAQuota(t *testing.T) {
	now := time.Now()
	for _, pct := range []string{"0", "100"} {
		entries, err := parseCodexbarUsage([]byte(`[{"provider":"deepinfra","usage":{"primary":{"used_percent":` + pct +
			`,"reset_description":"$12.50 available · $3.20 spent this month"}},"cost":{"used":3.2,"limit":50,"currency_code":"USD","period":"Billing cycle"}}]`))
		require.NoError(t, err)
		usage := entries[0].toProviderUsage(now)
		require.Nil(t, usage.balance)
		require.Len(t, providerUsageRecord(*usage, now, now, 600)["windows"], 1)
	}
}

func TestDetailAndIdentityBalances(t *testing.T) {
	row := func(label, value string) string {
		return `{"details":[{"title":"Account","rows":[{"label":"` + label + `","value":"` + value + `"}]}]}`
	}
	tests := []struct {
		name, provider, usage, amount, status string
	}{
		{"USD", "atlascloud", row("Available balance", "$1,234.50"), "$1,234.50", "available"},
		{"EUR", "fal", row("Credit balance", "€3.00"), "€3.00", "available"},
		{"currency code", "flora", row("Available", "SEK\u00a03.00"), "SEK\u00a03.00", "available"},
		{"negative", "linkup", row("Credit balance", "-$2.00"), "-$2.00", "empty"},
		{"zero", "vercel", row("Available balance", "$0.00"), "$0.00", "empty"},
		{"below a cent", "lithosai", row("Balance", "Less than $0.01"), "<$0.01", "available"},
		{"USD cents", "parallel", row("Balance", "$8.00"), "$8.00", "available"},
		{"X API", "xapi", row("Balance", "$8.00"), "$8.00", "available"},
		{"withheld", "sailresearch", row("Credit balance", "Unavailable"), "", ""},
		{"CNY", "siliconflow", row("Balance", "CN¥8.00"), "CN¥8.00", "available"},
		{"hypercredits", "hyper", row("Balance", "1,250.5 HC"), "1,250.5 HC", "available"},
		{"bare credits", "sofya", row("Available credits", "12.5"), "12.5 credits", "available"},
		{"labelled credits", "tinyapi", row("Available credits", "0 credits"), "0 credits", "empty"},
		{"one credit", "lumo", row("Balance", "1 credit"), "1 credit", "available"},
		{"Tripo", "tripo", row("Balance", "300"), "300 credits", "available"},
		{"Meshy", "meshy", row("Balance", "300"), "300 credits", "available"},
		{"Higgsfield", "higgsfield", row("Balance", "300"), "300 credits", "available"},
		{"money without a currency", "xapi", row("Balance", "8.00"), "", ""},
		{"unexpected unit", "hyper", row("Balance", "12 points"), "", ""},
		{"missing unit", "hyper", row("Balance", "12"), "", ""},
		{"renamed row", "xapi", row("Total", "$8.00"), "", ""},
		{"real quota window", "vercel", `{"primary":{"usedPercent":40},"details":[{"rows":[{"label":"Available balance","value":"$8.00"}]}]}`, "", ""},
		{"Moonshot", "moonshot", `{"loginMethod":"Balance: CN¥49.58"}`, "CN¥49.58", "available"},
		{"Poe", "poe", `{"loginMethod":"Balance: 1,500 points"}`, "1,500 points", "available"},
		{"Poe without a balance", "poe", `{"loginMethod":"Poe API"}`, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			balance := balanceFrom(t, tt.provider, tt.usage).balance
			if tt.status == "" {
				require.Nil(t, balance)
				return
			}
			require.NotNil(t, balance)
			require.Equal(t, tt.amount, balance.Amount)
			require.Equal(t, tt.status, balance.Status)
		})
	}

	usage := balanceFrom(t, "xapi", `{"details":[{"rows":[{"label":"Balance","value":"$8.00"},{"label":"Purchased credits","value":"$5.00"},{"label":"Free credits","value":"$3.00"}]}]}`)
	require.Equal(t, []balanceRow{{"Purchased credits", "$5.00"}, {"Free credits", "$3.00"}}, usage.balance.Rows)
	usage = balanceFrom(t, "moonshot", `{"loginMethod":"Balance: $2.00 · $1.00 in deficit"}`)
	require.Equal(t, &providerBalance{Amount: "$2.00", Status: "available", Note: "$1.00 in deficit"}, usage.balance)
}

func TestBalanceDisplaySettingAndWebhookAccess(t *testing.T) {
	const deepSeek = `{"provider":"deepseek","usage":{"primary":{"usedPercent":0,"resetDescription":"$6.14 (Paid: $5.00 / Granted: $1.14)"}}}`
	const xAPI = `{"provider":"xapi","usage":{"details":[{"rows":[{"label":"Balance","value":"$77.31"}]}]}}`
	const moonshot = `{"provider":"moonshot","usage":{"loginMethod":"Balance: $9.99"}}`
	const quota = `{"provider":"codex","usage":{"primary":{"usedPercent":42,"windowMinutes":300}}}`
	const unreadable = `{"provider":"deepinfra","usage":{"primary":{"usedPercent":0,"resetDescription":"new wording"}}}`
	raw := []byte("[" + deepSeek + "," + xAPI + "," + moonshot + "," + quota + "," + unreadable + "]")

	for _, mode := range []string{"", "amount", "bar"} {
		t.Run("mode "+mode, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{configKeyProviders: "all", configKeyBalance: mode})
			p := newTestPlugin(t, cfg, []pluginsdk.Session{session("s", "Codex")}, usageRunner(nil, raw, nil))
			get := func(key string) []byte {
				resp, err := p.HandleWebhook(context.Background(), webhookGet(key, "task_id=task-1&active=s"))
				require.NoError(t, err)
				require.Equal(t, int32(200), resp.Status)
				return resp.Body
			}

			var report struct {
				Providers []struct {
					ProviderUsage
					Balance *providerBalance `json:"balance"`
				} `json:"providers"`
			}
			require.NoError(t, json.Unmarshal(get(webhookKeyProviders), &report))
			require.Len(t, report.Providers, 5)
			byID := map[string]int{}
			for i, usage := range report.Providers {
				byID[usage.Provider] = i
			}
			ds, moon := report.Providers[byID["deepseek"]], report.Providers[byID["moonshot"]]
			if mode == "bar" {
				require.Nil(t, ds.Balance)
				require.Len(t, ds.Windows, 1)
			} else {
				require.Equal(t, "$6.14", ds.Balance.Amount)
				require.NotNil(t, ds.Windows)
				require.Empty(t, ds.Windows)
			}
			// CodexBar reports no bar for this one, so the amount is always shown.
			require.Equal(t, "$9.99", moon.Balance.Amount)
			require.Empty(t, moon.Plan)
			for _, id := range []string{"codex", "deepinfra"} {
				require.Nil(t, report.Providers[byID[id]].Balance)
				require.Len(t, report.Providers[byID[id]].Windows, 1)
			}
			require.Equal(t, 42.0, report.Providers[byID["codex"]].Windows[0].UtilizationPct)

			// These two webhooks need no sign-in, and reading providers must not
			// change what they serve from the shared snapshot.
			for _, key := range []string{webhookKeyOverview, webhookKeySession} {
				body := string(get(key))
				require.NotContains(t, body, `"balance"`)
				require.NotContains(t, body, "77.31")
				require.Contains(t, body, `"utilization_pct":42`)
			}
		})
	}
}

func TestAgentToolReportsBalancesWithoutPercentages(t *testing.T) {
	now := time.Now().UTC()
	for _, tt := range []struct{ name, text, pct, state string }{
		{"positive", "$6.14 (Paid: $5.00 / Granted: $1.14)", "0", "available"},
		{"empty", "$0.00 — add credits at platform.deepseek.com", "100", "quota_exhausted"},
		{"unusable", "Balance unavailable for API calls", "100", "quota_exhausted"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			usage := balanceFrom(t, "deepseek", `{"primary":{"usedPercent":`+tt.pct+`,"resetDescription":"`+tt.text+`"}}`)
			record := providerUsageRecord(*usage, now, now, 600)
			require.Equal(t, tt.state, record["availability_state"])
			require.Empty(t, record["windows"])
			require.Len(t, usage.Windows, 1, "the projection must not alter the snapshot")

			usage.FetchedAt = now.Add(-time.Hour)
			require.Equal(t, "telemetry_stale", providerUsageRecord(*usage, now, now, 600)["availability_state"])
		})
	}
	unread := balanceFrom(t, "deepseek", `{"primary":{"usedPercent":100,"resetDescription":"new wording"}}`)
	record := providerUsageRecord(*unread, now, now, 600)
	require.Equal(t, "quota_exhausted", record["availability_state"])
	require.Len(t, record["windows"], 1)
}
