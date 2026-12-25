package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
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

// ompSimple is one account's report. Like omp, it names the stored credential.
func ompSimple(provider, email, fraction string) string {
	credential := ""
	if email != "" {
		credential = fmt.Sprintf(`"credentialId":%d,`, crc32.ChecksumIEEE([]byte(provider+email)))
	}
	return `{"provider":"` + provider + `","fetchedAt":1798113600000,"metadata":{` + credential + `"email":"` + email + `"},"limits":[
	  {"id":"` + provider + `:5h","label":"5 Hour","scope":{"provider":"` + provider + `"},"window":{"id":"5h","label":"5 Hour","durationMs":18000000,"resetsAt":1798124400000},"amount":{"usedFraction":` + fraction + `,"unit":"percent"}}]}`
}

var credentialPattern = regexp.MustCompile(`"credentialId":\d+,`)

func ompWithCredential(report, credential string) string {
	return credentialPattern.ReplaceAllString(report, credential)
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

	doc = ompDoc(ompSimple("xai-oauth", "", "0.7"))
	require.NotNil(t, ompCard(t, ompPlugin(t, map[string]any{"codexbar_providers": "grok"}, nil, &doc).pollOnce(context.Background(), 0), "grok"))
	require.Empty(t, ompPlugin(t, map[string]any{"disabled_providers": "grok"}, nil, &doc).pollOnce(context.Background(), 0).Providers)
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
	doc := ompDoc(personal, team)
	card := ompCard(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "claude")
	require.Equal(t, []string{"a@example.com · Personal", "a@example.com · Team"}, card.accountNames)
}

// ompUnreadDoc lists accounts omp is signed in to but could not read.
func ompUnreadDoc(accounts string, reports ...string) []byte {
	return []byte(strings.Replace(string(ompDoc(reports...)), `"accountsWithoutUsage":[]`, `"accountsWithoutUsage":[`+accounts+`]`, 1))
}

func ompRecord(t *testing.T, report *AllProvidersReport, id string) (record map[string]any, partial bool) {
	t.Helper()
	content := providerUsageProjection(report, ompNow, ompNow, "w")
	for _, entry := range content["providers"].([]any) {
		if entry := entry.(map[string]any); entry["provider_id"] == id {
			record = entry
		}
	}
	require.NotNil(t, record)
	return record, content["partial"].(bool)
}

func TestOmpFailureOutputIsNeverPublished(t *testing.T) {
	t.Setenv(helperEnv, "stderr-exit")
	_, exitErr := exec.Command(os.Args[0]).Output()
	require.Contains(t, withStderr(exitErr).Error(), "config file is corrupt")
	for _, failing := range []string{"--version", "usage"} {
		doc := ompDoc()
		p := ompPlugin(t, nil, nil, &doc)
		run := p.run
		p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "omp" && args[0] == failing {
				return nil, withStderr(exitErr)
			}
			return run(ctx, name, args...)
		}
		var logged bytes.Buffer
		log.SetOutput(&logged)
		resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyOverview, ""))
		log.SetOutput(os.Stderr)
		require.NoError(t, err)
		require.Contains(t, string(resp.Body), "exit status 3")
		require.Contains(t, logged.String(), "exit status 3")
		require.NotContains(t, string(resp.Body)+logged.String(), "config file is corrupt")
	}
}

func TestOmpDoesNotWaitForACodexbarDownload(t *testing.T) {
	doc := ompDoc(ompClaudeReport)
	p := ompPlugin(t, map[string]any{"codexbar_command": ""}, nil, &doc)
	p.dl.fetch = func(ctx context.Context, _ string) (io.ReadCloser, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	run := p.run
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return run(ctx, name, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	require.NotNil(t, ompCard(t, p.pollOnce(ctx, 0), "claude"))
}

func TestOmpRetainsReadingsPerAccount(t *testing.T) {
	a, b := ompSimple("anthropic", "a@example.com", "0.9"), ompSimple("anthropic", "b@example.com", "0.1")
	const unreadB = `{"provider":"anthropic","type":"oauth","email":"b@example.com"}`
	emptyB := b[:strings.Index(b, `"limits"`)] + `"limits":[]}`
	b = ompAt(b, time.Minute)
	for name, tc := range map[string]struct {
		next   []byte
		names  []string
		shown  []float64
		unread bool
	}{
		"both read, other order":      {next: ompDoc(b, a), names: []string{"a@example.com", "b@example.com"}, shown: []float64{90, 10}},
		"A signed out, B unreadable":  {next: ompUnreadDoc(unreadB), shown: []float64{10}, unread: true},
		"A read, B unreadable":        {next: ompUnreadDoc(unreadB, a), names: []string{"a@example.com", "b@example.com"}, shown: []float64{90, 10}, unread: true},
		"A read, B reports no limits": {next: ompDoc(a, emptyB), names: []string{"a@example.com", "b@example.com"}, shown: []float64{90}, unread: true},
		"A read, B signed out":        {next: ompDoc(a), shown: []float64{90}},
		"omp failing":                 {names: []string{"a@example.com", "b@example.com"}, shown: []float64{90, 10}, unread: true},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(a, b)
			p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte("[]")}, &doc)
			p.pollOnce(context.Background(), 0)
			doc = tc.next
			for range 2 {
				report := p.pollOnce(context.Background(), 0)
				card := ompCard(t, report, "claude")
				require.Equal(t, tc.names, card.accountNames)
				require.Equal(t, tc.shown, ompShown(card))
				_, partial := ompRecord(t, report, "claude")
				require.Equal(t, tc.unread, partial)
			}
		})
	}
}

func TestOmpUnknownAccountsWithholdExhaustion(t *testing.T) {
	spent := ompSimple("anthropic", "a@example.com", "1")
	doc := ompUnreadDoc(`{"provider":"anthropic","type":"oauth","email":"b@example.com"}`, spent)
	report := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte("[]")}, &doc).pollOnce(context.Background(), 0)
	record, partial := ompRecord(t, report, "claude")
	require.Equal(t, "available", record["availability_state"])
	require.NotContains(t, record, "reason")
	require.True(t, partial)
	require.Equal(t, "omp could not read 1 of 2 accounts.", ompCard(t, report, "claude").DetailWarning)

	// A key billed by use has no quota, but can still work. It is not listed.
	doc = ompUnreadDoc(`{"provider":"anthropic","type":"api_key"}`, spent)
	report = ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte("[]")}, &doc).pollOnce(context.Background(), 0)
	record, partial = ompRecord(t, report, "claude")
	require.Equal(t, "available", record["availability_state"])
	require.False(t, partial)
	require.Empty(t, ompCard(t, report, "claude").accountNames)

	// The same without a reading from omp, also once omp fails.
	doc = ompUnreadDoc(`{"provider":"anthropic","type":"api_key"}`)
	p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 100)}, &doc)
	for i := range 3 {
		report = p.pollOnce(context.Background(), 0)
		record, partial = ompRecord(t, report, "claude")
		require.Equal(t, "available", record["availability_state"])
		require.Equal(t, i > 0, partial, "only a failed omp run is reported")
		doc = nil
	}
	doc = ompUnreadDoc(`{"provider":"anthropic","type":"api_key"}`)
	require.Empty(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0).DetectedProviders)
}

func TestOmpStaleAccountDoesNotHideAFreshOne(t *testing.T) {
	old := strings.Replace(ompSimple("anthropic", "b@example.com", "1"), "1798113600000", "1798070400000", 1) // 12 hours earlier
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "0.5"), old)
	record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "claude")
	require.Equal(t, "available", record["availability_state"])
	require.Equal(t, false, record["stale"])
	windows := record["windows"].([]any)
	require.Equal(t, "available", windows[0].(map[string]any)["availability_state"])
	require.Equal(t, "telemetry_stale", windows[1].(map[string]any)["availability_state"])
}

func TestOmpComparesCodexAccountIDs(t *testing.T) {
	codexbar := map[string][]byte{"codex": []byte(strings.Replace(ompCodexbarCodex, `"accountEmail"`, `"identity":{"accountID":"workspace-a"},"accountEmail"`, 1))}
	for id, kept := range map[string]bool{"workspace-a": true, "workspace-b": false} {
		doc := ompDoc(strings.Replace(ompCodexReport, `"metadata":{`, `"metadata":{"accountId":"`+id+`",`, 1))
		card := ompCard(t, ompPlugin(t, nil, codexbar, &doc).pollOnce(context.Background(), 0), "codex")
		require.Equal(t, kept, card.ResetCredits != nil, id)
	}
}

func TestOmpKeepsCodexbarDetailsThroughATransientFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		entry string
		email string
		kept  bool
	}{
		"transient failure":        {entry: `[{"provider":"codex","error":{"kind":"provider","message":"service unavailable"}}]`, email: "dev@example.com", kept: true},
		"signed out of CodexBar":   {entry: `[{"provider":"codex","error":{"message":"not signed in"}}]`, email: "dev@example.com"},
		"omp switched its account": {entry: `[{"provider":"codex","error":{"kind":"provider","message":"service unavailable"}}]`, email: "other@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			codexbar := map[string][]byte{"codex": []byte(ompCodexbarCodex)}
			doc := ompDoc(ompCodexReport)
			p := ompPlugin(t, nil, codexbar, &doc)
			p.pollOnce(context.Background(), 0)
			codexbar["codex"] = []byte(tc.entry)
			doc = ompDoc(strings.Replace(strings.Replace(ompCodexReport, "dev@example.com", tc.email, 1), "0.14", "0.2", 1))
			for range 2 {
				report := p.pollOnce(context.Background(), 0)
				card := ompCard(t, report, "codex")
				require.InDelta(t, 20, card.Windows[0].UtilizationPct, 0.001, "omp's reading is current")
				require.Equal(t, tc.kept, card.ResetCredits != nil)
				require.Equal(t, tc.kept, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "codex" }))
			}
		})
	}
}

