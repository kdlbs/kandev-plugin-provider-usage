package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var ompNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// Trimmed from real `omp usage --json` output (omp 19.8.11): Codex names its
// plan planType, Claude names it subscriptionPlan.
const (
	ompCodexReport = `{"provider":"openai-codex","fetchedAt":1798113600000,"metadata":{"email":"dev@example.com","orgName":"Example Org","planType":"pro"},"limits":[
	  {"id":"openai-codex:primary","label":"7 days","scope":{"provider":"openai-codex","windowId":"7d","shared":true},"window":{"id":"7d","label":"7 days","durationMs":604800000,"resetsAt":1798286400000.5},"amount":{"used":14,"limit":100,"usedFraction":0.14,"unit":"percent"},"status":"ok"},
	  {"id":"openai-codex:spark:primary","label":"5 hours (Spark)","scope":{"provider":"openai-codex","tier":"spark","modelId":"GPT-5.3-Codex-Spark"},"window":{"id":"5h","label":"5 hours","durationMs":18000000},"amount":{"usedFraction":0.5,"unit":"percent"}}]}`
	ompClaudeReport = `{"provider":"anthropic","fetchedAt":1798113600000,"metadata":{"email":"dev@example.com","orgName":"Example Org","subscriptionPlan":"Team 5x","spendOnly":false},"limits":[
	  {"id":"anthropic:5h","label":"Claude 5 Hour","scope":{"provider":"anthropic","windowId":"5h","shared":true},"window":{"id":"5h","label":"5 Hour","durationMs":18000000,"resetsAt":1798124400000},"amount":{"usedFraction":0.9,"unit":"percent"}},
	  {"id":"anthropic:7d:fable","label":"Claude 7 Day (Fable)","scope":{"provider":"anthropic","tier":"fable"},"window":{"id":"7d","label":"7 Day","durationMs":604800000},"amount":{"usedFraction":0,"unit":"percent"}}]}`
)

func ompDoc(reports ...string) []byte {
	return []byte(`{"generatedAt":1798113600000,"reports":[` + strings.Join(reports, ",") + `],"accountsWithoutUsage":[],"disabledCredentials":[]}`)
}

func ompSimple(provider, email, fraction string) string {
	return `{"provider":"` + provider + `","fetchedAt":1798113600000,"metadata":{"email":"` + email + `"},"limits":[
	  {"id":"` + provider + `:5h","label":"5 Hour","scope":{"provider":"` + provider + `"},"window":{"id":"5h","label":"5 Hour","durationMs":18000000,"resetsAt":1798124400000},"amount":{"usedFraction":` + fraction + `,"unit":"percent"}}]}`
}

const ompCodexbarCodex = `[{"provider":"codex","source":"oauth","usage":{"primary":{"resetsAt":"2026-12-25T00:00:00Z","usedPercent":61,"windowMinutes":300},"accountEmail":"Dev@example.com","loginMethod":"plus","updatedAt":"2026-12-24T11:59:00Z","codexResetCredits":{"availableCount":2}}}]`

// ompPlugin runs both CLIs from fixtures. A nil document makes that CLI fail.
func ompPlugin(t *testing.T, cfg map[string]any, codexbar map[string][]byte, omp *[]byte) *plugin {
	t.Helper()
	config := map[string]any{"codexbar_command": "codexbar", "omp_usage_enabled": "on", "omp_usage_command": "omp"}
	for k, v := range cfg {
		config[k] = v
	}
	fallback := providerRunner(nil, codexbar)
	p := newTestPlugin(t, config, nil, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "omp" {
			if codexbar == nil {
				return nil, errors.New("codexbar not found")
			}
			return fallback(ctx, name, args...)
		}
		if slices.Equal(args, []string{"--version"}) {
			return []byte("omp/19.8.11\n"), nil
		}
		if !slices.Equal(args, []string{"usage", "--json"}) || *omp == nil {
			return nil, errors.New("exit status 1: usage endpoint unreachable")
		}
		return *omp, nil
	})
	p.now = func() time.Time { return ompNow }
	return p
}

func ompCard(t *testing.T, report *AllProvidersReport, id string) *ProviderUsage {
	t.Helper()
	i := slices.IndexFunc(report.Providers, func(u ProviderUsage) bool { return u.Provider == id })
	if i < 0 {
		return nil
	}
	return &report.Providers[i]
}

