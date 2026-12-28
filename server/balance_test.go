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
			&providerBalance{Amount: "$6.14", Status: "available", Rows: []balanceRow{{"Paid", "$5.00"}, {"Granted", "$1.14"}}, repeatsPlan: true}},
		{"CNY", "deepseek", "¥42.25 (Paid: ¥40.00 / Granted: ¥2.25)", "0",
			&providerBalance{Amount: "¥42.25", Status: "available", Rows: []balanceRow{{"Paid", "¥40.00"}, {"Granted", "¥2.25"}}, repeatsPlan: true}},
		{"granted credit covers a debt", "deepseek", "$1.00 (Paid: $-1.00 / Granted: $2.00)", "0",
			&providerBalance{Amount: "$1.00", Status: "available", Rows: []balanceRow{{"Paid", "$-1.00"}, {"Granted", "$2.00"}}, repeatsPlan: true}},
		{"below a cent", "deepseek", "$0.00 (Paid: $0.00 / Granted: $0.00)", "0",
			&providerBalance{Amount: "<$0.01", Status: "available", Rows: []balanceRow{{"Paid", "$0.00"}, {"Granted", "$0.00"}}, repeatsPlan: true}},
		{"empty", "deepseek", "$0.00 — add credits at platform.deepseek.com", "100",
			&providerBalance{Amount: "$0.00", Status: "empty", Note: "Add credits at platform.deepseek.com", repeatsPlan: true}},
		{"unusable", "deepseek", "Balance unavailable for API calls", "100",
			&providerBalance{Status: "unusable", Note: "Balance unavailable for API calls", repeatsPlan: true}},
		{"unknown wording", "deepseek", "about $6 left", "0", nil},
		{"no currency", "deepseek", "6.14 (Paid: 5.00 / Granted: 1.14)", "0", nil},
		{"partly unreadable", "deepseek", "$6.14 (Paid: ? / Granted: $1.14)", "0", nil},
		{"text contradicts the percentage", "deepseek", "$6.14 (Paid: $5.00 / Granted: $1.14)", "100", nil},
		{"prepaid", "deepinfra", "$12.50 available · $3.20 spent this month", "0",
			&providerBalance{Amount: "$12.50", Status: "available", Rows: []balanceRow{{"Spent this month", "$3.20"}}, repeatsPlan: true}},
		{"owed", "deepinfra", "$4.00 owed · $4.00 spent this month", "100",
			&providerBalance{Amount: "$4.00 owed", Status: "empty", Rows: []balanceRow{{"Spent this month", "$4.00"}}, repeatsPlan: true}},
		{"below a cent", "deepinfra", "$0.00 available · $0.00 spent this month", "0",
			&providerBalance{Amount: "<$0.01", Status: "available", Rows: []balanceRow{{"Spent this month", "$0.00"}}, repeatsPlan: true}},
		{"nothing left", "deepinfra", "$0.00 available · $0.00 spent this month", "100",
			&providerBalance{Amount: "$0.00", Status: "empty", Rows: []balanceRow{{"Spent this month", "$0.00"}}, repeatsPlan: true}},
		{"suspended for two lines", "deepinfra", "Suspended: Card declined\nUpdate it · $5.00 available · $1.00 spent this month", "100",
			&providerBalance{Amount: "$5.00", Status: "unusable", Note: "Suspended: Card declined\nUpdate it", Rows: []balanceRow{{"Spent this month", "$1.00"}}, repeatsPlan: true}},
		{"suspended", "deepinfra", "Suspended: card · declined · $5.00 available · $1.00 spent this month", "100",
			&providerBalance{Amount: "$5.00", Status: "unusable", Note: "Suspended: card · declined", Rows: []balanceRow{{"Spent this month", "$1.00"}}, repeatsPlan: true}},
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
	require.Equal(t, &providerBalance{Amount: "$2.00", Status: "available", Note: "$1.00 in deficit", repeatsPlan: true}, usage.balance)
}