func TestOmpVerdictDecidesExhaustion(t *testing.T) {
	limit := func(id, scope, fraction, status string) string {
		return `{"id":"` + id + `","label":"` + id + `","scope":{` + scope + `},"amount":{"usedFraction":` + fraction + `},"status":"` + status + `"}`
	}
	for name, tc := range map[string]struct {
		provider, id, limits, state string
	}{
		"codex paid overage": {"openai-codex", "codex", limit("openai-codex:primary", ``, "1", "warning"), "available"},
		"codex spent":        {"openai-codex", "codex", limit("openai-codex:primary", ``, "1", "exhausted"), "quota_exhausted"},
		// CodexBar's card and `omp usage` both leave Spark out of the account's state.
		"codex spent, spark left":               {"openai-codex", "codex", limit("openai-codex:primary", `"shared":true`, "1", "exhausted") + "," + limit("openai-codex:spark:primary", `"shared":true,"modelId":"spark"`, "0.5", "ok"), "quota_exhausted"},
		"codex cap beside a plan":               {"openai-codex", "codex", limit("openai-codex:primary", ``, "0.1", "ok") + "," + limit("openai-codex:spend-cap", `"tier":"credits"`, "1", "exhausted"), "available"},
		"codex cap on its own":                  {"openai-codex", "codex", limit("openai-codex:spend-cap", `"tier":"credits"`, "0.9", "exhausted"), "quota_exhausted"},
		"devin daily quota":                     {"devin", "devin", limit("devin:quota:daily", `"tier":"Free"`, "1", "exhausted"), "quota_exhausted"},
		"devin flex credits":                    {"devin", "devin", limit("devin:quota:daily", `"tier":"Pro"`, "0.1", "ok") + "," + limit("devin:credits:flex", `"tier":"Pro"`, "1", "exhausted"), "available"},
		"cursor on-demand":                      {"cursor", "cursor", limit("cursor:usd:individual-overall", ``, "0.2", "ok") + "," + limit("cursor:usd:individual-ondemand", ``, "1", "exhausted"), "available"},
		"cursor requests per model":             {"cursor", "cursor", limit("cursor:usd:individual-overall", ``, "0.2", "ok") + "," + limit("cursor:requests:gpt-4", ``, "1", "exhausted"), "available"},
		"cursor older plan":                     {"cursor", "cursor", limit("cursor:usd:planusage", ``, "1", "exhausted"), "quota_exhausted"},
		"neuralwatt spent credits":              {"neuralwatt", "neuralwatt", limit("neuralwatt:subscription", ``, "0.25", "ok") + "," + limit("neuralwatt:credits", ``, "1", "exhausted"), "available"},
		"neuralwatt all spent":                  {"neuralwatt", "neuralwatt", limit("neuralwatt:subscription", ``, "1", "exhausted") + "," + limit("neuralwatt:credits", ``, "1", "exhausted"), "quota_exhausted"},
		"cursor older plan beside split quotas": {"cursor", "cursor", limit("cursor:usd:planusage", ``, "1", "exhausted") + "," + limit("cursor:usd:individual-auto", ``, "0.2", "ok") + "," + limit("cursor:usd:individual-api", ``, "0.1", "ok"), "available"},
		"kimi purchased quota":                  {"kimi-code", "kimi", `{"id":"kimi-code:0","label":"Weekly","window":{"id":"7d"},"amount":{"usedFraction":0.28},"status":"ok"},{"id":"kimi-code:1","label":"Total quota","window":{"id":"30d"},"scope":{"shared":true},"amount":{"usedFraction":1},"status":"exhausted"}`, "available"},
		"kimi weekly quota":                     {"kimi-code-global", "kimi", `{"id":"kimi-code-global:0","label":"Weekly","window":{"id":"7d"},"amount":{"usedFraction":1},"status":"exhausted"}`, "quota_exhausted"},
		"grok product":                          {"xai-oauth", "grok", limit("xai-oauth:credits:1w", ``, "0.2", "ok") + "," + limit("xai-oauth:product:api:1w", ``, "1", "exhausted"), "available"},
		"grok credits spent":                    {"xai-oauth", "grok", limit("xai-oauth:credits:1w", ``, "1", "exhausted"), "quota_exhausted"},
		"grok on-demand headroom":               {"xai-oauth", "grok", limit("xai-oauth:credits:1w", ``, "1", "exhausted") + "," + limit("xai-oauth:on-demand", ``, "0.5", "ok"), "available"},
		"claude extra usage":                    {"anthropic", "claude", limit("anthropic:5h", ``, "0.2", "ok") + "," + limit("anthropic:extra", ``, "1", "exhausted"), "available"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(`{"provider":"` + tc.provider + `","fetchedAt":1798113600000,"limits":[` + tc.limits + `]}`)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), tc.id)
			require.Equal(t, tc.state, record["availability_state"])
		})
	}
}

// ompAt moves a report's reading time.
func ompAt(report string, age time.Duration) string {
	return strings.Replace(report, `"fetchedAt":1798113600000`, fmt.Sprintf(`"fetchedAt":%d`, ompNow.Add(-age).UnixMilli()), 1)
}

func ompCodexbar(provider, email string, used int) []byte {
	return fmt.Appendf(nil, `[{"provider":%q,"source":"oauth","usage":{"primary":{"resetsAt":"2026-12-24T15:00:00Z","usedPercent":%d,"windowMinutes":300},"accountEmail":%q,"loginMethod":"plus","updatedAt":"2026-12-24T11:59:00Z"}}]`, provider, used, email)
}

func ompShown(card *ProviderUsage) (shown []float64) {
	for _, window := range card.Windows {
		shown = append(shown, math.Round(window.UtilizationPct))
	}
	return shown
}

const ompUnreadLogin = `{"provider":"anthropic","type":"oauth","email":"%s"}`

func TestOmpNeverMixesTheTwoSourcesQuota(t *testing.T) {
	only := map[string]any{"codexbar_providers": "claude"}
	a, b := ompSimple("anthropic", "a@example.com", "1"), ompSimple("anthropic", "b@example.com", "0.2")
	const noLimits = `{"provider":"anthropic","fetchedAt":1798113600000,"metadata":{"email":"a@example.com"},"limits":[]}`
	spentB := ompSimple("anthropic", "b@example.com", "1")
	for name, tc := range map[string]struct {
		omp     []byte
		used    int // CodexBar's reading of a@example.com
		source  string
		shown   []float64
		state   string
		partial bool
	}{
		"current omp reading":             {ompDoc(ompAt(a, 5*time.Minute)), 61, "omp", []float64{100}, "quota_exhausted", false},
		"only an old omp reading":         {ompDoc(ompAt(a, 12*time.Hour)), 61, "oauth", []float64{61}, "available", true},
		"spent, old omp reading":          {ompDoc(ompAt(a, 12*time.Hour)), 100, "oauth", []float64{100}, "available", true},
		"one of two old":                  {ompDoc(ompAt(a, 12*time.Hour), b), 61, "omp", []float64{100, 20}, "available", true},
		"one unread, the other spent":     {ompDoc(ompAt(a, 11*time.Minute), spentB), 61, "omp", []float64{100, 100}, "available", true},
		"one without limits, other spent": {ompDoc(noLimits, spentB), 40, "omp", []float64{100}, "available", true},
	} {
		t.Run(name, func(t *testing.T) {
			codexbar := map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", tc.used)}
			doc := tc.omp
			p := ompPlugin(t, only, codexbar, &doc)
			report := p.pollOnce(context.Background(), 0)
			require.Equal(t, tc.source, ompCard(t, report, "claude").Source)
			require.Equal(t, tc.shown, ompShown(ompCard(t, report, "claude")))
			record, partial := ompRecord(t, report, "claude")
			require.Equal(t, tc.state, record["availability_state"])
			require.Equal(t, tc.partial, partial)

			// CodexBar's reading never becomes an omp account's.
			codexbar["claude"], doc = []byte("[]"), nil
			for _, window := range p.pollOnce(context.Background(), 0).ompAccounts["claude"][0].windows {
				require.InDelta(t, 100, window.UtilizationPct, 0.001)
			}
		})
	}
}

func TestOmpHistorySurvivesACodexbarFallback(t *testing.T) {
	only := map[string]any{"codexbar_providers": "claude"}
	unread := func(email string) string { return fmt.Sprintf(ompUnreadLogin, email) }

	// Two known accounts, one read by CodexBar and spent. The other is unknown.
	doc := ompUnreadDoc(unread("a@example.com") + "," + unread("b@example.com"))
	report := ompPlugin(t, only, map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 100)}, &doc).pollOnce(context.Background(), 0)
	record, partial := ompRecord(t, report, "claude")
	require.Equal(t, "available", record["availability_state"])
	require.True(t, partial)

	// The same holds when CodexBar's account is not one of omp's.
	report = ompPlugin(t, only, map[string][]byte{"claude": ompCodexbar("claude", "c@example.com", 100)}, &doc).pollOnce(context.Background(), 0)
	record, partial = ompRecord(t, report, "claude")
	require.Equal(t, "available", record["availability_state"])
	require.True(t, partial)

	// B's reading outlives an omp outage during which CodexBar showed A.
	a, b := ompSimple("anthropic", "a@example.com", "0.1"), ompSimple("anthropic", "b@example.com", "0.7")
	codexbar := map[string][]byte{"claude": []byte("[]")}
	doc = ompDoc(ompAt(a, 5*time.Minute), ompAt(b, 5*time.Minute))
	p := ompPlugin(t, only, codexbar, &doc)
	p.pollOnce(context.Background(), 0)
	doc, codexbar["claude"] = nil, ompCodexbar("claude", "a@example.com", 15)
	require.Equal(t, []float64{15}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "claude")))
	doc = ompUnreadDoc(unread("b@example.com"), a)
	require.Equal(t, []float64{10, 70}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "claude")))
	doc = ompDoc(a)
	require.Equal(t, []float64{10}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "claude")))

	// A CodexBar reading older than omp's last one replaces nothing.
	doc = ompDoc(a, b)
	p.pollOnce(context.Background(), 0)
	doc = nil
	report = p.pollOnce(context.Background(), 0)
	require.Equal(t, []float64{10, 70}, ompShown(ompCard(t, report, "claude")))
	_, partial = ompRecord(t, report, "claude")
	require.True(t, partial)
}

func TestOmpAnonymousCodexbarCardIsNotAttributed(t *testing.T) {
	only := map[string]any{"codexbar_providers": "copilot"}
	login := func(user, fraction string) string {
		return `{"provider":"github-copilot","fetchedAt":1798113600000,"metadata":{"accountId":"` + user + `"},"limits":[{"id":"copilot:premium","label":"Premium Requests","amount":{"usedFraction":` + fraction + `}}]}`
	}
	codexbar := map[string][]byte{"copilot": ompCodexbar("copilot", "", 100)}
	doc := ompDoc(ompAt(login("a", "0.1"), 11*time.Minute))
	p := ompPlugin(t, only, codexbar, &doc)
	report := p.pollOnce(context.Background(), 0)
	require.Equal(t, []float64{100}, ompShown(ompCard(t, report, "copilot")), "a fresh card still wins")
	record, partial := ompRecord(t, report, "copilot")
	require.Equal(t, "available", record["availability_state"])
	require.True(t, partial)

	codexbar["copilot"] = []byte(`[{"provider":"copilot","error":{"message":"service unavailable"}}]`)
	doc = ompUnreadDoc(`{"provider":"github-copilot","type":"oauth","accountId":"a"}`, login("b", "1"))
	report = p.pollOnce(context.Background(), 0)
	require.Equal(t, []float64{10, 100}, ompShown(ompCard(t, report, "copilot")))
	record, _ = ompRecord(t, report, "copilot")
	require.Equal(t, "available", record["availability_state"])
}

func TestOmpRestoredCodexbarCardCountsCurrentAccounts(t *testing.T) {
	for name, entry := range map[string]string{
		"codexbar failed":            `[{"provider":"claude","error":{"message":"service unavailable"}}]`,
		"codexbar dropped the login": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			codexbar := map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 100)}
			doc := ompDoc()
			p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, codexbar, &doc)
			record, _ := ompRecord(t, p.pollOnce(context.Background(), 0), "claude")
			require.Equal(t, "quota_exhausted", record["availability_state"])
			codexbar["claude"], doc = []byte(entry), ompUnreadDoc(fmt.Sprintf(ompUnreadLogin, "b@example.com"))
			report := p.pollOnce(context.Background(), 0)
			record, partial := ompRecord(t, report, "claude")
			require.True(t, partial)
			if entry == "[]" {
				require.Nil(t, ompCard(t, report, "claude"), "an omp failure does not bring back codexbar's card")
				return
			}
			require.Equal(t, "available", record["availability_state"])
		})
	}
}