func TestOmpReportsBecomeProviderCards(t *testing.T) {
	doc := ompDoc(ompCodexReport, ompClaudeReport, ompSimple("zai", "", "0.25"), ompSimple("augment", "", "0.5"))
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)

	require.False(t, report.Codexbar.Installed)
	require.Equal(t, InstallStatus{Command: "omp", Source: sourceSettings, Installed: true, Version: "19.8.11"}, *report.OmpUsage)

	codex := ompCard(t, report, "codex")
	require.Equal(t, "pro", codex.Plan)
	require.Equal(t, "weekly", codex.Windows[0].Label)
	require.InDelta(t, 14, codex.Windows[0].UtilizationPct, 0.001)
	require.Equal(t, "2026-12-26T12:00:00Z", codex.Windows[0].ResetAt.Format(time.RFC3339))
	require.EqualValues(t, 7*24*3600, *codex.Windows[0].WindowSeconds)
	require.Contains(t, codex.Windows[0].Pace.Summary, "in reserve")
	require.Equal(t, "5 hours (Spark)", codex.Windows[1].Label)
	require.True(t, codex.Windows[1].Scoped)

	claude := ompCard(t, report, "claude")
	require.Equal(t, "Team 5x", claude.Plan)
	require.Equal(t, "5-hour", claude.Windows[0].Label)
	require.Zero(t, claude.Windows[0].Account, "one account needs no label")

	require.NotNil(t, ompCard(t, report, "zai"), "a provider only omp knows gets a card")
	require.Nil(t, ompCard(t, report, "augment"))
	require.False(t, slices.ContainsFunc(report.DetectedProviders, func(d detectedProvider) bool { return d.Provider == "augment" }))
}

func TestOmpPlanIsNeverTheOrganizationName(t *testing.T) {
	report := ompReport{Provider: "anthropic", Metadata: map[string]any{"orgName": "Example Org", "planType": 7}}
	require.Empty(t, report.plan())
}

func TestOmpUsedPercentAcceptsEveryAmountShape(t *testing.T) {
	cases := map[string]float64{
		`{"usedFraction":0.8,"used":1,"limit":100,"unit":"percent"}`: 80,
		`{"used":80,"limit":160,"unit":"requests"}`:                  50,
		`{"used":80,"unit":"percent"}`:                               80,
		`{"remainingFraction":0.75,"unit":"unknown"}`:                25,
	}
	for raw, want := range cases {
		var amount ompAmount
		require.NoError(t, json.Unmarshal([]byte(raw), &amount))
		got, ok := amount.usedPercent()
		require.True(t, ok, raw)
		require.InDelta(t, want, got, 0.001, raw)
	}
	for _, raw := range []string{`{"unit":"requests"}`, `{"used":5,"unit":"requests"}`, `{"used":5,"limit":0,"unit":"usd"}`} {
		var amount ompAmount
		require.NoError(t, json.Unmarshal([]byte(raw), &amount))
		_, ok := amount.usedPercent()
		require.False(t, ok, raw)
	}
}

func TestOmpAliasesShareTheExistingCard(t *testing.T) {
	copilot := `{"provider":"github-copilot","limits":[{"id":"copilot:premium","label":"Premium Requests","scope":{"tier":"business"},"amount":{"used":30,"limit":300,"unit":"requests"}}]}`
	doc := ompDoc(copilot, ompSimple("opencode-go", "", "0.3"))
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)

	card := ompCard(t, report, "copilot")
	require.Equal(t, "business", card.Plan, "Copilot's tier is its plan")
	require.False(t, card.Windows[0].Scoped)
	require.InDelta(t, 10, card.Windows[0].UtilizationPct, 0.001)
	require.NotNil(t, ompCard(t, report, "opencodego"))
}

func TestOmpUpdatesQuotaAndKeepsCodexbarDetails(t *testing.T) {
	codexbar := map[string][]byte{"codex": []byte(ompCodexbarCodex)}
	doc := ompDoc(ompCodexReport)
	card := ompCard(t, ompPlugin(t, nil, codexbar, &doc).pollOnce(context.Background(), 0), "codex")
	require.Equal(t, sourceOmp, card.Source)
	require.Equal(t, "pro", card.Plan)
	require.InDelta(t, 14, card.Windows[0].UtilizationPct, 0.001)
	require.Nil(t, card.PacePrime, "codexbar's pace described the replaced windows")
	require.NotNil(t, card.ResetCredits)
	require.Equal(t, 2, *card.ResetCredits.AvailableCount)

	doc = ompDoc(strings.ReplaceAll(ompCodexReport, "dev@example.com", "other@example.com"))
	card = ompCard(t, ompPlugin(t, nil, codexbar, &doc).pollOnce(context.Background(), 0), "codex")
	require.Nil(t, card.ResetCredits, "another account's credits must not be shown")
}