func TestRoundedZeroBalances(t *testing.T) {
	for _, tt := range []struct{ provider, label, value, usageValue, amount, status string }{
		{"tinyapi", "Available credits", "0 credits", "0.001", "<0.01 credits", "available"},
		{"hyper", "Balance", "0 HC", "0.001", "<0.01 HC", "available"},
		{"xapi", "Balance", "$0.00", "0.001", "<$0.01", "available"},
		{"xapi", "Balance", "$0.00", "0", "$0.00", "empty"},
		{"xapi", "Balance", "-$0.00", "-0.001", "-$0.00", "empty"},
		{"xapi", "Balance", "$8.00", "8", "$8.00", "available"},
	} {
		usage := balanceFrom(t, tt.provider, `{"details":[{"rows":[{"label":"`+tt.label+`","value":"`+tt.value+`","usageValue":`+tt.usageValue+`}]}]}`)
		require.Equal(t, &providerBalance{Amount: tt.amount, Status: tt.status}, usage.balance, tt)
	}
}

func TestVercelTokenPassCreditIsNotExhausted(t *testing.T) {
	for _, tt := range []struct{ team, pass, status string }{
		{"$0.00", "$7.00", "available"},
		{"$0.00", "Unavailable", "available"},
		{"$0.00", "$0.00", "empty"},
		{"$3.00", "$0.00", "available"},
	} {
		usage := balanceFrom(t, "vercel", `{"details":[{"title":"Team credits","rows":[{"label":"Available balance","value":"`+tt.team+
			`"},{"label":"Lifetime spend","value":"$4.50"}]},{"title":"Token Pass","rows":[{"label":"Remaining credit","value":"`+tt.pass+
			`"},{"label":"Monthly reset","value":"Jan 1"}]}]}`)
		require.Equal(t, &providerBalance{Amount: tt.team, Status: tt.status, Rows: []balanceRow{
			{"Lifetime spend", "$4.50"}, {"Token Pass: Remaining credit", tt.pass}, {"Token Pass: Monthly reset", "Jan 1"},
		}}, usage.balance)
	}
}

func TestBalanceKeepsScopeAndPeriod(t *testing.T) {
	usage := balanceFrom(t, "flora", `{"details":[{"rows":[{"label":"Available","value":"$7.25","secondaryValue":"Your allowance"},`+
		`{"label":"Member limit","value":"$50.00","secondaryValue":"Monthly"},{"label":"Spent this month","value":"Unavailable","secondaryValue":null}]}]}`)
	require.Equal(t, &providerBalance{Amount: "$7.25", Status: "available", Note: "Your allowance", Rows: []balanceRow{
		{"Member limit", "$50.00 · Monthly"}, {"Spent this month", "Unavailable"},
	}}, usage.balance)
}

func TestWinDeepSeekUnusableBalanceKeepsItsAmount(t *testing.T) {
	for login, amount := range map[string]string{
		"USD balance: $1.00": "$1.00", "CNY balance: ¥1.00": "¥1.00", "USD balance: $-1.00": "$-1.00", "EUR balance: $1.00": "", "": "",
	} {
		usage := balanceFrom(t, "deepseek", `{"primary":{"used_percent":100,"reset_description":"Balance unavailable for API calls"},"login_method":"`+login+`"}`)
		require.Equal(t, &providerBalance{Amount: amount, Status: "unusable", Note: "Balance unavailable for API calls", repeatsPlan: true}, usage.balance, login)
	}
}

func TestLithosAIOnHoldIsUnusable(t *testing.T) {
	for state, want := range map[string]string{"On hold": "unusable", "Active": "available"} {
		usage := balanceFrom(t, "lithosai", `{"details":[{"rows":[{"label":"Balance","value":"$7.00","usageValue":7},{"label":"Account status","value":"`+state+`"}]}]}`)
		require.Equal(t, &providerBalance{Amount: "$7.00", Status: want, Rows: []balanceRow{{"Account status", state}}}, usage.balance)
	}
}