func TestOmpReadingsDoNotCrossOrganizations(t *testing.T) {
	inOrg := func(org, report string) string {
		return strings.Replace(report, `"email"`, `"orgId":"`+org+`","email"`, 1)
	}
	login := fmt.Sprintf(ompUnreadLogin, "a@example.com")
	spent := ompSimple("anthropic", "a@example.com", "1")
	for name, tc := range map[string]struct{ first, unread string }{
		"organization login to plain login": {inOrg("org-1", spent), login},
		"plain login to organization login": {spent, inOrg("org-1", login)},
		"one organization to another":       {inOrg("org-1", spent), inOrg("org-2", login)},
	} {
		t.Run(name, func(t *testing.T) {
			other := ompSimple("anthropic", "b@example.com", "1")
			doc := ompDoc(tc.first, other)
			p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte("[]")}, &doc)
			p.pollOnce(context.Background(), 0)
			doc = ompUnreadDoc(tc.unread, other)
			report := p.pollOnce(context.Background(), 0)
			require.Equal(t, []float64{100}, ompShown(ompCard(t, report, "claude")))
			record, _ := ompRecord(t, report, "claude")
			require.Equal(t, "available", record["availability_state"])
		})
	}
}

func TestOmpDeploymentsOfOneProviderStayApart(t *testing.T) {
	mainland, global := ompSimple("kimi-code", "", "1"), ompSimple("kimi-code-global", "", "0.25")
	const unreadGlobal = `{"provider":"kimi-code-global","type":"api_key"}`
	poll := func(first, second []byte) *AllProvidersReport {
		doc := first
		p := ompPlugin(t, nil, nil, &doc)
		p.pollOnce(context.Background(), 0)
		doc = second
		return p.pollOnce(context.Background(), 0)
	}
	report := poll(ompDoc(mainland, global), ompUnreadDoc(unreadGlobal, mainland))
	require.Equal(t, []float64{100}, ompShown(ompCard(t, report, "kimi")), "a key has no identity to match its last reading")
	record, partial := ompRecord(t, report, "kimi")
	require.Equal(t, "available", record["availability_state"], "but it is a known account that may have quota")
	require.True(t, partial)
	require.Nil(t, ompCard(t, poll(ompDoc(mainland), ompUnreadDoc(unreadGlobal)), "kimi"))
}

func TestCodexbarPartialWindowsDoNotExhaustTheProvider(t *testing.T) {
	window := func(slot string, used int) string {
		return fmt.Sprintf(`%q:{"resetsAt":"2026-12-24T15:00:00Z","usedPercent":%d,"windowMinutes":10080}`, slot, used)
	}
	for name, tc := range map[string]struct{ provider, windows, state string }{
		"claude sonnet or opus": {"claude", window("primary", 10) + "," + window("tertiary", 100), "available"},
		"claude weekly":         {"claude", window("primary", 10) + "," + window("secondary", 100), "quota_exhausted"},
		"copilot chat":          {"copilot", window("secondary", 100), "available"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc()
			p := ompPlugin(t, map[string]any{"codexbar_providers": tc.provider, "omp_usage_enabled": "off"}, map[string][]byte{
				tc.provider: []byte(`[{"provider":"` + tc.provider + `","usage":{` + tc.windows + `,"updatedAt":"2026-12-24T11:59:00Z"}}]`),
			}, &doc)
			report := p.pollOnce(context.Background(), 0)
			record, _ := ompRecord(t, report, tc.provider)
			require.Equal(t, tc.state, record["availability_state"])
			for _, w := range ompCard(t, report, tc.provider).Windows {
				require.False(t, w.Scoped, "the headline percentage is unchanged")
			}
		})
	}
}

func TestOmpReadingSurvivesACodexbarCardWithoutQuota(t *testing.T) {
	doc := ompDoc(`{"provider":"github-copilot","fetchedAt":1798113600000,"metadata":{"accountId":"a"},"limits":[{"id":"copilot:premium","label":"Premium Requests","amount":{"usedFraction":1},"status":"exhausted"}]}`)
	codexbar := map[string][]byte{"copilot": []byte("[]")}
	p := ompPlugin(t, map[string]any{"codexbar_providers": "copilot"}, codexbar, &doc)
	p.pollOnce(context.Background(), 0)
	doc = nil
	codexbar["copilot"] = []byte(`[{"provider":"copilot","usage":{"copilotMeteredZeroCredits":true,"updatedAt":"2026-12-24T12:00:00Z"}}]`)
	report := p.pollOnce(context.Background(), 0)
	card := ompCard(t, report, "copilot")
	require.Equal(t, []float64{100}, ompShown(card))
	require.NotNil(t, card.CopilotCredits)
	record, partial := ompRecord(t, report, "copilot")
	require.Equal(t, "quota_exhausted", record["availability_state"])
	require.True(t, partial)
}

func TestOmpFailureMakesTheSnapshotPartial(t *testing.T) {
	var doc []byte
	poll := func(enabled string) bool {
		report := ompPlugin(t, map[string]any{"codexbar_providers": "claude", "omp_usage_enabled": enabled},
			map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 10)}, &doc).pollOnce(context.Background(), 0)
		_, partial := ompRecord(t, report, "claude")
		return partial
	}
	require.True(t, poll("on"))
	require.False(t, poll("off"))
}

func TestOmpAPIKeyDoesNotInheritALogin(t *testing.T) {
	const key = `{"provider":%q,"type":"api_key"}`
	doc := ompDoc(ompClaudeReport, ompSimple("zai", "", "0.4"))
	p := ompPlugin(t, nil, nil, &doc)
	p.pollOnce(context.Background(), 0)
	doc = ompUnreadDoc(fmt.Sprintf(key+","+key, "anthropic", "zai"))
	report := p.pollOnce(context.Background(), 0)
	require.Nil(t, ompCard(t, report, "claude"), "the login was signed out")
	require.False(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "claude" }), "an Anthropic key has no quota")
	require.Nil(t, ompCard(t, report, "zai"), "it could be a different key")
	require.True(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "zai" }))
}

func TestOmpReportStandsAsItIs(t *testing.T) {
	// The key behind one stored login can change, and a report can lose limits
	// that a saved reset cleared.
	const old, empty = `"limits":[{"label":"Limit","amount":{"usedFraction":0.2}}]`, `"limits":[]`
	for name, metadata := range map[string]string{
		"anonymous":   `"credentialId":1`,
		"one user":    `"credentialId":1,"email":"a@example.com"`,
		"one project": `"credentialId":1,"projectId":"p","username":"%s"`,
		"no login id": `"email":"a@example.com"`,
	} {
		for _, provider := range []string{"extension", "anthropic", "litellm"} {
			report := func(limits, user string, age time.Duration) []byte {
				return ompDoc(ompAt(`{"provider":"`+provider+`","fetchedAt":1798113600000,"metadata":{`+strings.Replace(metadata, "%s", user, 1)+`},`+limits+`}`, age))
			}
			for limits, want := range map[string][]float64{old: {20}, empty: nil} {
				doc := report(strings.Replace(old, "0.2", "1", 1), "a", time.Minute)
				p := ompPlugin(t, nil, nil, &doc)
				p.pollOnce(context.Background(), 0)
				doc = report(limits, "b", time.Hour)
				for range 2 {
					card := ompCard(t, p.pollOnce(context.Background(), 0), ompProviderID(provider))
					if want == nil {
						require.Nil(t, card, name)
					} else {
						require.Equal(t, want, ompShown(card), name)
					}
				}
			}
		}
	}

	doc := ompDoc(strings.Replace(ompSimple("github-copilot", "", "1"), `"email":""`, `"credentialId":7`, 1))
	p := ompPlugin(t, nil, nil, &doc)
	p.pollOnce(context.Background(), 0)
	doc = ompUnreadDoc(`{"provider":"github-copilot","type":"api_key"}`)
	require.Nil(t, ompCard(t, p.pollOnce(context.Background(), 0), "copilot"), "a key does not inherit an unnamed login")
}

func TestOmpKeepsDetailsWithinAnOrganization(t *testing.T) {
	for organization, kept := range map[string]bool{"Example Org": true, "example org": true, "Another Org": false, "": true} {
		codexbar := map[string][]byte{"codex": []byte(strings.Replace(ompCodexbarCodex, `"accountEmail"`, `"accountOrganization":"`+organization+`","accountEmail"`, 1))}
		doc := ompDoc(ompCodexReport)
		card := ompCard(t, ompPlugin(t, nil, codexbar, &doc).pollOnce(context.Background(), 0), "codex")
		require.Equal(t, kept, card.ResetCredits != nil, organization)
	}
}

func TestOmpSameAccount(t *testing.T) {
	login := ompIdentity{provider: "anthropic", email: "a@x", accountID: "1", orgID: "o", orgName: "Team", credentialID: "7"}
	with := func(change func(*ompIdentity)) ompIdentity {
		other := login
		change(&other)
		return other
	}
	for name, tc := range map[string]struct {
		other ompIdentity
		same  bool
	}{
		"itself":                          {login, true},
		"stored login without the row id": {with(func(i *ompIdentity) { i.credentialID, i.email = "", "A@x" }), true},
		"same login, name not looked up":  {with(func(i *ompIdentity) { i.email = "" }), true},
		"another row for the same user":   {with(func(i *ompIdentity) { i.credentialID = "8" }), false},
		"another provider":                {with(func(i *ompIdentity) { i.provider = "x" }), false},
		"another organization":            {with(func(i *ompIdentity) { i.orgID = "p" }), false},
		"ids are case-sensitive":          {with(func(i *ompIdentity) { i.orgID = "O" }), false},
		"no organization":                 {with(func(i *ompIdentity) { i.orgID, i.orgName = "", "" }), false},
		"another organization name":       {with(func(i *ompIdentity) { i.orgName = "Personal" }), false},
		"another member":                  {with(func(i *ompIdentity) { i.email = "b@x" }), false},
		"unnamed member":                  {with(func(i *ompIdentity) { i.credentialID, i.email = "", "" }), false},
		"nothing in common":               {ompIdentity{provider: "anthropic", orgID: "o", orgName: "Team"}, false},
	} {
		require.Equal(t, tc.same, login.same(tc.other), name)
		require.Equal(t, tc.same, tc.other.same(login), name)
	}
	require.False(t, ompIdentity{provider: "zai"}.same(ompIdentity{provider: "zai"}), "unnamed keys")
	seat := ompIdentity{provider: "openai-codex", accountID: "workspace", orgID: "workspace"}
	require.False(t, seat.same(seat), "team members share the workspace id")
	github := ompIdentity{provider: "github-copilot", accountID: "octocat"}
	require.True(t, github.same(github))
	require.True(t, github.same(ompIdentity{provider: "github-copilot", accountID: "OctoCat"}), "GitHub logins are not case-sensitive")
	unclear := github
	unclear.unclear = true
	require.False(t, unclear.same(github))
}

func TestOmpReadingKeepsItsLoginAcrossAnUnreadPoll(t *testing.T) {
	key := func(credential, fraction string) string {
		return ompWithCredential(ompSimple("litellm", "a@example.com", fraction), `"credentialId":`+credential+`,`)
	}
	doc := ompDoc(key("1", "1"))
	p := ompPlugin(t, nil, nil, &doc)
	p.pollOnce(context.Background(), 0)
	doc = ompUnreadDoc(`{"provider":"litellm","type":"oauth","email":"a@example.com"}`)
	require.Equal(t, []float64{100}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "litellm")))
	doc = ompDoc(ompAt(key("2", "0.2"), time.Hour))
	require.Equal(t, []float64{20}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "litellm")))
}