func TestOmpEmptyReportKeepsTheExistingCard(t *testing.T) {
	doc := ompDoc(`{"provider":"openai-codex","limits":[]}`, `{"provider":"zai","limits":[{"id":"zai:x","label":"Unlimited","amount":{"unit":"requests"}}]}`)
	report := ompPlugin(t, nil, map[string][]byte{"codex": []byte(ompCodexbarCodex)}, &doc).pollOnce(context.Background(), 0)
	card := ompCard(t, report, "codex")
	require.Equal(t, "oauth", card.Source)
	require.InDelta(t, 61, card.Windows[0].UtilizationPct, 0.001)
	require.Nil(t, ompCard(t, report, "zai"))
}

func TestOmpKeepsEveryAccountAndTheirNamesPrivate(t *testing.T) {
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "1"), ompSimple("anthropic", "b@example.com", "0.1"))
	p := ompPlugin(t, nil, nil, &doc)
	report := p.pollOnce(context.Background(), 0)
	card := ompCard(t, report, "claude")
	require.Len(t, card.Windows, 2)
	require.Equal(t, []int{1, 2}, []int{card.Windows[0].Account, card.Windows[1].Account})
	require.InDelta(t, 100, card.Windows[0].UtilizationPct, 0.001)
	require.InDelta(t, 10, card.Windows[1].UtilizationPct, 0.001)

	read := func(key string) string {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(key, ""))
		require.NoError(t, err)
		return string(resp.Body)
	}
	require.Contains(t, read(webhookKeyProviders), `"accounts":["a@example.com","b@example.com"]`)
	require.NotContains(t, read(webhookKeyOverview), "example.com", "the overview webhook is not authenticated")

	content := providerUsageProjection(report, ompNow, ompNow, "w")
	body, err := json.Marshal(content)
	require.NoError(t, err)
	require.NotContains(t, string(body), "example.com")
	require.Contains(t, string(body), "Account 2 · 5-hour")
	record := content["providers"].([]any)[0].(map[string]any)
	require.Equal(t, "available", record["availability_state"], "the second account still has quota")
	require.NotContains(t, record, "reason")

	doc = ompDoc(ompSimple("anthropic", "a@example.com", "1"), ompSimple("anthropic", "b@example.com", "1"))
	record = providerUsageProjection(p.pollOnce(context.Background(), 0), ompNow, ompNow, "w")["providers"].([]any)[0].(map[string]any)
	require.Equal(t, "quota_exhausted", record["availability_state"])
}

func TestOmpDistinguishesOrganizationsOnOneLogin(t *testing.T) {
	personal := strings.Replace(ompSimple("anthropic", "a@example.com", "0.1"), `"email"`, `"orgName":"Personal","email"`, 1)
	team := strings.Replace(ompSimple("anthropic", "a@example.com", "0.2"), `"email"`, `"orgName":"Team","email"`, 1)
	var reports []ompReport
	require.NoError(t, json.Unmarshal([]byte("["+personal+","+team+"]"), &reports))
	require.Equal(t, []string{"a@example.com", "a@example.com · Team"}, ompProviderCards(reports, ompNow)[0].ompAccounts)
}

func TestOmpFailuresKeepOtherReadings(t *testing.T) {
	doc := ompDoc(ompCodexReport, ompSimple("zai", "", "0.25"))
	codexbar := map[string][]byte{"codex": []byte(ompCodexbarCodex)}
	p := ompPlugin(t, nil, codexbar, &doc)
	p.pollOnce(context.Background(), 0)

	doc = nil
	report := p.pollOnce(context.Background(), 0)
	require.False(t, report.OmpUsage.Installed)
	require.Equal(t, stageFetch, report.OmpUsage.Stage)
	require.Contains(t, report.OmpUsage.Error, "usage endpoint unreachable")
	require.Equal(t, "oauth", ompCard(t, report, "codex").Source, "codexbar's fresh reading takes over")
	require.InDelta(t, 25, ompCard(t, report, "zai").Windows[0].UtilizationPct, 0.001, "omp-only usage is retained")
	require.True(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "zai" }))

	doc = []byte("Update available")
	report = p.pollOnce(context.Background(), 0)
	require.Contains(t, report.OmpUsage.Error, "parsing omp usage output")
}