func TestPrepaidReadingsOfMixedProviders(t *testing.T) {
	details := func(rows string) string { return `{"details":[{"title":"Account","rows":[` + rows + `]}]}` }
	row := func(label, value string) string { return `{"label":"` + label + `","value":"` + value + `"}` }
	window := func(pct, text string) string {
		return `{"primary":{"usedPercent":` + pct + `,"resetDescription":"` + text + `"}}`
	}
	cost := func(fields string) string { return `{"providerCost":{"currencyCode":"USD",` + fields + `}}` }
	const venice = "Balance unavailable for API calls"
	openRouter := row("Remaining", "$8.00") + "," + row("Used", "$2.00")
	for _, tt := range []struct {
		name, provider, usage string
		want                  *providerBalance
	}{
		{"OpenRouter without a key limit", "openrouter", details(openRouter + "," + row("API key limit", "No limit configured")),
			&providerBalance{Amount: "$8.00", Status: "available", Rows: []balanceRow{{"Used", "$2.00"}, {"API key limit", "No limit configured"}}, repeatsPlan: true}},
		{"OpenRouter with a key limit it cannot read", "openrouter", details(openRouter + "," + row("API key limit", "Unavailable right now")), nil},
		{"OpenRouter key limit", "openrouter", `{"primary":{"usedPercent":40},"details":[{"rows":[` + openRouter + `]}]}`, nil},
		{"OpenRouter on Windows", "openrouter", `{"primary":{"used_percent":20,"reset_description":"$8.00 remaining"},"extra_rate_windows":[{"id":"daily-spend","title":"Daily spend","window":{"used_percent":0,"reset_description":"$1.00 today"}}]}`,
			&providerBalance{Amount: "$8.00", Status: "available", Rows: []balanceRow{{"Daily spend", "$1.00 today"}}, repeatsPlan: true}},
		{"OpenRouter rounded to zero on Windows", "openrouter", `{"primary":{"used_percent":99.96,"reset_description":"$0.00 remaining"}}`,
			&providerBalance{Amount: "<$0.01", Status: "available", repeatsPlan: true}},
		{"OpenRouter spent on Windows", "openrouter", `{"primary":{"used_percent":100,"reset_description":"$0.00 remaining"}}`,
			&providerBalance{Amount: "$0.00", Status: "empty", repeatsPlan: true}},
		{"OpenRouter never funded on Windows", "openrouter", `{"primary":{"used_percent":0,"reset_description":"$0.00 remaining"}}`,
			&providerBalance{Amount: "$0.00", Status: "empty", repeatsPlan: true}},
		{"OpenRouter key limit on Windows", "openrouter", `{"primary":{"used_percent":20,"reset_description":"$8.00 remaining"},"secondary":{"used_percent":60}}`, nil},

		{"Venice USD", "venice", window("0", "$6.14 USD remaining"), &providerBalance{Amount: "$6.14", Status: "available", repeatsPlan: true}},
		{"Venice DIEM", "venice", window("0", "DIEM 2.50 remaining"), &providerBalance{Amount: "DIEM 2.50", Status: "available", repeatsPlan: true}},
		{"Venice below a cent", "venice", window("0", "DIEM 0.00 remaining"), &providerBalance{Amount: "<DIEM 0.01", Status: "available", repeatsPlan: true}},
		{"Venice allocation is a quota", "venice", window("75", "DIEM 2.50 / 10.00 epoch allocation"), nil},
		{"Venice unused allocation is a quota", "venice", window("0", "DIEM 10.00 / 10.00 epoch allocation"), nil},
		{"Venice spent allocation is a quota", "venice", window("100", "DIEM 0.00 / 10.00 epoch allocation"), nil},
		{"Venice blocked with money left", "venice", window("100", "$1.25"), &providerBalance{Amount: "$1.25", Status: "unusable", Note: venice, repeatsPlan: true}},
		{"Venice blocked with DIEM left", "venice", window("100", "DIEM 1.25"), &providerBalance{Amount: "DIEM 1.25", Status: "unusable", Note: venice, repeatsPlan: true}},
		{"Venice debt", "venice", window("100", "-$1.25"), &providerBalance{Amount: "-$1.25", Status: "empty", repeatsPlan: true}},
		{"Venice blocked", "venice", window("100", venice), &providerBalance{Status: "unusable", Note: venice, repeatsPlan: true}},
		{"Venice empty", "venice", window("100", "No Venice API balance available"), &providerBalance{Status: "empty", Note: "No Venice API balance available", repeatsPlan: true}},

		{"Zen", "opencodego", cost(`"used":1234567.891,"limit":0,"period":"Zen balance"`), &providerBalance{Amount: "$1,234,567.89", Status: "available"}},
		{"Zen empty", "opencodego", cost(`"used":0,"limit":0,"period":"Zen balance"`), &providerBalance{Amount: "$0.00", Status: "empty"}},
		{"Zen debt", "opencodego", cost(`"used":-0.8,"limit":0,"period":"Zen balance"`), &providerBalance{Amount: "-$0.80", Status: "empty"}},
		{"Zen below a cent", "opencodego", cost(`"used":0.001,"limit":0,"period":"Zen balance"`), &providerBalance{Amount: "<$0.01", Status: "available"}},
		{"Zen beside a Go quota", "opencodego", `{"primary":{"usedPercent":32},"providerCost":{"used":3.4,"limit":0,"currencyCode":"USD","period":"Zen balance"}}`, nil},
		{"OpenCode spend is not a balance", "opencodego", cost(`"used":3.4,"limit":0,"period":"This month"`), nil},
		{"Neuralwatt", "neuralwatt", cost(`"used":8.5,"limit":0,"period":"Neuralwatt prepaid balance"`), &providerBalance{Amount: "$8.50", Status: "available"}},
		{"Neuralwatt key allowance", "neuralwatt", `{"extraRateWindows":[{"id":"key-allowance","title":"Key Monthly","window":{"usedPercent":10}}],"providerCost":{"used":8.5,"limit":0,"currencyCode":"USD","period":"Neuralwatt prepaid balance"}}`, nil},
		{"Soniox", "soniox", cost(`"used":3,"limit":0,"balance":7,"period":"This month"`),
			&providerBalance{Amount: "$7.00", Status: "available", Rows: []balanceRow{{"Spent this month", "$3.00"}}}},
		{"Soniox invoiced", "soniox", cost(`"used":3,"limit":0,"period":"This month"`), nil},

		{"Morse debt", "morse", details(row("Balance", "-$2.00")), &providerBalance{Amount: "-$2.00", Status: "empty"}},
		{"Morse key limit of zero", "morse", details(row("Balance", "$5.00") + "," + row("Remaining", "$0.00") + "," + row("Limit", "$0.00")), nil},
		{"MiMo", "mimo", details(row("Balance", "CN¥12.50 (Paid: CN¥8.25 / Granted: CN¥4.25)")),
			&providerBalance{Amount: "CN¥12.50", Status: "available", Rows: []balanceRow{{"Paid", "CN¥8.25"}, {"Granted", "CN¥4.25"}}}},
		{"MiMo without a breakdown", "mimo", details(row("Balance", "$0.00")), &providerBalance{Amount: "$0.00", Status: "empty"}},
		{"abliteration", "abliteration", `{"primary":{"usedPercent":20,"resetDescription":"$2.00 / $10.00"},"details":[{"rows":[` + row("Balance", "$8.00") + `]}]}`, &providerBalance{Amount: "$8.00", Status: "available"}},
		{"abliteration below a cent", "abliteration", `{"primary":{"usedPercent":99.99},"details":[{"rows":[` + row("Balance", "$0.00") + `]}]}`, &providerBalance{Amount: "<$0.01", Status: "available"}},
		{"abliteration spent", "abliteration", `{"primary":{"usedPercent":100},"details":[{"rows":[` + row("Balance", "$0.00") + `]}]}`, &providerBalance{Amount: "$0.00", Status: "empty"}},

		// These can go on being billed at zero, so zero is not exhaustion.
		{"xAI", "xai", details(row("Prepaid balance", "$12.50")), &providerBalance{Amount: "$12.50", Status: "available"}},
		{"xAI debt", "xai", details(row("Prepaid balance", "$-2.00")), &providerBalance{Amount: "-$2.00", Status: "available"}},
		{"Replicate zero", "replicate", details(row("Spent this month", "$3.00") + "," + row("Credit balance", "$0.00")),
			&providerBalance{Amount: "$0.00", Status: "available", Rows: []balanceRow{{"Spent this month", "$3.00"}}}},
		{"Claude Platform zero", "claudeplatform", `{"providerCost":{"used":0,"balance":0,"limit":0,"currencyCode":"EUR","period":"Prepaid credits"}}`, &providerBalance{Amount: "EUR\u00a00.00", Status: "available"}},
		{"Claude Platform grant", "claudeplatform", `{"primary":{"usedPercent":10},"providerCost":{"used":5,"balance":5,"limit":0,"currencyCode":"USD","period":"Prepaid credits"}}`, nil},
		{"BigModel", "zai", details(row("Account balance", "¥-1.00")), &providerBalance{Amount: "-¥1.00", Status: "available"}},
		{"BigModel with a plan whose quota is unknown", "zai", `{"loginMethod":"pro","details":[{"rows":[` + row("Account balance", "¥9.00") + `]}]}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			usage := balanceFrom(t, tt.provider, tt.usage)
			require.Equal(t, tt.want, usage.balance)
			state := "available"
			if tt.want != nil {
				require.Empty(t, providerUsageRecord(*usage, time.Now(), time.Now(), 600)["windows"])
				if tt.want.Status != "available" {
					state = "quota_exhausted"
				}
				require.Equal(t, state, providerUsageRecord(*usage, time.Now(), time.Now(), 600)["availability_state"])
			}
		})
	}
}

func TestQuotaProviderWalletIsNotABalance(t *testing.T) {
	grok := balanceFrom(t, "grok", `{"providerCost":{"balance":0,"currencyCode":"USD","used":0,"limit":0}}`)
	require.Nil(t, grok.balance)
	require.Equal(t, "available", providerUsageRecord(*grok, time.Now(), time.Now(), 600)["availability_state"])
}

func TestBarModeStillShowsAnEmptyPoeBalance(t *testing.T) {
	for _, tt := range []struct {
		points, exact string
		wantBar       bool
	}{{"0", "0", false}, {"0", "0.4", true}, {"1500", "1500", true}} {
		text := "Balance: " + tt.points + " points"
		raw := []byte(`[{"provider":"poe","usage":{"primary":{"used_percent":0,"reset_description":"` + text + `"},"login_method":"` + text +
			`"},"cost":{"used":12,"currency_code":"points","period":"Last 30 days","balance":` + tt.exact + `}}]`)
		p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "all", configKeyBalance: "bar"}), nil, usageRunner(nil, raw, nil))
		var report struct {
			Providers []struct {
				ProviderUsage
				Balance *providerBalance `json:"balance"`
			} `json:"providers"`
		}
		require.NoError(t, json.Unmarshal(p.providersJSON(context.Background(), true), &report))
		require.Len(t, report.Providers, 1)
		if tt.wantBar {
			require.Nil(t, report.Providers[0].Balance)
			require.Len(t, report.Providers[0].Windows, 1)
		} else {
			require.Equal(t, &providerBalance{Amount: "0 points", Status: "empty"}, report.Providers[0].Balance)
			require.Empty(t, report.Providers[0].Windows)
		}
	}
}