func TestOmpExtensionTextStaysBehindSignIn(t *testing.T) {
	doc := ompDoc(`{"provider":"gemini","fetchedAt":1798113600000,"metadata":{"username":"octo-login","planType":"Acme的 plan"},"limits":[
	  {"id":"octo-login","label":"Quota for octo-login","window":{"durationMs":604800000},"scope":{"modelId":"octo-login"},"amount":{"usedFraction":0.1}},
	  {"id":"b","label":"Acme的额度","amount":{"usedFraction":0.2}}]}`)
	p := ompPlugin(t, nil, nil, &doc)
	p.SetHost(&fakeHost{config: map[string]any{"omp_usage_enabled": "on", "omp_usage_command": "omp"}, sessions: []pluginsdk.Session{session("s", "Gemini CLI")}})
	report := p.pollOnce(context.Background(), 0)
	card := ompCard(t, report, "gemini")
	require.Equal(t, []string{"Limit 1 · weekly", "Limit 2"}, []string{card.Windows[0].Label, card.Windows[1].Label})

	read := func(key string) string {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(key, "task_id=task-1&active=s"))
		require.NoError(t, err)
		return string(resp.Body)
	}
	tool, err := json.Marshal(providerUsageProjection(report, ompNow, ompNow, "w"))
	require.NoError(t, err)
	for _, public := range []string{read(webhookKeyOverview), read(webhookKeyStatus), read(webhookKeySession), string(tool)} {
		require.NotContains(t, public, "octo-login")
		require.NotContains(t, public, "Acme")
	}
	require.Contains(t, read(webhookKeyOverview), "Limit 1 · weekly")
	require.Contains(t, read(webhookKeySession), "Limit 1 · weekly")

	var signedIn struct {
		Providers []struct {
			Plan    string
			Windows []UtilizationWindow
		}
	}
	require.NoError(t, json.Unmarshal([]byte(read(webhookKeyProviders)), &signedIn))
	require.Equal(t, "Acme的 plan", signedIn.Providers[0].Plan)
	require.Equal(t, "Quota for octo-login", signedIn.Providers[0].Windows[0].Label)
	require.InDelta(t, 20, signedIn.Providers[0].Windows[1].UtilizationPct, 0.001)
	require.Equal(t, "Limit 1 · weekly", card.Windows[0].Label, "the shared snapshot is unchanged")
}

func TestOmpScopesIdentifyAccounts(t *testing.T) {
	for name, tc := range map[string]struct {
		metadata, org string
		kept          bool
	}{
		"same organization":                {"", "org-a", true},
		"another organization":             {"", "org-b", false},
		"metadata and scope contradictory": {`"orgId":"org-b",`, "org-a", false},
	} {
		doc := ompDoc(strings.NewReplacer(`"scope":{`, `"scope":{"orgId":"org-a",`, `"metadata":{`, `"metadata":{`+tc.metadata).Replace(ompSimple("extension", "a@example.com", "1")))
		p := ompPlugin(t, nil, nil, &doc)
		p.pollOnce(context.Background(), 0)
		doc = ompUnreadDoc(`{"provider":"extension","type":"oauth","email":"a@example.com","orgId":"` + tc.org + `"}`)
		require.Equal(t, tc.kept, ompCard(t, p.pollOnce(context.Background(), 0), "extension") != nil, name)
	}
}

func TestOmpReadingRemembersWhoItCameFrom(t *testing.T) {
	entry := func(account string) []byte {
		return ompUnreadDoc(`{"provider":"anthropic","type":"oauth","email":"a@example.com"` + account + `}`)
	}
	for account, kept := range map[string]bool{"A": true, "B": false} {
		doc := ompDoc(strings.Replace(ompSimple("anthropic", "a@example.com", "1"), `"metadata":{`, `"metadata":{"accountId":"A",`, 1))
		p := ompPlugin(t, nil, nil, &doc)
		p.pollOnce(context.Background(), 0)
		doc = entry("")
		require.NotNil(t, ompCard(t, p.pollOnce(context.Background(), 0), "claude"))
		doc = entry(`,"accountId":"` + account + `"`)
		require.Equal(t, kept, ompCard(t, p.pollOnce(context.Background(), 0), "claude") != nil, account)
	}
}

func TestOmpNewerCodexbarCardSurvivesItsOwnFailure(t *testing.T) {
	const failed = `[{"provider":"%s","error":{"message":"service unavailable"}}]`
	for name, tc := range map[string]struct{ omp, cli, id, email, failure string }{
		"claude":                        {"anthropic", "claude", "claude", "a@example.com", failed},
		"opencode, automatic login":     {"opencode-go", "opencodego", "opencodego", "", failed},
		"another spelling in the CLI":   {"alibaba-token-plan", "alibaba-token-plan", "alibabatokenplan", "", failed},
		"another spelling, CLI crashed": {"alibaba-token-plan", "alibaba-token-plan", "alibabatokenplan", "", "Segmentation fault"},
	} {
		t.Run(name, func(t *testing.T) {
			codexbar := map[string][]byte{tc.cli: []byte("[]")}
			doc := ompDoc(ompAt(ompSimple(tc.omp, tc.email, "1"), 3*time.Minute))
			p := ompPlugin(t, map[string]any{"codexbar_providers": tc.cli}, codexbar, &doc)
			p.pollOnce(context.Background(), 0)
			doc, codexbar[tc.cli] = nil, ompCodexbar(tc.id, tc.email, 12)
			require.Equal(t, []float64{12}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), tc.id)))
			codexbar[tc.cli] = []byte(strings.ReplaceAll(tc.failure, "%s", tc.id))
			for range 2 {
				report := p.pollOnce(context.Background(), 0)
				require.Equal(t, []float64{12}, ompShown(ompCard(t, report, tc.id)))
				require.Len(t, report.Unavailable, 1)
				record, partial := ompRecord(t, report, tc.id)
				require.Equal(t, "available", record["availability_state"])
				require.True(t, partial)
			}
			doc = ompDoc(ompSimple(tc.omp, tc.email, "0.3"))
			require.Equal(t, []float64{30}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), tc.id)))
		})
	}

	report := AllProvidersReport{codexbarCards: map[string]ProviderUsage{"opencodego": {}, "claude": {}}}
	switched := report
	switched.clearOpenCode()
	require.NotContains(t, switched.codexbarCards, "opencodego", "an account switch forgets the old account's card")
	require.Contains(t, switched.codexbarCards, "claude")
	require.Contains(t, report.codexbarCards, "opencodego", "the published snapshot is unchanged")
}

func TestOmpAnotherCodexbarLoginWithholdsExhaustion(t *testing.T) {
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "1"))
	for email, state := range map[string]string{"a@example.com": "quota_exhausted", "b@example.com": "available", "": "quota_exhausted"} {
		report := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": ompCodexbar("claude", email, 61)}, &doc).pollOnce(context.Background(), 0)
		require.Equal(t, []float64{100}, ompShown(ompCard(t, report, "claude")), "only omp's quota is shown")
		record, _ := ompRecord(t, report, "claude")
		require.Equal(t, state, record["availability_state"], email)
	}
	doc = ompDoc(ompSimple("github-copilot", "a@example.com", "1"))
	for email, state := range map[string]string{"a@example.com": "quota_exhausted", "b@example.com": "available"} {
		seat := []byte(`[{"provider":"copilot","usage":{"copilotMeteredZeroCredits":true,"accountEmail":"` + email + `","updatedAt":"2026-12-24T11:59:00Z"}}]`)
		report := ompPlugin(t, map[string]any{"codexbar_providers": "copilot"}, map[string][]byte{"copilot": seat}, &doc).pollOnce(context.Background(), 0)
		record, _ := ompRecord(t, report, "copilot")
		require.Equal(t, state, record["availability_state"], "CodexBar's login has no quota windows: "+email)
	}
}

func TestOmpRejectedDetailsStayRejected(t *testing.T) {
	for name, tc := range map[string]struct{ report, unread, codexbar, id string }{
		"copilot login": {
			`{"provider":"github-copilot","fetchedAt":1798113600000,"metadata":{"accountId":"octocat","email":"a@example.com"},"limits":[{"id":"copilot:premium","label":"Premium Requests","amount":{"usedFraction":0.2}}]}`,
			`{"provider":"github-copilot","type":"oauth","email":"a@example.com"}`,
			`[{"provider":"copilot","usage":{"copilotMeteredZeroCredits":true,"accountEmail":"hubot","updatedAt":"2026-12-24T11:59:00Z"}}]`, "copilot",
		},
		"codex workspace": {
			strings.Replace(ompSimple("openai-codex", "dev@example.com", "0.2"), `"metadata":{`, `"metadata":{"accountId":"workspace-a",`, 1),
			`{"provider":"openai-codex","type":"oauth","email":"dev@example.com"}`,
			strings.Replace(ompCodexbarCodex, `"accountEmail"`, `"identity":{"accountID":"workspace-b"},"accountEmail"`, 1), "codex",
		},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(tc.report)
			p := ompPlugin(t, map[string]any{"codexbar_providers": tc.id}, map[string][]byte{tc.id: []byte(tc.codexbar)}, &doc)
			for _, next := range [][]byte{doc, ompUnreadDoc(tc.unread)} {
				doc = next
				card := ompCard(t, p.pollOnce(context.Background(), 0), tc.id)
				require.Equal(t, []float64{20}, ompShown(card))
				require.False(t, card.hasCodexbarDetails())
			}
		})
	}
}

func TestOmpEndedPeriodDoesNotExhaust(t *testing.T) {
	for reset, state := range map[time.Duration]string{-time.Minute: "available", time.Minute: "quota_exhausted"} {
		doc := ompDoc(fmt.Sprintf(`{"provider":"xai-oauth","fetchedAt":1798113600000,"limits":[{"id":"xai-oauth:credits:1w","label":"Weekly","window":{"resetsAt":%d},"amount":{"usedFraction":1},"status":"exhausted"}]}`, ompNow.Add(reset).UnixMilli()))
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "grok")
		require.Equal(t, state, record["availability_state"])
	}
}

func TestOmpDoesNotReviveAugment(t *testing.T) {
	doc := ompDoc()
	p := ompPlugin(t, map[string]any{"codexbar_providers": "all"}, nil, &doc) // no Augment credentials
	augment := ProviderUsage{Provider: "augment", Detail: "old budget"}
	p.snapshot = &AllProvidersReport{Providers: []ProviderUsage{augment}, codexbarCards: map[string]ProviderUsage{}}
	p.snapshot.keepCodexbarCards(nil, &AllProvidersReport{})
	require.Empty(t, p.snapshot.codexbarCards)
	report := p.pollOnce(context.Background(), 0)
	require.Empty(t, report.Providers)
	require.False(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "augment" }))
}