func TestOmpSignedOutAccountsLeaveTheirCards(t *testing.T) {
	failing := map[string][]byte{"claude": []byte(`[{"provider":"claude","error":{"message":"not signed in"}}]`)}
	pending := []byte(strings.Replace(string(ompDoc()), `"accountsWithoutUsage":[]`, `"accountsWithoutUsage":[{"provider":"anthropic","type":"oauth"}]`, 1))
	for name, tc := range map[string]struct {
		codexbar map[string][]byte
		next     []byte
		cfg      map[string]any
		kept     bool
	}{
		"signed out, codexbar failing for the provider": {codexbar: failing, next: ompDoc()},
		"signed out, codexbar missing":                  {next: ompDoc()},
		"signed in but unreadable":                      {next: pending, kept: true},
		"omp failing":                                   {codexbar: failing, kept: true},
		"source turned off":                             {codexbar: failing, next: ompDoc(), cfg: map[string]any{"omp_usage_enabled": "off"}},
		"provider paused while omp fails":               {cfg: map[string]any{"disabled_providers": "claude"}},
		"provider not allowed while omp fails":          {cfg: map[string]any{"codexbar_providers": "codex"}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(ompClaudeReport)
			p := ompPlugin(t, nil, tc.codexbar, &doc)
			require.NotNil(t, ompCard(t, p.pollOnce(context.Background(), 0), "claude"))

			doc = tc.next
			next := ompPlugin(t, tc.cfg, tc.codexbar, &doc)
			next.snapshot = p.snapshot
			for range 2 { // a retained card must not outlive its reason on later polls
				report := next.pollOnce(context.Background(), 0)
				require.Equal(t, tc.kept, ompCard(t, report, "claude") != nil)
				if tc.kept {
					require.True(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "claude" }))
				}
			}
		})
	}
}

func TestOmpReplacesACodexbarFailure(t *testing.T) {
	doc := ompDoc(ompCodexReport)
	report := ompPlugin(t, nil, map[string][]byte{
		"codex":  []byte(`[{"provider":"codex","error":{"message":"not signed in"}}]`),
		"claude": []byte(`[{"provider":"claude","error":{"message":"not signed in"}}]`),
	}, &doc).pollOnce(context.Background(), 0)
	require.NotNil(t, ompCard(t, report, "codex"))
	require.False(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "codex" }))
	require.True(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "claude" }))
}

func TestOmpRespectsProviderSettings(t *testing.T) {
	doc := ompDoc(ompCodexReport, ompClaudeReport, ompSimple("opencode-go", "", "0.3"))
	poll := func(cfg map[string]any) *AllProvidersReport {
		return ompPlugin(t, cfg, nil, &doc).pollOnce(context.Background(), 0)
	}

	off := poll(map[string]any{"omp_usage_enabled": "off"})
	require.Nil(t, off.OmpUsage)
	require.Empty(t, off.Providers)

	require.Nil(t, ompCard(t, poll(map[string]any{"disabled_providers": "claude"}), "claude"))

	allowlisted := poll(map[string]any{"codexbar_providers": "codex"})
	require.NotNil(t, ompCard(t, allowlisted, "codex"))
	require.Nil(t, ompCard(t, allowlisted, "claude"))
	require.Contains(t, allowlisted.DetectedProviders, detectedProvider{Provider: "claude", Via: "usage"}, "still offered in Settings")

	require.Nil(t, ompCard(t, poll(map[string]any{"opencodego_login": "auth_json"}), "opencodego"), "a pinned login is not overridden")
}

func TestOmpNeverOverridesCursor(t *testing.T) {
	cards := ompProviderCards([]ompReport{{Provider: "cursor", Limits: []ompLimit{
		{ID: "cursor:usd:individual-auto", Amount: ompAmount{UsedFraction: new(float64)}},
		{ID: "cursor:usd:individual-plan", Amount: ompAmount{UsedFraction: new(float64)}},
	}}}, ompNow)
	require.Equal(t, "Auto Usage", cards[0].Windows[0].Label)
	require.True(t, cards[0].Windows[0].Scoped)
	require.Equal(t, "Total Usage", cards[0].Windows[1].Label)

	merge := func(report AllProvidersReport) []ProviderUsage {
		report.mergeOmp(nil, &ompResult{cards: cards})
		return report.Providers
	}
	require.Len(t, merge(AllProvidersReport{}), 1, "fills in when Cursor has no usage")
	require.Empty(t, merge(AllProvidersReport{cursorVerificationFailed: true}), "a failed team is never replaced by account usage")
	require.Equal(t, "web", merge(AllProvidersReport{Providers: []ProviderUsage{{Provider: "cursor", Source: "web"}}})[0].Source)
}

func TestOmpMissingFromPath(t *testing.T) {
	doc := ompDoc(ompCodexReport)
	report := ompPlugin(t, map[string]any{"omp_usage_command": ""}, nil, &doc).pollOnce(context.Background(), 0)
	require.Equal(t, stageResolve, report.OmpUsage.Stage)
	require.Contains(t, report.OmpUsage.Hint, "CLI path")
}