func TestRoundedPoeAndDeepSeekBalancesDropTheRoundedPlan(t *testing.T) {
	raw := []byte(`[{"provider":"poe","usage":{"primary":{"used_percent":0,"reset_description":"Balance: 0 points"},"login_method":"Balance: 0 points"},"cost":{"currency_code":"points","balance":0.4}},` +
		`{"provider":"deepseek","usage":{"primary":{"used_percent":0,"reset_description":"¥0.00 (Paid: ¥0.00 / Granted: ¥0.00)"},"login_method":"CNY balance: ¥0.00"}}]`)
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "all"}), nil, usageRunner(nil, raw, nil))
	var report struct {
		Providers []struct {
			ProviderUsage
			Balance *providerBalance `json:"balance"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(p.providersJSON(context.Background(), true), &report))
	require.Len(t, report.Providers, 2)
	for _, usage := range report.Providers {
		require.Equal(t, map[string]string{"poe": "<1 points", "deepseek": "<¥0.01"}[usage.Provider], usage.Balance.Amount)
		require.Equal(t, "available", usage.Balance.Status)
		require.Empty(t, usage.Plan)
	}
}

func TestAiAndReportsOnlyExhaustion(t *testing.T) {
	entries, err := parseCodexbarUsage([]byte(`[{"provider":"aiand","error":"ai& reports the organization is out of credits. Top up at console.aiand.com."},` +
		`{"provider":"aiand","error":"ai& rate limit exceeded. Usage will refresh on the next cycle."},` +
		`{"provider":"aiand","usage":{"providerCost":{"used":3,"limit":0,"currencyCode":"USD","period":"Last 30 days"}}}]`))
	require.NoError(t, err)
	usage := entries[0].exhaustedUsage(time.Now())
	require.NotNil(t, usage)
	require.Equal(t, "quota_exhausted", providerUsageRecord(*usage, time.Now(), time.Now(), 600)["availability_state"])
	require.Nil(t, entries[1].exhaustedUsage(time.Now()))
	require.Nil(t, entries[2].toProviderUsage(time.Now()).balance, "spend is not a balance")
}

func TestSailResearchExhaustedErrorReplacesTheBalance(t *testing.T) {
	raw := []byte(`[{"provider":"sailresearch","source":"api","usage":{"details":[{"rows":[{"label":"Credit balance","value":"$7.50"}]}]}}]`)
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "all"}), nil, nil)
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return usageRunner(nil, raw, nil)(ctx, name, args...)
	}
	record := func() map[string]any {
		p.providersJSON(context.Background(), true)
		snap, at := p.currentSnapshot()
		providers := providerUsageProjection(snap, at, p.now(), "")["providers"].([]any)
		require.Len(t, providers, 1)
		return providers[0].(map[string]any)
	}
	require.Equal(t, "available", record()["availability_state"])

	raw = []byte(`[{"provider":"sailresearch","source":"api","error":{"code":1,"kind":"provider","message":"Sail Research returned HTTP 503."}}]`)
	require.Equal(t, "available", record()["availability_state"], "an ordinary failure retains the reading")

	raw = []byte(`[{"provider":"sailresearch","source":"api","error":{"code":1,"kind":"provider","message":"` + exhaustedErrors["sailresearch"] + `"}}]`)
	exhausted := record()
	require.Equal(t, "quota_exhausted", exhausted["availability_state"])
	require.NotContains(t, exhausted, "warnings")
	require.Contains(t, string(p.providersJSON(context.Background(), false)), `"status":"empty"`)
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
			if tt.state == "available" {
				require.NotContains(t, record, "reason")
			} else {
				require.Equal(t, map[string]any{"code": "quota_exhausted", "retryable": false, "user_action_required": true}, record["reason"])
			}
			require.Len(t, usage.Windows, 1, "the projection must not alter the snapshot")

			usage.FetchedAt = now.Add(-time.Hour)
			require.Equal(t, "telemetry_stale", providerUsageRecord(*usage, now, now, 600)["availability_state"])
			require.NotContains(t, providerUsageRecord(*usage, now, now, 600), "reason", "a stale balance has no current reason")
		})
	}
	unread := balanceFrom(t, "deepseek", `{"primary":{"usedPercent":100,"resetDescription":"new wording"}}`)
	record := providerUsageRecord(*unread, now, now, 600)
	require.Equal(t, "quota_exhausted", record["availability_state"])
	require.Len(t, record["windows"], 1)
}

func TestPlanIsKeptWhenItDoesNotRepeatTheBalance(t *testing.T) {
	raw := []byte(`[{"provider":"xapi","source":"api","usage":{"loginMethod":"Pro plan","details":[{"rows":[{"label":"Balance","value":"$8.00"}]}]}}]`)
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "all"}), nil, usageRunner(nil, raw, nil))
	var report struct {
		Providers []struct {
			ProviderUsage
			Balance *providerBalance `json:"balance"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(p.providersJSON(context.Background(), true), &report))
	require.Len(t, report.Providers, 1)
	require.NotNil(t, report.Providers[0].Balance)
	require.Equal(t, "$8.00", report.Providers[0].Balance.Amount)
	require.Equal(t, "Pro plan", report.Providers[0].Plan)
}