func TestOmpFailedSweepIsNotAProvider(t *testing.T) {
	for name, reports := range map[string][]string{"off": nil, "on": {}, "on, with its own reading": {ompSimple("anthropic", "a@example.com", "0.2")}} {
		sweep := ompCodexbar("claude", "a@example.com", 10)
		doc := ompDoc(reports...)
		enabled, _, _ := strings.Cut(name, ",")
		p := ompPlugin(t, map[string]any{"codexbar_providers": "all", "omp_usage_enabled": enabled}, map[string][]byte{}, &doc)
		run := p.run
		p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "codexbar" && args[len(args)-1] != "--version" {
				return sweep, nil
			}
			return run(ctx, name, args...)
		}
		p.pollOnce(context.Background(), 0)
		sweep = []byte("Segmentation fault")
		report := p.pollOnce(context.Background(), 0)
		var ids []string
		for _, entry := range providerUsageProjection(report, ompNow, ompNow, "w")["providers"].([]any) {
			ids = append(ids, entry.(map[string]any)["provider_id"].(string))
		}
		require.Equal(t, []string{"claude"}, ids, name)
		require.Len(t, report.Unavailable, 1, "the failure is still reported")
		_, partial := ompRecord(t, report, "claude")
		require.True(t, partial)
	}
}

func TestCodexbarIsPolledOnceUnderANameItsCLIAccepts(t *testing.T) {
	onWindowsCodexbar(t, false)
	for setting, want := range map[string][]string{
		"muse-code,muse":                       {"muse"},
		"mini-max,minimax,kiro-cli":            {"minimax", "kiro"}, // Windows only accepts these
		"alibabatokenplan":                     {"alibaba-token-plan"},
		"alibaba-token-plan, alibabatokenplan": {"alibaba-token-plan"},
		"claude,opencode,opencodego":           {"claude", "opencodego"},
		"abacus":                               {"abacus-ai"}, // both ports accept it
		"openai-api,openai":                    {"openai"},
		"all":                                  nil,
		"all,augment":                          nil,
		"claude,all":                           nil,
	} {
		p := newTestPlugin(t, map[string]any{"codexbar_providers": setting}, nil, nil)
		require.Equal(t, want, p.providerList(context.Background()), setting)
	}
	p := newTestPlugin(t, map[string]any{"codexbar_providers": "claude,muse-code", "disabled_providers": "muse"}, nil, nil)
	require.Equal(t, []string{"claude"}, p.providerList(context.Background()))
}

func TestOmpSharesACardUnderEveryCLIName(t *testing.T) {
	for setting, tc := range map[string]struct{ omp, id string }{
		"muse": {"muse-code", "muse"}, "muse-code": {"muse-code", "muse"}, "muse-code,muse": {"muse-code", "muse"},
		"synthetic.new": {"synthetic", "synthetic"}, "ven": {"venice", "venice"}, "nw": {"neuralwatt", "neuralwatt"},
		"neural": {"neuralwatt", "neuralwatt"}, "litellm-proxy": {"litellm", "litellm"}, "z.ai": {"zai", "zai"},
		"kimi-ai": {"kimi-code", "kimi"}, "kiro-cli": {"kiro", "kiro"}, "mini-max": {"minimax-code", "minimax"},
		"command-code": {"commandcode", "commandcode"}, "hyper": {"charm-hyper", "hyper"},
	} {
		doc, codexbar := ompDoc(ompSimple(tc.omp, "a@example.com", "0.8")), map[string][]byte{tc.id: ompCodexbar(tc.id, "a@example.com", 20)}
		cfg := map[string]any{"codexbar_providers": setting}
		report := ompPlugin(t, cfg, codexbar, &doc).pollOnce(context.Background(), 0)
		require.Len(t, report.Providers, 1, setting)
		require.Equal(t, []float64{80}, ompShown(ompCard(t, report, tc.id)), setting)
		cfg["disabled_providers"] = tc.id
		require.Empty(t, ompPlugin(t, cfg, codexbar, &doc).pollOnce(context.Background(), 0).Providers, setting)
	}
}

func TestOmpOnlyProviderDoesNotBringCodexbarsDefault(t *testing.T) {
	onWindowsCodexbar(t, false) // Win-CodexBar rejects unknown names instead
	fallback := ompCodexbar("codex", "a@example.com", 100)
	for _, provider := range []string{"fireworks-nexus", "my-extension"} {
		doc := ompDoc(ompSimple(provider, "a@example.com", "0.1"), ompSimple("openai-codex", "a@example.com", "0.2"))
		codexbar := map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 5), "codex": fallback, provider: fallback}
		for setting, want := range map[string][]string{"claude," + provider: {"claude", provider}, "codex," + provider: {"codex", provider}} {
			p := ompPlugin(t, map[string]any{"codexbar_providers": setting}, codexbar, &doc)
			polled := doc
			for _, doc = range [][]byte{polled, nil} { // the second time, omp fails
				var ids []string
				report := p.pollOnce(context.Background(), 0)
				for _, card := range report.Providers {
					ids = append(ids, card.Provider)
				}
				require.ElementsMatch(t, want, ids, setting)
				require.Equal(t, []float64{10}, ompShown(ompCard(t, report, provider)))
			}
			doc = polled
		}
	}
	// The extension has signed out, or never ran.
	doc := ompDoc()
	p := ompPlugin(t, map[string]any{"codexbar_providers": "claude,my-extension"}, map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 5), "my-extension": fallback}, &doc)
	for range 2 {
		report := p.pollOnce(context.Background(), 0)
		require.Len(t, report.Providers, 1)
		require.NotNil(t, ompCard(t, report, "claude"))
	}
	// CodexBar's other names for providers that omp does not read still work.
	report := ompPlugin(t, map[string]any{"codexbar_providers": "groqcloud"}, map[string][]byte{"groq": ompCodexbar("groq", "a@example.com", 7)}, &doc).pollOnce(context.Background(), 0)
	require.Equal(t, []float64{7}, ompShown(ompCard(t, report, "groq")))
}

func TestOmpCombinedLoginsMayHideAnOrganization(t *testing.T) {
	const both, org = `"credentialId":1,"credentialIds":[1,2],`, `"orgId":"o",`
	const members = "org only"
	for name, tc := range map[string]struct{ provider, id, metadata, state string }{
		members:                   {"anthropic", "claude", both + org, "available"},
		"separate balances":       {"commandcode", "commandcode", both, "available"},
		"even with one org named": {"commandcode", "commandcode", both + org, "available"},
		"one login":               {"commandcode", "commandcode", `"credentialId":1,` + org, "quota_exhausted"},
		"one Claude organization": {"anthropic", "claude", both + org, "quota_exhausted"},
		"unknown organizations":   {"anthropic", "claude", both, "available"},
	} {
		report := ompWithCredential(ompSimple(tc.provider, "a@example.com", "1"), tc.metadata)
		if name == members {
			report = strings.Replace(report, "a@example.com", "", 1)
		}
		doc := ompDoc(report)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), tc.id)
		require.Equal(t, tc.state, record["availability_state"], name)
	}
}

func TestOmpExtensionNamedLikeAnAliasIsItsOwnProvider(t *testing.T) {
	ids := func(report *AllProvidersReport) (shown, detected []string) {
		for _, card := range report.Providers {
			shown = append(shown, card.Provider)
		}
		for _, provider := range report.DetectedProviders {
			detected = append(detected, provider.Provider)
		}
		return shown, detected
	}
	for name, codexbarID := range map[string]string{"neural": "neuralwatt", "groqcloud": "groq", "opencode": "opencodego", "all": "", "both": "", "current": "", "omp": ""} {
		id := "omp-" + name
		doc := ompDoc(ompSimple(name, "a@example.com", "0.1"), ompSimple("synthetic", "a@example.com", "0.2"))
		for setting, want := range map[string][]string{"": {id, "synthetic"}, "disabled_providers": {"synthetic"}, "codexbar_providers": {id}} {
			cfg := map[string]any{}
			if setting != "" {
				cfg[setting] = id
			}
			shown, detected := ids(ompPlugin(t, cfg, nil, &doc).pollOnce(context.Background(), 0))
			require.ElementsMatch(t, want, shown, name+" "+setting)
			require.ElementsMatch(t, []string{id, "synthetic"}, detected, name+" "+setting)
		}
		if codexbarID != "" { // the name still means CodexBar's provider
			shown, _ := ids(ompPlugin(t, map[string]any{"codexbar_providers": name}, map[string][]byte{codexbarID: ompCodexbar(codexbarID, "a@example.com", 7)}, &doc).pollOnce(context.Background(), 0))
			require.Equal(t, []string{codexbarID}, shown)
		}
	}
}

func onWindowsCodexbar(t *testing.T, windows bool) {
	t.Helper()
	before := windowsCodexbar
	t.Cleanup(func() { windowsCodexbar = before })
	windowsCodexbar = windows
}

func TestWindowsCodexbarNames(t *testing.T) {
	onWindowsCodexbar(t, true)
	doc := ompDoc()
	for requested, card := range map[string]string{
		"qwen-cloud": "qwen-cloud", "agy": "antigravity", "openai-api": "openaiapi", "openai": "codex",
	} {
		report := ompPlugin(t, map[string]any{"codexbar_providers": requested, "display_pill_providers": requested}, map[string][]byte{codexbarOutputID(requested): ompCodexbar(card, "a@example.com", 5)}, &doc).pollOnce(context.Background(), 0)
		require.Len(t, report.Providers, 1, requested)
		require.Len(t, report.DetectedProviders, 1, requested)
		require.Equal(t, report.DetectedProviders[0].Provider, report.Providers[0].Provider, requested)
		if requested != "agy" { // not one of CodexBar's own names
			require.Equal(t, []string{report.Providers[0].Provider}, report.StatusBarProviders, requested)
		}
	}
	p := newTestPlugin(t, map[string]any{"codexbar_providers": "openai-api,openai,codex"}, nil, nil)
	require.Equal(t, []string{"openaiapi", "codex"}, p.providerList(context.Background()), "two products, and Codex once")
}

func TestOmpKeepsASweepListedWithOtherProviders(t *testing.T) {
	doc := ompDoc()
	report := ompPlugin(t, map[string]any{"codexbar_providers": "all,augment"}, map[string][]byte{"all": ompCodexbar("claude", "a@example.com", 5)}, &doc).pollOnce(context.Background(), 0)
	require.Equal(t, []float64{5}, ompShown(ompCard(t, report, "claude")))
}

func TestOmpPrefixedExtensionsStayApart(t *testing.T) {
	seen := map[string]string{}
	for _, id := range []string{"neural", "omp-neural", "omp-omp-neural", "omp", "omp-omp", "omp-custom", "custom", "east,all", "east%2call", "east%252call"} {
		require.Empty(t, seen[ompProviderID(id)], id)
		seen[ompProviderID(id)] = id
	}
	require.Equal(t, "omp-custom", ompProviderID("omp-custom"))
}

func TestOmpMarksCurrentQuotaWithEarlierDetails(t *testing.T) {
	doc, codexbar := ompDoc(ompSimple("openai-codex", "dev@example.com", "0.14")), map[string][]byte{"codex": []byte(ompCodexbarCodex)}
	p := ompPlugin(t, map[string]any{"codexbar_providers": "codex"}, codexbar, &doc)
	require.False(t, ompCard(t, p.pollOnce(context.Background(), 0), "codex").QuotaCurrent)
	codexbar["codex"], doc = []byte("not json"), ompDoc(ompSimple("openai-codex", "dev@example.com", "0.25"))
	card := ompCard(t, p.pollOnce(context.Background(), 0), "codex")
	require.True(t, card.QuotaCurrent)
	require.NotNil(t, card.ResetCredits)
	require.Equal(t, []float64{25}, ompShown(card))
	doc = nil
	card = ompCard(t, p.pollOnce(context.Background(), 0), "codex")
	require.False(t, card.QuotaCurrent, "omp failed too")
}

func TestSettingsLearnsWhatNamesMeanHere(t *testing.T) {
	doc := ompDoc()
	for windows, openAI := range map[bool][]string{false: {"openai", "openai"}, true: {"codex", "openaiapi"}} {
		onWindowsCodexbar(t, windows)
		p := ompPlugin(t, nil, nil, &doc)
		for _, key := range []string{webhookKeyProviders, webhookKeyDiscovery} {
			resp, err := p.HandleWebhook(context.Background(), webhookGet(key, ""))
			require.NoError(t, err)
			var body struct {
				Names map[string]string `json:"provider_names"`
			}
			require.NoError(t, json.Unmarshal(resp.Body, &body))
			require.Equal(t, openAI, []string{body.Names["openai"], body.Names["openai-api"]}, key)
			require.Equal(t, []string{"groq", "zai", "opencodego"}, []string{body.Names["groqcloud"], body.Names["z.ai"], body.Names["opencode"]}, key)
		}
	}
}

func TestOmpExtensionIDWithACommaIsOneSetting(t *testing.T) {
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "0.1"), ompSimple("east,claude", "a@example.com", "0.2"), ompSimple("synthetic", "a@example.com", "0.3"))
	id := "east%2cclaude"
	for name, tc := range map[string]struct {
		cfg  map[string]any
		want []string
	}{
		"listed":   {map[string]any{"codexbar_providers": "synthetic," + id}, []string{id, "synthetic"}},
		"disabled": {map[string]any{"disabled_providers": id}, []string{"claude", "synthetic"}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, card := range ompPlugin(t, tc.cfg, nil, &doc).pollOnce(context.Background(), 0).Providers {
				got = append(got, card.Provider)
			}
			require.ElementsMatch(t, tc.want, got)
		})
	}
}

func TestSettingsLearnsWhatUsageFoundBesideOtherDetections(t *testing.T) {
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "0.1"), ompSimple("muse-code", "a@example.com", "0.2"), ompSimple("synthetic", "a@example.com", "0.3"))
	p := ompPlugin(t, map[string]any{"codexbar_providers": "synthetic", "disabled_providers": "muse-code"}, nil, &doc)
	p.scanProviders = func(map[string]any) []detectedProvider { return []detectedProvider{{Provider: "claude", Via: "cli"}} }
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var body struct {
		Usage    []string           `json:"usage_providers"`
		Detected []detectedProvider `json:"detected_providers"`
	}
	require.NoError(t, json.Unmarshal(resp.Body, &body))
	require.Equal(t, []string{"claude", "muse", "synthetic"}, body.Usage)
	require.Contains(t, body.Detected, detectedProvider{Provider: "claude", Via: "cli"})
}

func TestOmpDropsCodexbarsCopilotDetailsAfterSignOut(t *testing.T) {
	missing, err := os.ReadFile("testdata/codexbar-v0.83.0-copilot-missing.json")
	require.NoError(t, err)
	doc := ompDoc(ompSimple("github-copilot", "", "0.25"))
	codexbar := map[string][]byte{"copilot": ompCodexbar("copilot", "", 80)}
	p := ompPlugin(t, map[string]any{"codexbar_providers": "copilot"}, codexbar, &doc)
	p.pollOnce(context.Background(), 0)
	codexbar["copilot"] = missing
	report := p.pollOnce(context.Background(), 0)
	require.NotContains(t, report.codexbarCards, "copilot")
	require.False(t, ompCard(t, report, "copilot").QuotaCurrent)
	doc = ompDoc(ompAt(ompSimple("github-copilot", "", "0.25"), 15*time.Minute))
	require.Equal(t, []float64{25}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "copilot")), "not the removed login's 80%")
}

func TestOmpBothSelectorKeepsCodexbarsCardThroughItsFailure(t *testing.T) {
	doc := ompDoc(ompSimple("openai-codex", "a@example.com", "0.3"))
	codexbar := map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 5), "codex": ompCodexbar("codex", "a@example.com", 61)}
	p := ompPlugin(t, map[string]any{"codexbar_providers": "both"}, codexbar, &doc)
	p.pollOnce(context.Background(), 0)
	codexbar["claude"], codexbar["codex"] = []byte("not json"), []byte("not json")
	report := p.pollOnce(context.Background(), 0)
	require.Equal(t, []float64{5}, ompShown(ompCard(t, report, "claude")))
	require.Equal(t, []float64{30}, ompShown(ompCard(t, report, "codex")))
	for _, failure := range report.Unavailable {
		require.Contains(t, []string{"claude", "codex"}, failure.Provider)
	}
}

func TestOmpReportNamingTwoAccountsWithholdsExhaustion(t *testing.T) {
	limit := func(account, fraction string) string {
		return `{"id":"` + account + `","label":"Quota","scope":{"provider":"extension","shared":true,"accountId":"` + account + `"},"window":{"id":"5h","label":"5 Hour"},"amount":{"usedFraction":` + fraction + `,"unit":"percent"}}`
	}
	for second, state := range map[string]string{"a": "quota_exhausted", "b": "available"} {
		doc := ompDoc(`{"provider":"extension","fetchedAt":1798113600000,"metadata":{},"limits":[` + limit("a", "1") + `,` + limit(second, "0.2") + `]}`)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "extension")
		require.Equal(t, state, record["availability_state"], second)
	}
}

func TestOmpUnderstandsCodexbarsBothSelector(t *testing.T) {
	both := map[string][]byte{"claude": ompCodexbar("claude", "a@example.com", 5), "codex": ompCodexbar("codex", "a@example.com", 6)}
	for name, tc := range map[string]struct {
		doc  []byte
		want []float64
	}{
		"omp has no accounts": {ompDoc(), []float64{5, 6}},
		"omp reads one":       {ompDoc(ompSimple("openai-codex", "a@example.com", "0.3"), ompSimple("synthetic", "", "0.4")), []float64{5, 30}},
	} {
		report := ompPlugin(t, map[string]any{"codexbar_providers": "both"}, both, &tc.doc).pollOnce(context.Background(), 0)
		require.Len(t, report.Providers, 2, name)
		require.Equal(t, tc.want, append(ompShown(ompCard(t, report, "claude")), ompShown(ompCard(t, report, "codex"))...), name)
	}
}

func TestStatusBarUnderstandsEveryCLIName(t *testing.T) {
	doc := ompDoc(ompSimple("muse-code", "a@example.com", "0.8"))
	p := ompPlugin(t, map[string]any{"display_pill_providers": "muse-code,current"}, nil, &doc)
	require.Equal(t, []string{"muse", "current"}, p.pollOnce(context.Background(), 0).StatusBarProviders)
}

func TestOmpCombinedLoginsKeepNoReading(t *testing.T) {
	doc := ompDoc(ompWithCredential(ompSimple("extension", "a@example.com", "1"), `"credentialId":1,"credentialIds":[1,2],`))
	p := ompPlugin(t, nil, nil, &doc)
	p.pollOnce(context.Background(), 0)
	doc = ompUnreadDoc(`{"provider":"extension","type":"api_key","email":"a@example.com"}`)
	require.Nil(t, ompCard(t, p.pollOnce(context.Background(), 0), "extension"), "the login left may not be the one at its limit")
}

func TestOmpEndedAlternativeHasSomethingLeft(t *testing.T) {
	limit := func(id string, reset time.Duration) string {
		return fmt.Sprintf(`{"id":"neuralwatt:%s","label":"%s","window":{"resetsAt":%d},"amount":{"remaining":0},"status":"exhausted"}`, id, id, ompNow.Add(reset).UnixMilli())
	}
	for reset, state := range map[time.Duration]string{-time.Second: "", time.Hour: "quota_exhausted"} {
		doc := ompDoc(`{"provider":"neuralwatt","fetchedAt":1798113600000,"limits":[` + limit("daily-free", reset) + "," + limit("credits", 24*time.Hour) + `]}`)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "neuralwatt")
		require.Equal(t, cmp.Or(state, "available"), record["availability_state"])
	}
}

func TestOmpCodexbarCardOutlivesOmpLogins(t *testing.T) {
	codexbar := map[string][]byte{"codex": []byte(ompCodexbarCodex)}
	for entry, kept := range map[string]bool{"service unavailable": true, "not signed in": false} {
		codexbar["codex"] = []byte(ompCodexbarCodex)
		doc := ompDoc(ompCodexReport)
		p := ompPlugin(t, map[string]any{"codexbar_providers": "codex"}, codexbar, &doc)
		require.Equal(t, []float64{14, 50}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "codex")))
		codexbar["codex"], doc = []byte(`[{"provider":"codex","error":{"message":"`+entry+`"}}]`), ompDoc()
		for range 2 {
			report := p.pollOnce(context.Background(), 0)
			card := ompCard(t, report, "codex")
			require.Equal(t, kept, card != nil, entry)
			require.True(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == "codex" }))
			if kept {
				require.Equal(t, []float64{61}, ompShown(card), "CodexBar's own reading, not the signed-out omp login's")
				require.Equal(t, "plus", card.Plan)
				require.NotNil(t, card.ResetCredits)
			}
		}
	}
}

func TestOmpExtensionSubpoolsAreScoped(t *testing.T) {
	limit := func(scope, fraction, status string) string {
		return `{"id":"x","label":"x","scope":{` + scope + `},"amount":{"usedFraction":` + fraction + `},"status":"` + status + `"}`
	}
	general, spent := limit(`"shared":true`, "0.25", "ok"), "exhausted"
	for name, tc := range map[string]struct{ limits, state string }{
		"named subpool":            {general + "," + limit(`"shared":true,"sharedGroup":"images"`, "1", spent), "available"},
		"not shared":               {general + "," + limit(`"shared":false`, "1", spent), "available"},
		"account-wide":             {general + "," + limit(`"shared":true`, "1", spent), "quota_exhausted"},
		"nothing marked as shared": {limit(``, "0.25", "ok") + "," + limit(``, "1", spent), "quota_exhausted"},
	} {
		doc := ompDoc(`{"provider":"extension","fetchedAt":1798113600000,"limits":[` + tc.limits + `]}`)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "extension")
		require.Equal(t, tc.state, record["availability_state"], name)
	}
}

func TestOmpDetectsOneProviderForBothSpellings(t *testing.T) {
	doc := ompDoc(ompSimple("alibaba-token-plan", "", "0.1"))
	cfg := map[string]any{"codexbar_providers": "alibaba-token-plan", "disabled_providers": "alibaba-token-plan"}
	report := ompPlugin(t, cfg, nil, &doc).pollOnce(context.Background(), 0)
	require.Empty(t, report.Providers)
	require.Equal(t, []detectedProvider{{Provider: "alibabatokenplan", Via: "usage"}}, report.DetectedProviders)
}

func TestOmpPlanStaysPrivateOnAMixedCard(t *testing.T) {
	doc := ompDoc(`{"provider":"github-copilot","fetchedAt":1798113600000,"metadata":{"accountId":"a"},"limits":[{"id":"copilot:premium","label":"Premium Requests","scope":{"tier":"business"},"amount":{"unit":"requests"},"status":"ok"}]}`,
		`{"provider":"copilot","fetchedAt":1798113600000,"metadata":{"planType":"octo-login's plan"},"limits":[{"id":"x","label":"octo-login","amount":{"usedFraction":0.5}}]}`)
	p := ompPlugin(t, nil, nil, &doc)
	p.pollOnce(context.Background(), 0)
	overview, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyOverview, ""))
	require.NoError(t, err)
	require.NotContains(t, string(overview.Body), "octo-login")
	signedIn, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Contains(t, string(signedIn.Body), "octo-login's plan")
}

func TestOmpCodexbarEvidenceOutlivesItsFailure(t *testing.T) {
	const failed = `[{"provider":"claude","error":{"message":"service unavailable"}}]`
	a, b := ompSimple("anthropic", "a@example.com", "1"), ompAt(ompSimple("anthropic", "b@example.com", "1"), 3*time.Minute)
	unreadB := fmt.Sprintf(ompUnreadLogin, "b@example.com")
	start := func(first []byte, used int) (*plugin, map[string][]byte, *[]byte) {
		codexbar := map[string][]byte{"claude": ompCodexbar("claude", "b@example.com", used)}
		doc := first
		p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, codexbar, &doc)
		p.pollOnce(context.Background(), 0)
		return p, codexbar, &doc
	}

	// CodexBar had newer usage of B when it failed. A fresh A does not erase that.
	p, codexbar, doc := start(ompDoc(b), 12)
	*doc = ompUnreadDoc(unreadB)
	require.Equal(t, []float64{12}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "claude")))
	codexbar["claude"], *doc = []byte(failed), ompUnreadDoc(unreadB, a)
	for range 2 {
		report := p.pollOnce(context.Background(), 0)
		require.Equal(t, []float64{100, 100}, ompShown(ompCard(t, report, "claude")))
		record, _ := ompRecord(t, report, "claude")
		require.Equal(t, "available", record["availability_state"])
	}

	// Both read B at once, CodexBar later than omp. Then both fail.
	p, codexbar, doc = start(ompDoc(b), 12)
	codexbar["claude"], *doc = []byte(failed), nil
	for range 2 {
		report := p.pollOnce(context.Background(), 0)
		require.Equal(t, []float64{12}, ompShown(ompCard(t, report, "claude")))
		record, partial := ompRecord(t, report, "claude")
		require.Equal(t, "available", record["availability_state"])
		require.True(t, partial)
	}
	codexbar["claude"] = []byte(`[{"provider":"claude","error":{"message":"not signed in"}}]`)
	require.Equal(t, []float64{100}, ompShown(ompCard(t, p.pollOnce(context.Background(), 0), "claude")), "signing out of CodexBar removes its reading")
}

func TestOmpReadingFromBeforeALoginIsNotKept(t *testing.T) {
	for minutes, kept := range map[time.Duration]bool{-time.Minute: true, time.Minute: false} {
		doc := ompDoc(ompAt(ompSimple("anthropic", "a@example.com", "1"), 4*time.Minute))
		p := ompPlugin(t, nil, nil, &doc)
		p.pollOnce(context.Background(), 0)
		login := ompNow.Add(-4 * time.Minute).Add(minutes).UnixMilli()
		doc = ompUnreadDoc(fmt.Sprintf(`{"provider":"anthropic","type":"oauth","email":"a@example.com","authorizedAt":%d}`, login))
		require.Equal(t, kept, ompCard(t, p.pollOnce(context.Background(), 0), "claude") != nil)
	}
}

func TestOmpComparesCopilotLogins(t *testing.T) {
	doc := ompDoc(`{"provider":"github-copilot","fetchedAt":1798113600000,"metadata":{"accountId":"octocat","email":"octo@example.com"},"limits":[{"id":"copilot:premium","label":"Premium Requests","amount":{"usedFraction":0.3}}]}`)
	for label, kept := range map[string]bool{"octocat": true, "Octocat (Business)": true, "hubot": false, "octo@example.com": true, "hubot@example.com": false, "": true} {
		codexbar := map[string][]byte{"copilot": []byte(`[{"provider":"copilot","usage":{"copilotMeteredZeroCredits":true,"identity":{"accountEmail":"` + label + `"},"updatedAt":"2026-12-24T11:59:00Z"}}]`)}
		card := ompCard(t, ompPlugin(t, map[string]any{"codexbar_providers": "copilot"}, codexbar, &doc).pollOnce(context.Background(), 0), "copilot")
		require.Equal(t, []float64{30}, ompShown(card), label)
		require.Equal(t, kept, card.CopilotCredits != nil, label)
	}
}

func TestOmpReplacesAntigravityGroups(t *testing.T) {
	card := ompProvider{id: "antigravity", accounts: []ompAccount{{ompIdentity: ompIdentity{provider: "antigravity"}, windows: []UtilizationWindow{{Label: "Limit 1", UtilizationPct: 10}}}}}.card()
	usage := ProviderUsage{Provider: "antigravity", AntigravityQuotaGroups: []*antigravityQuotaGroup{{}}, AntigravityLastReported: &antigravityQuotaReading{UtilizationPct: 83}}
	usage.applyOmp(card)
	require.Equal(t, []float64{10}, ompShown(&usage))
	require.Nil(t, usage.AntigravityQuotaGroups)
	require.Nil(t, usage.AntigravityLastReported)
}

func TestOmpPlanLeavesWithItsAccount(t *testing.T) {
	codexbar := map[string][]byte{"codex": []byte(strings.Replace(ompCodexbarCodex, "Dev@example.com", "", 1))}
	doc := ompDoc(ompCodexReport)
	p := ompPlugin(t, map[string]any{"codexbar_providers": "codex"}, codexbar, &doc)
	require.Equal(t, "pro", ompCard(t, p.pollOnce(context.Background(), 0), "codex").Plan)
	codexbar["codex"], doc = []byte(`[{"provider":"codex","error":{"message":"service unavailable"}}]`), ompDoc(ompSimple("openai-codex", "b@example.com", "0.4"))
	card := ompCard(t, p.pollOnce(context.Background(), 0), "codex")
	require.Equal(t, []float64{40}, ompShown(card))
	require.NotNil(t, card.ResetCredits)
	require.Equal(t, "plus", card.Plan, "CodexBar's own plan, not that of the omp login that left")
}

func TestOmpCursorLoginsWithholdExhaustion(t *testing.T) {
	login := func(email string) string {
		return `{"provider":"cursor","type":"oauth","email":"` + email + `"}`
	}
	for name, tc := range map[string]struct {
		omp   []byte
		team  string
		state string
	}{
		"another login":  {ompUnreadDoc(login("b@example.com")), "", "available"},
		"the same login": {ompUnreadDoc(login("A@example.com")), "", "quota_exhausted"},
		"selected team":  {ompUnreadDoc(login("b@example.com")), "7", "quota_exhausted"},
		"no omp login":   {ompDoc(), "", "quota_exhausted"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := tc.omp
			result := ompPlugin(t, nil, nil, &doc).collectOmp(context.Background(), map[string]any{"omp_usage_command": "omp"})
			report := &AllProvidersReport{Codexbar: InstallStatus{Installed: true}, Providers: []ProviderUsage{{
				Provider: "cursor", Source: "web", TeamID: tc.team, accountEmail: "a@example.com", FetchedAt: ompNow,
				Windows: []UtilizationWindow{{Label: "Total Usage", UtilizationPct: 100}},
			}}}
			report.mergeOmp(nil, result, nil, ompNow)
			record, _ := ompRecord(t, report, "cursor")
			require.Equal(t, tc.state, record["availability_state"])
			require.Equal(t, "web", ompCard(t, report, "cursor").Source)
		})
	}
}

func TestOmpAlternativesRecoverTogether(t *testing.T) {
	pool := func(id string, reset time.Duration) string {
		window := ""
		if reset > 0 {
			window = fmt.Sprintf(`"window":{"resetsAt":%d},`, ompNow.Add(reset).UnixMilli())
		}
		return `{"id":"` + id + `","label":"` + id + `",` + window + `"amount":{"remaining":0},"status":"exhausted"}`
	}
	for provider, limits := range map[string]string{
		"neuralwatt": pool("neuralwatt:daily-free", time.Minute) + "," + pool("neuralwatt:subscription", time.Hour) + "," + pool("neuralwatt:credits", 0),
		"venice":     pool("venice:usd", 0) + "," + pool("venice:diem-credits:epoch", time.Minute),
	} {
		doc := ompDoc(`{"provider":"` + provider + `","fetchedAt":1798113600000,"limits":[` + limits + `]}`)
		report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
		record, _ := ompRecord(t, report, provider)
		require.Equal(t, "quota_exhausted", record["availability_state"], provider)
		require.Equal(t, "2026-12-24T12:01:00Z", record["reason"].(map[string]any)["reset_at"], provider)
		later := providerUsageProjection(report, ompNow, ompNow.Add(2*time.Minute), "w")
		for _, entry := range later["providers"].([]any) {
			if entry := entry.(map[string]any); entry["provider_id"] == provider {
				require.Equal(t, "available", entry["availability_state"], provider)
			}
		}
	}
}

func TestOmpAlibabaTokenPlanSharesCodexbarsCard(t *testing.T) {
	doc := ompDoc(ompSimple("alibaba-token-plan", "", "0.1"))
	codexbar := map[string][]byte{"alibaba-token-plan": ompCodexbar("alibabatokenplan", "", 100)}
	poll := func(cfg map[string]any) *AllProvidersReport {
		return ompPlugin(t, cfg, codexbar, &doc).pollOnce(context.Background(), 0)
	}
	report := poll(map[string]any{"codexbar_providers": "alibaba-token-plan"})
	require.Len(t, report.Providers, 1)
	require.Equal(t, []float64{10}, ompShown(ompCard(t, report, "alibabatokenplan")))
	for _, paused := range []string{"alibabatokenplan", "alibaba-token-plan"} {
		require.Nil(t, ompCard(t, ompPlugin(t, map[string]any{"disabled_providers": paused}, nil, &doc).pollOnce(context.Background(), 0), "alibabatokenplan"), paused)
	}
}

func TestOmpCodexPlanIsNotAName(t *testing.T) {
	// omp stores a Codex login's plan as its organization name.
	doc := ompDoc(strings.Replace(ompCodexReport, "Example Org", "Pro", 1))
	require.Equal(t, "pro", ompCard(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "codex").Plan)
}

func TestOmpWithoutAMeterIsNotAFailure(t *testing.T) {
	doc := ompDoc(`{"provider":"ollama","fetchedAt":1798113600000,"limits":[]}`, `{"provider":"ollama-cloud","fetchedAt":1798113600000,"limits":[]}`)
	report := ompPlugin(t, map[string]any{"codexbar_providers": "claude,ollama"}, map[string][]byte{
		"claude": ompCodexbar("claude", "a@example.com", 10), "ollama": []byte("[]"),
	}, &doc).pollOnce(context.Background(), 0)
	require.Contains(t, report.ompAccounts, "ollama")
	require.Empty(t, report.Unavailable)
	_, partial := ompRecord(t, report, "claude")
	require.False(t, partial)
}

func TestOmpBalanceWithoutAStatus(t *testing.T) {
	for remaining, state := range map[string]string{"0": "quota_exhausted", "12.5": ""} {
		doc := ompDoc(`{"provider":"charm-hyper","fetchedAt":1798113600000,"limits":[{"id":"charm-hyper:credits","label":"Credit balance","scope":{"shared":true},"amount":{"remaining":` + remaining + `,"unit":"credits"}}]}`)
		report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
		if state == "" {
			require.Nil(t, ompCard(t, report, "hyper"), "a balance is not a percentage")
			continue
		}
		record, _ := ompRecord(t, report, "hyper")
		require.Equal(t, state, record["availability_state"])
	}
}

func TestOmpOpenCodeMonthlyLimitIsDisplayOnly(t *testing.T) {
	limit := func(id, fraction, status string) string {
		return `{"id":"` + id + `","label":"` + id + `","amount":{"usedFraction":` + fraction + `},"status":"` + status + `"}`
	}
	doc := ompDoc(`{"provider":"opencode-go","fetchedAt":1798113600000,"limits":[` + limit("rolling-5h", "0.1", "ok") + "," + limit("weekly", "0.2", "ok") + "," + limit("monthly", "1", "exhausted") + `]}`)
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
	record, _ := ompRecord(t, report, "opencodego")
	require.Equal(t, "available", record["availability_state"])
	require.False(t, ompCard(t, report, "opencodego").Windows[2].Scoped, "it still counts in the headline")
}

func TestOmpRecoveryIsWhenAnAccountCanWorkAgain(t *testing.T) {
	account := func(email string, resets ...time.Duration) string {
		var limits []string
		for i, reset := range resets {
			at := ompNow.Add(reset).UnixMilli()
			if reset == 0 {
				at = 0
			}
			limits = append(limits, fmt.Sprintf(`{"id":"w%d","label":"w%d","window":{"resetsAt":%d},"amount":{"usedFraction":1}}`, i, i, at))
		}
		return `{"provider":"anthropic","fetchedAt":1798113600000,"metadata":{"email":"` + email + `"},"limits":[` + strings.Join(limits, ",") + `]}`
	}
	for name, tc := range map[string]struct {
		accounts []string
		want     any
	}{
		"soonest account":      {[]string{account("a@x", time.Minute, 3*time.Hour), account("b@x", time.Hour)}, "2026-12-24T13:00:00Z"},
		"last blocking window": {[]string{account("a@x", 3*time.Hour, time.Minute)}, "2026-12-24T15:00:00Z"},
		"unknown window":       {[]string{account("a@x", time.Minute, 0)}, nil},
		"unknown window first": {[]string{account("a@x", 0, time.Minute)}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(tc.accounts...)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "claude")
			require.Equal(t, "quota_exhausted", record["availability_state"])
			reason, _ := record["reason"].(map[string]any)
			require.Equal(t, tc.want, reason["reset_at"])
		})
	}
}

func TestOmpUmansPlan(t *testing.T) {
	doc := ompDoc(`{"provider":"umans","metadata":{"plan":"Pro"},"limits":[{"id":"umans:requests","label":"Requests","amount":{"usedFraction":0.2}}]}`)
	require.Equal(t, "Pro", ompCard(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), "umans").Plan)
}

func TestOmpKeepsLoginsApartByOrganization(t *testing.T) {
	personal := ompSimple("anthropic", "a@example.com", "0.1")
	team := strings.Replace(ompSimple("anthropic", "a@example.com", "1"), `"email"`, `"orgId":"org-1","email"`, 1)
	doc := ompDoc(personal, team)
	p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte("[]")}, &doc)
	p.pollOnce(context.Background(), 0)
	doc = ompUnreadDoc(fmt.Sprintf(ompUnreadLogin, "a@example.com"), team)
	report := p.pollOnce(context.Background(), 0)
	require.Equal(t, []float64{10, 100}, ompShown(ompCard(t, report, "claude")))
	record, _ := ompRecord(t, report, "claude")
	require.Equal(t, "available", record["availability_state"])
}

func TestOmpDropsDetailsOnceCodexbarSignsOut(t *testing.T) {
	codexbar := map[string][]byte{"codex": []byte(ompCodexbarCodex)}
	doc := ompDoc(ompCodexReport)
	p := ompPlugin(t, nil, codexbar, &doc)
	require.NotNil(t, ompCard(t, p.pollOnce(context.Background(), 0), "codex").ResetCredits)
	doc, codexbar["codex"] = nil, []byte(`[{"provider":"codex","error":{"message":"not signed in"}}]`)
	card := ompCard(t, p.pollOnce(context.Background(), 0), "codex")
	require.InDelta(t, 14, card.Windows[0].UtilizationPct, 0.001)
	require.Nil(t, card.ResetCredits)
	doc, codexbar["codex"] = ompDoc(ompCodexReport), []byte(`[{"provider":"codex","error":{"message":"service unavailable"}}]`)
	require.Nil(t, ompCard(t, p.pollOnce(context.Background(), 0), "codex").ResetCredits)
}

func TestOmpVerdictWithoutAPercentage(t *testing.T) {
	doc := ompDoc(`{"provider":"venice","fetchedAt":1798113600000,"limits":[
	  {"id":"venice:usd","label":"USD balance","amount":{"remaining":0,"unit":"usd"},"status":"exhausted"},
	  {"id":"venice:diem-credits:epoch","label":"DIEM balance","amount":{"remaining":0,"unit":"credits"},"status":"exhausted"}]}`)
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
	require.True(t, ompCard(t, report, "venice").Windows[0].UsageUnknown)
	record, _ := ompRecord(t, report, "venice")
	require.Equal(t, "quota_exhausted", record["availability_state"])
	require.Empty(t, record["windows"], "no percentage is made up")
}

func TestOmpExhaustionEndsWhenTheWindowResets(t *testing.T) {
	doc := ompDoc(strings.Replace(ompSimple("anthropic", "a@example.com", "1"), "1798124400000", fmt.Sprint(ompNow.Add(time.Minute).UnixMilli()), 1))
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
	for after, state := range map[time.Duration]string{0: "quota_exhausted", 2 * time.Minute: "available"} {
		record := providerUsageProjection(report, ompNow, ompNow.Add(after), "w")["providers"].([]any)[0].(map[string]any)
		require.Equal(t, state, record["availability_state"])
		require.Equal(t, state, record["windows"].([]any)[0].(map[string]any)["availability_state"])
	}
}

func TestOmpAccountNamesAreDistinct(t *testing.T) {
	id := func(email, account, org, orgName string) ompAccount {
		return ompAccount{ompIdentity: ompIdentity{email: email, accountID: account, orgID: org, orgName: orgName}}
	}
	for _, tc := range []struct {
		accounts []ompAccount
		want     []string
	}{
		{[]ompAccount{id("a@x", "", "org-1", ""), id("A@x", "", "org-2", "")}, []string{"a@x · org-1", "A@x · org-2"}},
		{[]ompAccount{id("a@x", "", "1", "Team"), id("a@x", "", "2", "Team")}, []string{"a@x · Team · 1", "a@x · Team · 2"}},
		{[]ompAccount{id("", "octocat", "", ""), id("", "hubot", "", "")}, []string{"octocat", "hubot"}},
		{[]ompAccount{id("a@x", "1", "", "Team"), id("b@x", "2", "", "Team")}, []string{"a@x", "b@x"}},
		{[]ompAccount{{}, {}}, []string{"", ""}},
	} {
		require.Equal(t, tc.want, ompAccountNames(tc.accounts))
	}
}

func TestOmpWindowNamesAndResets(t *testing.T) {
	limit := func(id, label, window string) string {
		return `{"id":"` + id + `","label":"` + label + `","window":{` + window + `,"durationMs":604800000,"resetsAt":1798286400000},"amount":{"usedFraction":0.2}}`
	}
	doc := ompDoc(
		`{"provider":"cline-pass","limits":[`+limit("cline-pass:5h", "ClinePass", `"label":"5 Hour"`)+`,`+limit("cline-pass:7d", "ClinePass", `"label":"Weekly"`)+`]}`,
		`{"provider":"kiro","limits":[`+limit("kiro:credits", "Credits", `"label":"Monthly"`)+`,`+limit("kiro:bonus:0", "Bonus", `"label":"Bonus","resetLabel":"expires"`)+`]}`,
		`{"provider":"muse-code","limits":[{"id":"muse:weekly","label":"Weekly","scope":{"tier":"Plus"},"amount":{"usedFraction":0.2}}]}`)
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)

	cline := ompCard(t, report, "clinepass").Windows
	require.Equal(t, []string{"ClinePass · 5 Hour", "ClinePass · Weekly"}, []string{cline[0].Label, cline[1].Label})
	kiro := ompCard(t, report, "kiro").Windows
	require.Equal(t, "Credits", kiro[0].Label)
	require.NotNil(t, kiro[0].Pace)
	require.Equal(t, "expires", kiro[1].ResetVerb)
	require.Nil(t, kiro[1].Pace, "an expiry is not the end of a usage window")
	require.Equal(t, "Plus", ompCard(t, report, "muse").Plan)
}

func TestOmpAccountWideLimitsDependOnThePlan(t *testing.T) {
	limit := func(id, scope, status string) string {
		return `{"id":"` + id + `","label":"` + id + `","scope":{` + scope + `},"amount":{"usedFraction":1},"status":"` + status + `"}`
	}
	for name, tc := range map[string]struct {
		provider, id, metadata, limits, state string
	}{
		"claude usage-billed seat":      {"anthropic", "claude", `"spendOnly":true`, limit("anthropic:extra", ``, "exhausted"), "quota_exhausted"},
		"claude seat with plan windows": {"anthropic", "claude", `"spendOnly":true`, limit("anthropic:5h", `"shared":true`, "ok") + "," + limit("anthropic:extra", ``, "exhausted"), "available"},
		"copilot free completions":      {"github-copilot", "copilot", ``, limit("copilot:chat", `"tier":"free"`, "ok") + "," + limit("copilot:completions", `"tier":"free"`, "exhausted"), "available"},
		"copilot premium":               {"github-copilot", "copilot", ``, limit("copilot:premium", `"tier":"pro"`, "exhausted"), "quota_exhausted"},
		"devin with free models":        {"devin", "devin", `"sweFree":true`, limit("devin:quota:daily", `"tier":"Pro"`, "exhausted"), "available"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(`{"provider":"` + tc.provider + `","fetchedAt":1798113600000,"metadata":{` + tc.metadata + `},"limits":[` + tc.limits + `]}`)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0), tc.id)
			require.Equal(t, tc.state, record["availability_state"])
		})
	}
}

func TestOmpFailuresKeepOtherReadings(t *testing.T) {
	doc := ompDoc(ompAt(ompCodexReport, 5*time.Minute), ompSimple("zai", "", "0.25"))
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
	pending := ompUnreadDoc(`{"provider":"anthropic","type":"oauth","email":"dev@example.com","orgName":"Example Org"}`)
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
	providers := ompOutput{Reports: []ompReport{{Provider: "cursor", Limits: []ompLimit{
		{ID: "cursor:usd:individual-auto", Amount: ompAmount{UsedFraction: new(float64)}},
		{ID: "cursor:usd:individual-plan", Amount: ompAmount{UsedFraction: new(float64)}},
	}}}}.providers(ompNow)
	windows := providers[0].card().Windows
	require.Equal(t, "Auto Usage", windows[0].Label)
	require.True(t, windows[0].Scoped)
	require.Equal(t, "Total Usage", windows[1].Label)

	merge := func(report AllProvidersReport) []ProviderUsage {
		report.mergeOmp(nil, &ompResult{status: InstallStatus{Installed: true}, providers: providers}, nil, ompNow)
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
