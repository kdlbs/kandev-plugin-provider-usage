package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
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

const ompCodexbarClaude = `[{"provider":"claude","source":"oauth","usage":{"primary":{"resetsAt":"2026-12-25T00:00:00Z","usedPercent":61,"windowMinutes":300},"loginMethod":"max","updatedAt":"2026-12-24T11:59:00Z"}}]`

func ompDoc(reports ...string) []byte {
	return []byte(`{"generatedAt":1798113600000,"reports":[` + strings.Join(reports, ",") + `],"accountsWithoutUsage":[],"disabledCredentials":[]}`)
}

// ompSimple is one account with a single 5-hour limit.
func ompSimple(provider, email, fraction string) string {
	return `{"provider":"` + provider + `","fetchedAt":1798113600000,"metadata":{"email":"` + email + `"},"limits":[
	  {"id":"` + provider + `:5h","label":"5 Hour","scope":{"provider":"` + provider + `"},"window":{"id":"5h","label":"5 Hour","durationMs":18000000,"resetsAt":1798124400000},"amount":{"usedFraction":` + fraction + `,"unit":"percent"}}]}`
}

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

func ompWarnings(record map[string]any) (warnings []string) {
	list, _ := record["warnings"].([]any)
	for _, warning := range list {
		warnings = append(warnings, warning.(string))
	}
	return warnings
}

func ompRecordOf(t *testing.T, report *AllProvidersReport, id string) (record map[string]any, partial bool) {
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

func ompRecord(t *testing.T, report *AllProvidersReport) (record map[string]any, partial bool) {
	t.Helper()
	return ompRecordOf(t, report, providerOmp)
}

func ompSignedIn(t *testing.T, p *plugin) (cards []struct {
	Provider         string
	Accounts         []string
	AccountProviders []string `json:"account_providers"`
	Windows          []UtilizationWindow
}) {
	t.Helper()
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	body := struct{ Providers any }{&cards}
	require.NoError(t, json.Unmarshal(resp.Body, &body))
	return cards
}

func TestOmpIsAProviderOfItsOwn(t *testing.T) {
	doc := ompDoc(ompCodexReport, ompClaudeReport)
	p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte(ompCodexbarClaude)}, &doc)
	report := p.pollOnce(context.Background(), 0)
	require.Len(t, report.Providers, 2, "omp's accounts get no cards of their own")

	claude := ompCard(t, report, "claude")
	require.Equal(t, "oauth", claude.Source)
	require.Len(t, claude.Windows, 1)
	require.InDelta(t, 61, claude.Windows[0].UtilizationPct, 0.001, "CodexBar's card is untouched")

	card := ompCard(t, report, providerOmp)
	var labels []string
	var accounts []int
	for _, w := range card.Windows {
		labels, accounts = append(labels, w.Label), append(accounts, w.Account)
	}
	require.Equal(t, []string{"Codex weekly", "Codex limit 2 · 5-hour", "Claude 5-hour", "Claude limit 2 · weekly"}, labels)
	require.Equal(t, []int{1, 1, 2, 2}, accounts)
	require.Equal(t, ompNow, card.FetchedAt)
	require.NotNil(t, card.Windows[0].Pace)

	signedIn := ompSignedIn(t, p)[1]
	require.Equal(t, []string{"Codex · dev@example.com · pro", "Claude · dev@example.com · Team 5x"}, signedIn.Accounts)
	require.Equal(t, "weekly", signedIn.Windows[0].AccountLabel, "the heading names the provider")
	require.Equal(t, "Claude 7 Day (Fable)", signedIn.Windows[3].Label)
	require.Empty(t, card.Windows[0].AccountLabel, "the shared snapshot is unchanged")
}

func TestOmpFollowsItsOwnSwitch(t *testing.T) {
	doc := ompDoc(ompClaudeReport)
	for name, tc := range map[string]struct {
		cfg   map[string]any
		shown bool
	}{
		"on":                              {nil, true},
		"outside CodexBar's allowlist":    {map[string]any{"codexbar_providers": "codex"}, true},
		"off":                             {map[string]any{"omp_usage_enabled": "off"}, false},
		"not set":                         {map[string]any{"omp_usage_enabled": nil}, false},
		"paused by name":                  {map[string]any{"disabled_providers": "omp"}, false},
		"another provider paused by name": {map[string]any{"disabled_providers": "claude"}, true},
	} {
		p := ompPlugin(t, tc.cfg, nil, &doc)
		ran := false
		run := p.run
		p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "omp" { // CodexBar runs at the same time
				ran = true
			}
			return run(ctx, name, args...)
		}
		require.Equal(t, tc.shown, ompCard(t, p.pollOnce(context.Background(), 0), providerOmp) != nil, name)
		require.Equal(t, tc.shown, ran, name)
	}
}

func TestOmpFailureKeepsItsLastReading(t *testing.T) {
	for name, tc := range map[string]struct {
		next  []byte
		cfg   map[string]any
		kept  bool
		error string
	}{
		"command failed":              {kept: true, error: "omp could not be run"},
		"output is not JSON":          {next: []byte("Update available"), kept: true, error: "parsing omp usage output"},
		"output is null":              {next: []byte("null"), kept: true, error: "no list of accounts"},
		"output has no lists":         {next: []byte(`{"error":"dev@example.com is unavailable"}`), kept: true, error: "no list of accounts"},
		"output has one list":         {next: []byte(`{"reports":[]}`), kept: true, error: "no list of accounts"},
		"no key was accepted":         {next: []byte(`{"reports":[],"accountsWithoutUsage":[{"provider":"opencode-go","type":"api_key","usageAuthRejected":401}]}`), kept: true, error: "could not read any"},
		"no account could be read":    {next: []byte(`{"reports":[],"accountsWithoutUsage":[{"provider":"anthropic","type":"oauth","email":"dev@example.com"}]}`), kept: true, error: "could not read any"},
		"signed out of every account": {next: ompDoc()},
		"turned off":                  {cfg: map[string]any{"omp_usage_enabled": "off"}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(ompSimple("anthropic", "a@example.com", "1"))
			first := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
			record, _ := ompRecord(t, first)
			require.Equal(t, "quota_exhausted", record["availability_state"])

			doc = tc.next
			p := ompPlugin(t, tc.cfg, nil, &doc) // CodexBar fails in every case
			p.snapshot = first
			for range 2 {
				report := p.pollOnce(context.Background(), 0)
				require.Equal(t, tc.kept, ompCard(t, report, providerOmp) != nil)
				i := slices.IndexFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == providerOmp })
				require.Equal(t, tc.error != "", i >= 0)
				if i >= 0 {
					require.Contains(t, report.Unavailable[i].Message, tc.error)
					record, partial := ompRecord(t, report)
					require.Equal(t, "telemetry_stale", record["availability_state"], "another account can have signed in")
					require.Equal(t, "telemetry_stale", record["windows"].([]any)[0].(map[string]any)["availability_state"])
					require.Equal(t, []any{"Latest provider refresh failed; cached telemetry is retained."}, record["warnings"])
					require.True(t, partial)
				}
			}
		})
	}
}

func TestOmpFailureOutputIsNeverPublished(t *testing.T) {
	t.Setenv(helperEnv, "stderr-exit")
	_, exitErr := exec.Command(os.Args[0]).Output()
	require.Contains(t, withStderr(exitErr).Error(), "config file is corrupt")
	p := ompPlugin(t, nil, nil, new([]byte))
	p.run = func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name == "omp" {
			return nil, withStderr(exitErr)
		}
		return nil, errors.New("codexbar not found")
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

func TestOmpStartFailureDoesNotPublishThePath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "octo-login")
	require.NoError(t, os.Mkdir(dir, 0o755))
	blocked := filepath.Join(dir, "blocked")
	require.NoError(t, os.WriteFile(blocked, nil, 0o600))
	for path, want := range map[string]string{filepath.Join(dir, "missing"): "file not found", blocked: "permission denied"} {
		if runtime.GOOS == "windows" && path == blocked {
			continue // Windows has no execute permission.
		}
		p := ompPlugin(t, map[string]any{"omp_usage_command": path}, nil, new([]byte))
		p.SetHost(&fakeHost{config: map[string]any{"omp_usage_enabled": "on", "omp_usage_command": path}, sessions: []pluginsdk.Session{session("s", "omp")}})
		p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == path {
				return exec.CommandContext(ctx, name, args...).Output()
			}
			return nil, errors.New("codexbar not found")
		}
		var logged bytes.Buffer
		log.SetOutput(&logged)
		published := ""
		for _, key := range []string{webhookKeyOverview, webhookKeyStatus, webhookKeySession} {
			resp, err := p.HandleWebhook(context.Background(), webhookGet(key, "task_id=task-1&active=s"))
			require.NoError(t, err)
			published += string(resp.Body)
		}
		log.SetOutput(os.Stderr)
		require.Contains(t, published, want)
		require.NotContains(t, published+logged.String(), "octo-login")
	}
}

func TestOmpVerdictReachesTheSignedInCard(t *testing.T) {
	limit := func(id, status string, used float64, reset int64) string {
		return fmt.Sprintf(`{"id":%q,"label":%q,"status":%q,"window":{"resetsAt":%d},"amount":{"usedFraction":%v}}`, id, id, status, reset, used)
	}
	later := ompNow.Add(time.Hour).UnixMilli()
	doc := ompDoc(`{"provider":"openai-codex","limits":[` + limit("Denied", "exhausted", 0.9, later) + "," + limit("Advisory", "unknown", 1, later) + "," + limit("Silent", "", 1, later) + `]}`)
	p := ompPlugin(t, nil, nil, &doc)
	reached := func() (verdicts []*bool) {
		for _, w := range ompSignedIn(t, p)[0].Windows {
			verdicts = append(verdicts, w.LimitReached)
		}
		return verdicts
	}
	yes, no := true, false
	require.Equal(t, []*bool{&yes, &no, &yes}, reached(), "the percentage decides when omp does not")
	p.now = func() time.Time { return ompNow.Add(2 * time.Hour) }
	p.run = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("offline") }
	require.Equal(t, []*bool{&no, &no, &no}, reached(), "a kept reading says nothing after the reset")
}

func TestOmpKeepsCustomNamesOfAReplacedProvider(t *testing.T) {
	limit := func(label string) string {
		return `{"id":"` + label + `","label":"` + label + `","window":{"label":"5 Hour","durationMs":18000000},"amount":{"usedFraction":0.2}}`
	}
	for provider, want := range map[string][]string{
		`"anthropic","limits":[` + limit("Requests") + "," + limit("Tokens") + "," + limit("Claude 5 Hour"): {"Requests", "Tokens", "5-hour"},
		`"openai-codex","limits":[` + limit("Requests") + "," + limit("5 hours"):                            {"Requests", "5-hour"},
	} {
		doc := ompDoc(`{"provider":` + provider + `]}`)
		var labels []string
		for _, w := range ompSignedIn(t, ompPlugin(t, nil, nil, &doc))[0].Windows {
			labels = append(labels, w.AccountLabel)
		}
		require.Equal(t, want, labels)
	}
}

func TestOmpMissingFromPath(t *testing.T) {
	doc := ompDoc(ompCodexReport)
	report := ompPlugin(t, map[string]any{"omp_usage_command": ""}, nil, &doc).pollOnce(context.Background(), 0)
	require.Contains(t, report.Unavailable, ProviderError{Provider: providerOmp, Kind: "not_configured", Message: errOmpNotFound.Error()})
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
	require.NotNil(t, ompCard(t, p.pollOnce(ctx, 0), providerOmp))
}

func TestOmpAccountsStayBehindSignIn(t *testing.T) {
	doc := ompDoc(strings.NewReplacer("Claude 5 Hour", "octo-login", "anthropic:7d:fable", "octo-login", "Claude 7 Day (Fable)", "Acme").Replace(ompClaudeReport), `{"provider":"gemini-ext","fetchedAt":1798113600000,"metadata":{"email":"octo-login","planType":"Acme plan"},"limits":[
	  {"id":"octo-login","label":"Quota for octo-login","window":{"durationMs":604800000},"scope":{"modelId":"octo-login"},"amount":{"usedFraction":0.1}},
	  {"id":"b","label":"Acme quota","amount":{"usedFraction":0.2}}]}`)
	p := ompPlugin(t, nil, nil, &doc)
	p.SetHost(&fakeHost{config: map[string]any{"omp_usage_enabled": "on", "omp_usage_command": "omp"}, sessions: []pluginsdk.Session{session("s", "omp")}})
	report := p.pollOnce(context.Background(), 0)

	read := func(key string) string {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(key, "task_id=task-1&active=s"))
		require.NoError(t, err)
		return string(resp.Body)
	}
	tool, err := json.Marshal(providerUsageProjection(report, ompNow, ompNow, "w"))
	require.NoError(t, err)
	for _, public := range []string{read(webhookKeyOverview), read(webhookKeyStatus), read(webhookKeySession), string(tool)} {
		for _, private := range []string{"octo-login", "Acme", "gemini-ext", "dev@example.com", "Example Org", "Team 5x"} {
			require.NotContains(t, public, private)
		}
	}
	require.Contains(t, read(webhookKeySession), "Limit 1 · weekly", "the session has the omp card")
	require.Contains(t, string(tool), "Account 1 · Claude 5-hour")

	card := ompSignedIn(t, p)[0]
	require.Equal(t, "gemini-ext · octo-login · Acme plan", card.Accounts[1])
	require.Equal(t, []string{"anthropic", "gemini-ext"}, card.AccountProviders)
	require.Equal(t, "Quota for octo-login", card.Windows[2].AccountLabel)
	require.Equal(t, "Claude Acme", card.Windows[1].Label, "a replaced built-in provider is shown as it is")
}

func TestOmpSessionUsesTheOmpCard(t *testing.T) {
	doc := ompDoc(ompClaudeReport)
	for name, tc := range map[string]struct{ enabled, agent, profile, want string }{
		"omp agent":                  {"on", "omp", "Claude reviewer", providerOmp},
		"named agent":                {"on", "My omp (work)", "", providerOmp},
		"profile of a custom agent":  {"on", "Custom agent", "omp reviewer", providerOmp},
		"profile of another agent":   {"on", "Claude", "omp reviewer", "claude"},
		"word that contains omp":     {"on", "Claude compact", "", "claude"},
		"omp off, follows a name":    {"off", "omp claude", "", "claude"},
		"omp off, follows a profile": {"off", "omp", "Claude reviewer", "claude"},
	} {
		s := session("s", tc.agent)
		s.AgentProfileName = tc.profile
		p := ompPlugin(t, nil, nil, &doc)
		p.SetHost(&fakeHost{config: map[string]any{"omp_usage_enabled": tc.enabled, "omp_usage_command": "omp"}, sessions: []pluginsdk.Session{s}})
		require.Equal(t, tc.want, p.resolveProvider(context.Background(), "task-1", "s"), name)
	}
}

func TestOmpSessionWithoutAccountsAsksOnce(t *testing.T) {
	doc := ompDoc()
	p := ompPlugin(t, nil, map[string][]byte{"claude": []byte(ompCodexbarClaude)}, &doc)
	p.SetHost(&fakeHost{config: map[string]any{"codexbar_command": "codexbar", "codexbar_providers": "claude", "omp_usage_enabled": "on", "omp_usage_command": "omp"}, sessions: []pluginsdk.Session{session("s", "omp")}})
	var asked atomic.Int32
	run := p.run
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "omp" || slices.Contains(args, providerOmp) {
			asked.Add(1)
		}
		return run(ctx, name, args...)
	}
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeySession, "task_id=task-1&active=s&refresh=1"))
	require.NoError(t, err)
	var body SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &body))
	require.True(t, body.Codexbar.Installed)
	require.Equal(t, providerOmp, body.Provider)
	require.Nil(t, body.Usage)
	require.Empty(t, body.Error)
	require.EqualValues(t, 1, asked.Load())
}

func TestOmpIsDetectedLikeOtherProviders(t *testing.T) {
	missing := errors.New("missing")
	for name, tc := range map[string]struct {
		onPath, folder bool
		cfg            map[string]any
		via            string
	}{
		"command on PATH":  {onPath: true, via: "cli"},
		"settings folder":  {folder: true, via: "configuration"},
		"path set by hand": {cfg: map[string]any{"omp_usage_command": "/opt/omp"}, via: "configuration"},
		"turned on":        {cfg: map[string]any{"omp_usage_enabled": "on"}, via: "configuration"},
		"absent":           {cfg: map[string]any{"omp_usage_enabled": "off"}},
	} {
		found := providerScanner{home: "/home/u", getenv: func(string) string { return "" },
			lookPath: func(command string) (string, error) {
				if tc.onPath && command == "omp" {
					return "/usr/bin/omp", nil
				}
				return "", missing
			},
			exists: func(path string) bool { return tc.folder && strings.Contains(path, ".omp") },
		}.scan(tc.cfg)
		if tc.via == "" {
			require.Empty(t, found, name)
		} else {
			require.Equal(t, []detectedProvider{{Provider: providerOmp, Via: tc.via}}, found, name)
		}
	}
}

func TestOmpAccountNames(t *testing.T) {
	doc := ompDoc(
		`{"provider":"anthropic","metadata":{"email":"a@x","orgName":"One"},"limits":[]}`,
		`{"provider":"anthropic","metadata":{"email":"A@x","orgId":"org-2"},"limits":[]}`,
		`{"provider":"openai-codex","metadata":{"email":"a@x","orgName":"One"},"limits":[]}`,
		`{"provider":"github-copilot","metadata":{"accountId":"octocat"},"limits":[{"scope":{"tier":"pro"}}]}`,
		`{"provider":"zai","limits":[]}`)
	var parsed ompOutput
	require.NoError(t, json.Unmarshal(doc, &parsed))
	require.Equal(t, []string{"Claude · a@x · One", "Claude · A@x · org-2", "Codex · a@x", "Copilot · octocat · pro", "Z.ai"}, ompAccountNames(parsed.Reports))
}

func TestOmpAccountNamesFallBackToLimits(t *testing.T) {
	doc := ompDoc(
		`{"provider":"ext-quota","fetchedAt":1798113600000,"limits":[{"label":"A","amount":{"usedFraction":0.1}},{"label":"B","scope":{"accountId":"seat-1","projectId":"project-1"},"amount":{"usedFraction":0.1}}]}`,
		`{"provider":"ext-quota","fetchedAt":1798113600000,"limits":[{"label":"A","scope":{"projectId":"project-2"},"amount":{"usedFraction":0.1}}]}`,
		`{"provider":"ext-quota","fetchedAt":1798113600000,"metadata":{"email":"a@x"},"limits":[{"label":"A","scope":{"accountId":"seat-3"},"amount":{"usedFraction":0.1}}]}`)
	p := ompPlugin(t, nil, nil, &doc)
	require.Equal(t, []string{"ext-quota · seat-1", "ext-quota · project-2", "ext-quota · a@x"}, ompSignedIn(t, p)[0].Accounts)
	public, err := json.Marshal(p.pollOnce(context.Background(), 0))
	require.NoError(t, err)
	for _, private := range []string{"seat-", "project-", "a@x"} {
		require.NotContains(t, string(public), private)
	}
}

func TestOmpAccountNamesTellSameLoginsApart(t *testing.T) {
	codex := func(ids string) string {
		return `{"provider":"openai-codex","metadata":{"email":"a@x","orgName":"free","planType":"team"` + ids + `},"limits":[]}`
	}
	doc := ompDoc(codex(`,"orgId":"ws-1","accountId":"acc-1"`), codex(`,"accountId":"acc-2"`), codex(""), codex(""),
		`{"provider":"zai","limits":[]}`, `{"provider":"zai","limits":[]}`)
	var parsed ompOutput
	require.NoError(t, json.Unmarshal(doc, &parsed))
	require.Equal(t, []string{"Codex · a@x · ws-1 · team", "Codex · a@x · acc-2 · team", "Codex · a@x · team · #1", "Codex · a@x · team · #2",
		"Z.ai · #1", "Z.ai · #2"}, ompAccountNames(parsed.Reports))
}

// The provider is out of quota only when nothing it has can still work.
func TestOmpExhaustionNeedsEveryAccount(t *testing.T) {
	spent, left := ompSimple("anthropic", "a@example.com", "1"), ompSimple("openai-codex", "a@example.com", "0.2")
	unread := func(entry string, reports ...string) []byte {
		return []byte(`{"reports":[` + strings.Join(reports, ",") + `],"accountsWithoutUsage":[` + entry + `]}`)
	}
	combined := func(provider, metadata string) []byte {
		return ompDoc(strings.Replace(ompSimple(provider, "a@example.com", "1"), `"metadata":{`, `"metadata":{"credentialIds":[1,2],`+metadata, 1))
	}
	for name, tc := range map[string]struct {
		doc             []byte
		state           string
		partial, warned bool
	}{
		"every account spent":                 {ompDoc(spent, ompSimple("openai-codex", "a@example.com", "1")), "quota_exhausted", false, false},
		"another provider has some left":      {ompDoc(spent, left), "available", false, true},
		"another account is unread":           {unread(`{"provider":"openai-codex","type":"oauth","email":"b@example.com"}`, spent), "available", true, true},
		"an API key without a quota":          {unread(`{"provider":"xai-oauth","type":"api_key"}`, spent), "available", false, true},
		"an API key with a quota":             {unread(`{"provider":"opencode-go","type":"api_key"}`, spent), "available", true, true},
		"a refused API key":                   {unread(`{"provider":"opencode-go","type":"api_key","usageAuthRejected":401}`, spent), "available", true, true},
		"the same account listed twice":       {unread(`{"provider":"anthropic","type":"oauth","email":"A@example.com"}`, spent), "quota_exhausted", false, false},
		"a refused login that looks the same": {unread(`{"provider":"anthropic","type":"oauth","email":"a@example.com","usageAuthRejected":403}`, spent), "available", true, true},
		"another organization is unread":      {unread(`{"provider":"anthropic","type":"oauth","email":"a@example.com","orgId":"o2"}`, spent), "available", true, true},
		"Claude without its limits":           {ompDoc(spent, `{"provider":"anthropic","metadata":{"email":"b@example.com"},"limits":[]}`), "available", false, true},
		"an account without a meter":          {ompDoc(spent, `{"provider":"zai","limits":[]}`), "available", false, true},
		"combined balances":                   {combined("commandcode", `"orgId":"o",`), "available", false, false},
		"combined in one organization":        {combined("anthropic", `"orgId":"o",`), "quota_exhausted", false, false},
		"extension":                           {ompDoc(ompSimple("my-extension", "a@example.com", "1")), "available", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			doc := tc.doc
			codexbar := map[string][]byte{"claude": []byte(ompCodexbarClaude)}
			report := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, codexbar, &doc).pollOnce(context.Background(), 0)
			record, partial := ompRecord(t, report)
			require.Equal(t, tc.state, record["availability_state"])
			require.Equal(t, tc.partial, partial)
			require.Equal(t, tc.warned, slices.Contains(ompWarnings(record), "One or more accounts have exhausted their quota."))
			require.Equal(t, tc.partial, ompCard(t, report, providerOmp).DetailWarning != "")
		})
	}
}

func TestOmpPaidUsageKeepsASpentPlanWorking(t *testing.T) {
	plans := map[string]struct{ plan, paid string }{
		"anthropic": {"anthropic:5h", "anthropic:extra"},
		"cursor":    {"cursor:usd:individual-overall", "cursor:usd:individual-ondemand"},
		"xai-oauth": {"xai-oauth:credits:1w", "xai-oauth:on-demand"},
	}
	for provider, limits := range plans {
		for name, tc := range map[string]struct{ paid, state string }{
			"some left":   {`"amount":{"usedFraction":0.1},"status":"ok"`, "available"},
			"without cap": {`"amount":{"used":83.46,"unit":"usd"}`, "available"},
			"also spent":  {`"amount":{"usedFraction":1},"status":"exhausted"`, "quota_exhausted"},
		} {
			doc := ompDoc(`{"provider":"` + provider + `","fetchedAt":1798113600000,"limits":[
			  {"id":"` + limits.plan + `","label":"Plan","scope":{"shared":true},"amount":{"usedFraction":1},"status":"exhausted"},
			  {"id":"` + limits.paid + `","label":"Paid",` + tc.paid + `}]}`)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
			require.Equal(t, tc.state, record["availability_state"], provider+" "+name)
			require.Equal(t, "quota_exhausted", record["windows"].([]any)[0].(map[string]any)["availability_state"], "the plan itself is spent")
			require.NotContains(t, ompWarnings(record), "One or more accounts have exhausted their quota.")
		}
	}
	for notes, state := range map[string]string{``: "quota_exhausted", `"Overage requests: 5"`: "available"} {
		doc := ompDoc(`{"provider":"github-copilot","fetchedAt":1798113600000,"limits":[{"id":"copilot:premium","label":"Premium","notes":[` + notes + `],"amount":{"usedFraction":1},"status":"exhausted"}]}`)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
		require.Equal(t, state, record["availability_state"])
	}
}

func TestOmpReachedLimitKeepsItsAmount(t *testing.T) {
	limit := func(id, remaining string) string {
		return `{"id":"` + id + `","label":"` + id + `","amount":{` + remaining + `"unit":"usd"},"status":"exhausted"}`
	}
	doc := ompDoc(`{"provider":"venice","fetchedAt":1798113600000,"limits":[` + limit("a", `"remaining":10,`) + "," + limit("b", `"remaining":-1.5,`) + "," + limit("c", ``) + `]}`)
	p := ompPlugin(t, nil, nil, &doc)
	report := p.pollOnce(context.Background(), 0)
	windows := ompSignedIn(t, p)[0].Windows
	yes, no := true, false
	for i, want := range []string{"$10.00 left", "$1.50 debt", ""} {
		require.Equal(t, want, windows[i].Detail)
		require.Equal(t, &yes, windows[i].LimitReached)
		require.Empty(t, ompCard(t, report, providerOmp).Windows[i].Detail, "amounts stay behind sign-in")
	}

	doc = ompDoc(`{"provider":"venice","fetchedAt":1798113600000,"limits":[{"id":"venice:diem","label":"DIEM","window":{"resetsAt":` +
		fmt.Sprint(ompNow.Add(time.Minute).UnixMilli()) + `},"amount":{"remaining":0,"unit":"credits"},"status":"exhausted"}]}`)
	p = ompPlugin(t, nil, nil, &doc)
	require.Equal(t, &yes, ompSignedIn(t, p)[0].Windows[0].LimitReached)
	p.now = func() time.Time { return ompNow.Add(2 * time.Minute) }
	kept := ompSignedIn(t, p)[0].Windows[0]
	require.Equal(t, &no, kept.LimitReached)
	require.Equal(t, "0 credits left", kept.Detail, "the text does not repeat a verdict that has ended")
}

func TestOmpKeepsLimitsWithoutAReading(t *testing.T) {
	doc := ompDoc(
		`{"provider":"openai-codex","fetchedAt":1798113600000,"limits":[{"id":"openai-codex:primary","label":"5 hours","window":{"durationMs":18000000,"resetsAt":1798124400000},"amount":{"unit":"percent"},"status":"unknown"}]}`,
		`{"provider":"umans","fetchedAt":1798113600000,"limits":[{"id":"umans:concurrency","label":"Concurrency","amount":{"limit":4,"unit":"requests"}}]}`,
		`{"provider":"github-copilot","fetchedAt":1798113600000,"limits":[{"id":"copilot:premium","label":"Premium","notes":["Unlimited"],"amount":{"unit":"requests"},"status":"ok"}]}`)
	p := ompPlugin(t, nil, nil, &doc)
	report := p.pollOnce(context.Background(), 0)
	windows := ompSignedIn(t, p)[0].Windows
	require.Len(t, windows, 3)
	for i, want := range [][2]string{{"5-hour", ""}, {"Concurrency", "Limit of 4 requests"}, {"Premium", "Unlimited"}} {
		require.Equal(t, want, [2]string{windows[i].AccountLabel, windows[i].Detail})
		require.True(t, windows[i].UsageUnknown)
	}
	require.Equal(t, time.UnixMilli(1798124400000).UTC(), windows[0].ResetAt)
	record, _ := ompRecord(t, report)
	require.Equal(t, "available", record["availability_state"])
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
		require.Equal(t, want, got, raw)
	}
	for _, raw := range []string{`{"unit":"requests"}`, `{"used":5,"unit":"requests"}`, `{"used":5,"limit":0,"unit":"usd"}`} {
		var amount ompAmount
		require.NoError(t, json.Unmarshal([]byte(raw), &amount))
		_, ok := amount.usedPercent()
		require.False(t, ok, raw)
	}
}

// Warning thresholds are whole percentages, compared with >=.
func TestOmpUsedPercentIsExactAtThresholds(t *testing.T) {
	limit := 100.0
	for want := 0.0; want <= 200; want++ {
		used, fraction := want, want/100
		for _, amount := range []ompAmount{{UsedFraction: &fraction}, {Used: &used, Limit: &limit}} {
			got, ok := amount.usedPercent()
			require.True(t, ok)
			require.Equal(t, want, got)
		}
	}
	for _, below := range []float64{0.5699, 0.569999, 0.9999999} {
		got, _ := ompAmount{UsedFraction: &below}.usedPercent()
		require.Less(t, got, math.Ceil(below*100), "a real fraction must stay below the threshold")
	}
}

func TestOmpVerdictDecidesExhaustion(t *testing.T) {
	limit := func(id, scope, fraction, status string) string {
		return `{"id":"` + id + `","label":"` + id + `","scope":{` + scope + `},"amount":{"usedFraction":` + fraction + `},"status":"` + status + `"}`
	}
	for name, tc := range map[string]struct {
		provider, limits, state string
	}{
		"codex paid overage": {"openai-codex", limit("openai-codex:primary", ``, "1", "warning"), "available"},
		"codex spent":        {"openai-codex", limit("openai-codex:primary", ``, "1", "exhausted"), "quota_exhausted"},
		// `omp usage` also leaves Spark out of the account's state.
		"codex spent, spark left":               {"openai-codex", limit("openai-codex:primary", `"shared":true`, "1", "exhausted") + "," + limit("openai-codex:spark:primary", `"shared":true,"modelId":"spark"`, "0.5", "ok"), "quota_exhausted"},
		"codex cap beside a plan":               {"openai-codex", limit("openai-codex:primary", ``, "0.1", "ok") + "," + limit("openai-codex:spend-cap", `"tier":"credits"`, "1", "exhausted"), "available"},
		"codex cap on its own":                  {"openai-codex", limit("openai-codex:spend-cap", `"tier":"credits"`, "0.9", "exhausted"), "quota_exhausted"},
		"devin daily quota":                     {"devin", limit("devin:quota:daily", `"tier":"Free"`, "1", "exhausted"), "quota_exhausted"},
		"devin flex credits":                    {"devin", limit("devin:quota:daily", `"tier":"Pro"`, "0.1", "ok") + "," + limit("devin:credits:flex", `"tier":"Pro"`, "1", "exhausted"), "available"},
		"cursor on-demand":                      {"cursor", limit("cursor:usd:individual-overall", ``, "0.2", "ok") + "," + limit("cursor:usd:individual-ondemand", ``, "1", "exhausted"), "available"},
		"cursor requests per model":             {"cursor", limit("cursor:usd:individual-overall", ``, "0.2", "ok") + "," + limit("cursor:requests:gpt-4", ``, "1", "exhausted"), "available"},
		"cursor older plan":                     {"cursor", limit("cursor:usd:planusage", ``, "1", "exhausted"), "quota_exhausted"},
		"neuralwatt spent credits":              {"neuralwatt", limit("neuralwatt:subscription", ``, "0.25", "ok") + "," + limit("neuralwatt:credits", ``, "1", "exhausted"), "available"},
		"neuralwatt all spent":                  {"neuralwatt", limit("neuralwatt:subscription", ``, "1", "exhausted") + "," + limit("neuralwatt:credits", ``, "1", "exhausted"), "quota_exhausted"},
		"cursor older plan beside split quotas": {"cursor", limit("cursor:usd:planusage", ``, "1", "exhausted") + "," + limit("cursor:usd:individual-auto", ``, "0.2", "ok") + "," + limit("cursor:usd:individual-api", ``, "0.1", "ok"), "available"},
		"kimi purchased quota":                  {"kimi-code", `{"id":"kimi-code:0","label":"Weekly","window":{"id":"7d"},"amount":{"usedFraction":0.28},"status":"ok"},{"id":"kimi-code:1","label":"Total quota","window":{"id":"30d"},"scope":{"shared":true},"amount":{"usedFraction":1},"status":"exhausted"}`, "available"},
		"kimi weekly quota":                     {"kimi-code-global", `{"id":"kimi-code-global:0","label":"Weekly","window":{"id":"7d"},"amount":{"usedFraction":1},"status":"exhausted"}`, "quota_exhausted"},
		"grok product":                          {"xai-oauth", limit("xai-oauth:credits:1w", ``, "0.2", "ok") + "," + limit("xai-oauth:product:api:1w", ``, "1", "exhausted"), "available"},
		"grok credits spent":                    {"xai-oauth", limit("xai-oauth:credits:1w", ``, "1", "exhausted"), "quota_exhausted"},
		"grok on-demand headroom":               {"xai-oauth", limit("xai-oauth:credits:1w", ``, "1", "exhausted") + "," + limit("xai-oauth:on-demand", ``, "0.5", "ok"), "available"},
		"claude extra usage":                    {"anthropic", limit("anthropic:5h", ``, "0.2", "ok") + "," + limit("anthropic:extra", ``, "1", "exhausted"), "available"},
		"copilot subpool":                       {"github-copilot", limit("copilot:premium", `"shared":true`, "0.2", "ok") + "," + limit("copilot:third-party", `"shared":true,"sharedGroup":"third-party"`, "1", "exhausted"), "available"},
		"muse subpool":                          {"muse-code", limit("a", `"shared":true`, "0.2", "ok") + "," + limit("b", `"shared":true,"sharedGroup":"g"`, "1", "exhausted"), "available"},
		"umans subpool":                         {"umans", limit("a", `"shared":true`, "0.2", "ok") + "," + limit("b", `"shared":true,"sharedGroup":"g"`, "1", "exhausted"), "available"},
		"unnamed model":                         {"github-copilot", limit("copilot:premium", `"shared":true`, "0.2", "ok") + "," + limit("custom", `"shared":true,"modelId":""`, "1", "exhausted"), "available"},
		"unnamed subpool":                       {"github-copilot", limit("copilot:premium", `"shared":true`, "0.2", "ok") + "," + limit("custom", `"shared":true,"sharedGroup":""`, "1", "exhausted"), "available"},
		"copilot feature":                       {"github-copilot", limit("weekly", `"shared":true`, "0.2", "ok") + "," + limit("code-review", `"tier":"code-review"`, "1", "exhausted"), "available"},
		"muse feature":                          {"muse-code", limit("weekly", `"shared":true`, "0.2", "ok") + "," + limit("code-review", `"tier":"code-review"`, "1", "exhausted"), "available"},
		"umans feature":                         {"umans", limit("weekly", `"shared":true`, "0.2", "ok") + "," + limit("code-review", ``, "1", "exhausted"), "available"},
		"cursor feature":                        {"cursor", limit("weekly", `"shared":true`, "0.2", "ok") + "," + limit("cursor:usd:individual-plan", ``, "1", "exhausted"), "available"},
		"copilot account beside a subpool":      {"github-copilot", limit("copilot:premium", `"shared":true`, "1", "exhausted") + "," + limit("copilot:third-party", `"shared":true,"sharedGroup":"third-party"`, "0.1", "ok"), "quota_exhausted"},
		"no verdict, all used":                  {"anthropic", `{"id":"a","label":"a","amount":{"used":3000000000000,"limit":3000000000000}}`, "quota_exhausted"},
		"no verdict, one token left":            {"anthropic", `{"id":"a","label":"a","amount":{"used":2999999999999,"limit":3000000000000}}`, "available"},
		"no verdict, fraction left":             {"anthropic", limit("a", ``, "0.9999999999999", ""), "available"},
		"no verdict, tiny remaining fraction":   {"anthropic", `{"id":"a","label":"a","amount":{"remainingFraction":1e-13}}`, "available"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(`{"provider":"` + tc.provider + `","fetchedAt":1798113600000,"limits":[` + tc.limits + `]}`)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
			require.Equal(t, tc.state, record["availability_state"])
		})
	}
}

func TestOmpAccountWideLimitsDependOnThePlan(t *testing.T) {
	limit := func(id, scope, status string) string {
		return `{"id":"` + id + `","label":"` + id + `","scope":{` + scope + `},"amount":{"usedFraction":1},"status":"` + status + `"}`
	}
	for name, tc := range map[string]struct {
		provider, metadata, limits, state string
	}{
		"claude usage-billed seat":      {"anthropic", `"spendOnly":true`, limit("anthropic:extra", ``, "exhausted"), "quota_exhausted"},
		"claude seat with plan windows": {"anthropic", `"spendOnly":true`, limit("anthropic:5h", `"shared":true`, "ok") + "," + limit("anthropic:extra", ``, "exhausted"), "available"},
		"copilot free completions":      {"github-copilot", ``, limit("copilot:chat", `"tier":"free"`, "ok") + "," + limit("copilot:completions", `"tier":"free"`, "exhausted"), "available"},
		"copilot premium":               {"github-copilot", ``, limit("copilot:premium", `"tier":"pro"`, "exhausted"), "quota_exhausted"},
		"devin with free models":        {"devin", `"sweFree":true`, limit("devin:quota:daily", `"tier":"Pro"`, "exhausted"), "available"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc(`{"provider":"` + tc.provider + `","fetchedAt":1798113600000,"metadata":{` + tc.metadata + `},"limits":[` + tc.limits + `]}`)
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
			require.Equal(t, tc.state, record["availability_state"])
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
		record, _ := ompRecord(t, report)
		require.Equal(t, "quota_exhausted", record["availability_state"], provider)
		require.Equal(t, "2026-12-24T12:01:00Z", record["reason"].(map[string]any)["reset_at"], provider)
		later := providerUsageProjection(report, ompNow, ompNow.Add(2*time.Minute), "w")
		for _, entry := range later["providers"].([]any) {
			if entry := entry.(map[string]any); entry["provider_id"] == providerOmp {
				require.Equal(t, "available", entry["availability_state"], provider)
			}
		}
	}
}

// configHost can fail to return the plugin's settings.
type configHost struct {
	*fakeHost
	err error
}

func (h *configHost) GetConfig(ctx context.Context) (map[string]any, error) {
	if h.err != nil {
		return nil, h.err
	}
	return h.fakeHost.GetConfig(ctx)
}

func TestOmpStaysWhenSettingsCannotBeRead(t *testing.T) {
	doc := ompDoc(ompCodexReport)
	p := ompPlugin(t, nil, nil, &doc)
	runs, run := 0, p.run
	p.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "omp" && slices.Contains(args, "usage") {
			runs++
		}
		return run(ctx, name, args...)
	}
	host := &configHost{fakeHost: p.Host().(*fakeHost), err: context.Canceled}
	p.SetHost(host)
	report := p.pollOnce(context.Background(), 0)
	require.Nil(t, ompCard(t, report, providerOmp))
	require.False(t, slices.ContainsFunc(report.Unavailable, func(e ProviderError) bool { return e.Provider == providerOmp }), "omp may be off")

	host.err = nil
	require.NotNil(t, ompCard(t, p.pollOnce(context.Background(), 0), providerOmp))
	require.Equal(t, 1, runs)

	host.err = context.Canceled
	for range 2 {
		report = p.pollOnce(context.Background(), 0)
		require.NotNil(t, ompCard(t, report, providerOmp))
		record, partial := ompRecord(t, report)
		require.Equal(t, "telemetry_stale", record["availability_state"])
		require.True(t, partial)
	}
	require.Equal(t, 1, runs, "omp does not run on unknown settings")

	host.err = nil
	record, _ := ompRecord(t, p.pollOnce(context.Background(), 0))
	require.Equal(t, "available", record["availability_state"])
	host.config = map[string]any{"codexbar_command": "codexbar", "omp_usage_enabled": "off"}
	require.Nil(t, ompCard(t, p.pollOnce(context.Background(), 0), providerOmp), "turning omp off removes it")
}

func TestOmpExhaustionEndsWhenPaidUsageRenews(t *testing.T) {
	limit := func(id string, reset time.Duration) string {
		return fmt.Sprintf(`{"id":"%s","label":"%s","window":{"resetsAt":%d},"amount":{"usedFraction":1},"status":"exhausted"}`, id, id, ompNow.Add(reset).UnixMilli())
	}
	for provider, ids := range map[string][2]string{
		"openai-codex": {"openai-codex:secondary", "openai-codex:spend-cap"},
		"anthropic":    {"anthropic:7d", "anthropic:extra"},
		"cursor":       {"cursor:usd:individual-overall", "cursor:usd:individual-ondemand"},
		"xai-oauth":    {"xai-oauth:credits:1w", "xai-oauth:on-demand"},
	} {
		t.Run(provider, func(t *testing.T) {
			// at projects one reading, taken at ompNow, a while later.
			at := func(plan, paid, after time.Duration) (state string, reset, scoped any) {
				doc := ompDoc(`{"provider":"` + provider + `","fetchedAt":1798113600000,"limits":[` + limit(ids[0], plan) + "," + limit(ids[1], paid) + `]}`)
				report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
				for _, entry := range providerUsageProjection(report, ompNow, ompNow.Add(after), "w")["providers"].([]any) {
					if entry := entry.(map[string]any); entry["provider_id"] == providerOmp {
						require.Equal(t, false, entry["stale"])
						reason, _ := entry["reason"].(map[string]any)
						return entry["availability_state"].(string), reason["reset_at"], entry["windows"].([]any)[0].(map[string]any)["scoped"]
					}
				}
				t.Fatal("no omp record")
				return "", nil, nil
			}
			state, reset, scoped := at(72*time.Hour, time.Minute, 59*time.Second)
			require.Equal(t, "quota_exhausted", state)
			require.Equal(t, "2026-12-24T12:01:00Z", reset)
			require.Equal(t, false, scoped)
			// A negative or zero renewal had already passed when omp dated the reading.
			for _, renewal := range []time.Duration{time.Minute, 0, -time.Second} {
				state, reset, scoped = at(72*time.Hour, renewal, max(renewal, 0))
				require.Equal(t, "available", state, renewal)
				require.Nil(t, reset, renewal)
				require.Equal(t, true, scoped, renewal)
			}
			state, reset, _ = at(time.Hour, 72*time.Hour, time.Minute)
			require.Equal(t, "quota_exhausted", state)
			require.Equal(t, "2026-12-24T13:00:00Z", reset, "the plan resets first")
		})
	}
}

func TestOmpEndedPeriodDoesNotExhaust(t *testing.T) {
	for reset, state := range map[time.Duration]string{-time.Minute: "available", time.Minute: "quota_exhausted"} {
		doc := ompDoc(fmt.Sprintf(`{"provider":"xai-oauth","fetchedAt":1798113600000,"limits":[{"id":"xai-oauth:credits:1w","label":"Weekly","window":{"resetsAt":%d},"amount":{"usedFraction":1},"status":"exhausted"}]}`, ompNow.Add(reset).UnixMilli()))
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
		require.Equal(t, state, record["availability_state"])
	}
}

func TestOmpEndedAlternativeHasSomethingLeft(t *testing.T) {
	limit := func(id string, reset time.Duration) string {
		return fmt.Sprintf(`{"id":"neuralwatt:%s","label":"%s","window":{"resetsAt":%d},"amount":{"remaining":0},"status":"exhausted"}`, id, id, ompNow.Add(reset).UnixMilli())
	}
	for reset, state := range map[time.Duration]string{-time.Second: "", time.Hour: "quota_exhausted"} {
		doc := ompDoc(`{"provider":"neuralwatt","fetchedAt":1798113600000,"limits":[` + limit("daily-free", reset) + "," + limit("credits", 24*time.Hour) + `]}`)
		record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
		require.Equal(t, cmp.Or(state, "available"), record["availability_state"])
	}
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
			record, _ := ompRecord(t, ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0))
			require.Equal(t, "quota_exhausted", record["availability_state"])
			reason, _ := record["reason"].(map[string]any)
			require.Equal(t, tc.want, reason["reset_at"])
		})
	}
}

func TestOmpVerdictWithoutAPercentage(t *testing.T) {
	doc := ompDoc(`{"provider":"venice","fetchedAt":1798113600000,"limits":[
	  {"id":"venice:usd","label":"USD balance","amount":{"remaining":0,"unit":"usd"},"status":"exhausted"},
	  {"id":"venice:diem-credits:epoch","label":"DIEM balance","amount":{"remaining":0,"unit":"credits"},"status":"exhausted"}]}`)
	report := ompPlugin(t, nil, nil, &doc).pollOnce(context.Background(), 0)
	require.True(t, ompCard(t, report, providerOmp).Windows[0].UsageUnknown)
	record, _ := ompRecord(t, report)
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

func TestCodexbarPartialWindowsDoNotExhaustTheProvider(t *testing.T) {
	window := func(slot string, used int) string {
		return fmt.Sprintf(`%q:{"resetsAt":"2026-12-24T15:00:00Z","usedPercent":%d,"windowMinutes":10080}`, slot, used)
	}
	// Win-CodexBar's spelling.
	port := func(used int) string {
		return fmt.Sprintf(`{"resets_at":"2026-12-24T15:00:00Z","used_percent":%d,"window_minutes":null}`, used)
	}
	for name, tc := range map[string]struct{ provider, windows, state string }{
		"claude sonnet or opus":      {"claude", window("primary", 10) + "," + window("tertiary", 100), "available"},
		"claude only sonnet or opus": {"claude", window("tertiary", 100), "available"},
		"claude session":             {"claude", window("primary", 100) + "," + window("tertiary", 10), "quota_exhausted"},
		"claude weekly":              {"claude", window("primary", 10) + "," + window("secondary", 100), "quota_exhausted"},
		"copilot premium":            {"copilot", window("primary", 100), "quota_exhausted"},
		"copilot completions":        {"copilot", window("primary", 10) + "," + window("tertiary", 100), "available"},
		// CodexBar puts Copilot Free's completions in the primary slot. Agents need chat.
		"copilot chat":              {"copilot", window("primary", 10) + "," + window("secondary", 100), "quota_exhausted"},
		"copilot only chat":         {"copilot", window("secondary", 100), "quota_exhausted"},
		"copilot port only chat":    {"copilot", `"primary":` + port(100), "quota_exhausted"},
		"copilot port chat":         {"copilot", `"primary":` + port(10) + `,"secondary":` + port(100), "quota_exhausted"},
		"copilot port completions":  {"copilot", `"primary":` + port(10) + `,"extra_rate_windows":[{"id":"completions","title":"Completions","window":` + port(100) + `}]`, "available"},
		"other provider's tertiary": {"opencodego", window("primary", 10) + "," + window("tertiary", 100), "quota_exhausted"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := ompDoc()
			p := ompPlugin(t, map[string]any{"codexbar_providers": tc.provider, "omp_usage_enabled": "off"}, map[string][]byte{
				tc.provider: []byte(`[{"provider":"` + tc.provider + `","usage":{` + tc.windows + `,"updatedAt":"2026-12-24T11:59:00Z"}}]`),
			}, &doc)
			report := p.pollOnce(context.Background(), 0)
			record, _ := ompRecordOf(t, report, tc.provider)
			require.Equal(t, tc.state, record["availability_state"])
			for _, w := range ompCard(t, report, tc.provider).Windows {
				require.Equal(t, w.sourceExtraID != "", w.Scoped, "the headline percentage is unchanged")
			}
		})
	}
}

func TestOmpResetExpiryFormats(t *testing.T) {
	local := time.Date(2026, 12, 24, 13, 0, 0, 0, time.Local)
	for expiry, want := range map[string]time.Time{
		"2026-12-24T13:00:00Z":      ompNow.Add(time.Hour),
		"2026-12-24T13:00:00.000Z":  ompNow.Add(time.Hour),
		"2026-12-24T13:00Z":         ompNow.Add(time.Hour),
		"2026-12-24T13:00:00+0000":  ompNow.Add(time.Hour),
		"2026-12-24T15:00+02:00":    ompNow.Add(time.Hour),
		"2026-12-24T15:00+0200":     ompNow.Add(time.Hour),
		"2026-12-24T13:00:00":       local,
		"2026-12-24T13:00":          local,
		"2026-12-25":                ompNow.Add(12 * time.Hour),
		"9999-12-31T23:59:59-10:00": {}, // the year 10000 in UTC
		"soon":                      {},
		"":                          {},
	} {
		resets := ompResetCredits([]byte(`{"availableCount":1,"credits":[{"status":"available","expiresAt":"` + expiry + `"}]}`))
		require.True(t, want.Equal(resets.Credits[0].ExpiresAt), "%s: %s", expiry, resets.Credits[0].ExpiresAt)
		if want.IsZero() {
			require.Equal(t, 1, *resets.remaining(ompNow.AddDate(1, 0, 0)).AvailableCount, expiry)
		} else {
			require.Equal(t, 1, *resets.remaining(want.Add(-time.Second)).AvailableCount, expiry)
			require.Equal(t, 0, *resets.remaining(want).AvailableCount, expiry)
		}
	}
}

// An extension can use values that JSON or a time cannot hold.
func TestOmpExtremeValuesDoNotBreakTheResponse(t *testing.T) {
	limit := func(window, amount string) string {
		return `{"id":"l","label":"Lifetime","window":{` + window + `},"amount":{` + amount + `}}`
	}
	doc := ompDoc(ompSimple("anthropic", "a@example.com", "0.2"), `{"provider":"ext","fetchedAt":8640000000000000,"limits":[`+strings.Join([]string{
		limit(`"resetsAt":8640000000000000,"durationMs":8640000000000000`, `"usedFraction":0.1`),
		limit(`"resetsAt":1e300,"durationMs":1e300`, `"used":1,"limit":1e-310`),
		limit(`"resetsAt":253402300799999`, `"usedFraction":1e308`),
	}, ",")+`],"resetCredits":{"availableCount":100000,"credits":[{"status":"available","remainingCount":100000}]}}`)
	p := ompPlugin(t, map[string]any{"codexbar_providers": "claude"}, map[string][]byte{"claude": []byte(ompCodexbarClaude)}, &doc)
	cards := ompSignedIn(t, p)
	require.Len(t, cards, 2)
	var windows []UtilizationWindow
	for _, card := range cards {
		if card.Provider == providerOmp {
			windows = card.Windows[1:]
		}
	}
	require.Len(t, windows, 3)
	for _, w := range windows[:2] {
		require.True(t, w.ResetAt.IsZero())
		require.Nil(t, w.WindowSeconds)
	}
	require.InDelta(t, 10, windows[0].UtilizationPct, 0.001)
	require.True(t, windows[1].UsageUnknown)
	require.Equal(t, 9999, windows[2].ResetAt.Year())
	require.True(t, windows[2].UsageUnknown)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyOverview, ""))
	require.NoError(t, err)
	require.Contains(t, string(resp.Body), `"claude"`)
	resp, err = p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Contains(t, string(resp.Body), `{"available_count":100000}`)
}

func TestOmpWindowNamesAndResets(t *testing.T) {
	limit := func(id, label, window string) string {
		return `{"id":"` + id + `","label":"` + label + `","window":{` + window + `,"durationMs":604800000,"resetsAt":1798286400000},"amount":{"usedFraction":0.2}}`
	}
	doc := ompDoc(
		`{"provider":"cline-pass","limits":[`+limit("cline-pass:5h", "ClinePass", `"label":"5 Hour"`)+`,`+limit("cline-pass:7d", "ClinePass", `"label":"Weekly"`)+`]}`,
		`{"provider":"kiro","limits":[`+limit("kiro:credits", "Credits", `"label":"Monthly"`)+`,`+limit("kiro:bonus:0", "Bonus", `"label":"Bonus","resetLabel":"expires"`)+`]}`)
	p := ompPlugin(t, nil, nil, &doc)
	windows := ompCard(t, p.pollOnce(context.Background(), 0), providerOmp).Windows
	var labels []string
	for _, w := range ompSignedIn(t, p)[0].Windows {
		labels = append(labels, w.Label)
	}
	require.Equal(t, []string{"ClinePass · 5 Hour", "ClinePass · Weekly", "Kiro Credits", "Kiro Bonus"}, labels)
	require.NotNil(t, windows[2].Pace)
	require.Equal(t, "expires", windows[3].ResetVerb)
	require.Nil(t, windows[3].Pace, "an expiry is not the end of a usage window")
}

func TestOmpShowsAccountsWithoutAPercentage(t *testing.T) {
	report := func(provider, limits string) string {
		return `{"provider":"` + provider + `","fetchedAt":1798113600000,"limits":[` + limits + `]}`
	}
	doc := ompDoc(
		report("venice", `{"id":"venice:usd","label":"USD balance","amount":{"remaining":10,"unit":"usd"},"status":"ok"}`),
		report("charm-hyper", `{"id":"c","label":"Credits","amount":{"remaining":90.126,"unit":"credits"},"status":"ok"}`),
		report("neuralwatt", `{"id":"neuralwatt:daily-free","label":"Daily","amount":{"remaining":0.004,"unit":"kwh"},"status":"ok"}`),
		report("anthropic", `{"id":"anthropic:extra","label":"Extra usage","amount":{"used":83.46,"unit":"usd"}}`),
		report("anthropic", ``),
		report("ollama", ``))
	p := ompPlugin(t, nil, nil, &doc)
	report1 := p.pollOnce(context.Background(), 0)
	card := ompSignedIn(t, p)[0]
	require.Equal(t, []string{"Venice", "Charm Hyper", "Neuralwatt", "Claude · #1", "Claude · #2", "Ollama"}, card.Accounts)
	var details []string
	for _, w := range card.Windows {
		require.True(t, w.UsageUnknown)
		details = append(details, w.Detail)
	}
	require.Equal(t, []string{"$10.00 left", "90.13 credits left", "0.004 kWh left", "$83.46 used", "No limits reported", "No limits reported"}, details)
	public, err := json.Marshal(report1)
	require.NoError(t, err)
	require.NotContains(t, string(public), "$", "amounts stay behind sign-in")
	record, _ := ompRecord(t, report1)
	require.Equal(t, "available", record["availability_state"])
	require.Empty(t, record["windows"])
}

func TestOmpShowsSavedResetsPerAccount(t *testing.T) {
	with := func(provider, resets string) string {
		return strings.Replace(ompSimple(provider, "a@example.com", "0.1"), `"limits":[`, `"resetCredits":`+resets+`,"limits":[`, 1)
	}
	doc := ompDoc(
		with("openai-codex", `{"availableCount":1,"credits":[{"id":"private-id","status":"available","expiresAt":"2026-12-26T06:21:29.647477Z"}]}`),
		ompSimple("zai", "a@example.com", "0.1"),
		with("anthropic", `{"availableCount":3,"credits":[
		  {"status":"redeemed","remainingCount":0,"expiresAt":"2027-03-09T07:59:00.000Z"},
		  {"status":"expired","remainingCount":1},
		  {"status":"available","remainingCount":1,"expiresAt":"2026-12-24T11:00:00Z"},
		  {"status":"available","remainingCount":2,"expiresAt":"2027-03-09T07:59:00.000Z"},
		  {"status":"unavailable","remainingCount":1}]}`),
		with("github-copilot", `"malformed"`),
		with("venice", `{"availableCount":2}`),
		with("anthropic", `{"availableCount":2,"credits":[{"status":"unavailable","remainingCount":2,"expiresAt":"2026-12-24T11:59:59Z"}]}`),
		with("anthropic", `{"availableCount":2,"credits":[{"status":"available","expiresAt":"2026-12-24T11:59:59Z"},{"status":"unavailable"}]}`))
	p := ompPlugin(t, nil, nil, &doc)
	report := p.pollOnce(context.Background(), 0)
	require.Len(t, ompCard(t, report, providerOmp).accountNames, 7, "resets never hide an account")
	resets := func() string {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
		require.NoError(t, err)
		var body struct {
			Providers []struct {
				Resets json.RawMessage `json:"account_reset_credits"`
			}
		}
		require.NoError(t, json.Unmarshal(resp.Body, &body))
		return string(body.Providers[0].Resets)
	}
	require.JSONEq(t, `[
	  {"available_count":1,"credits":[{"status":"available","expires_at":"2026-12-26T06:21:29.647477Z"}]},
	  null,
	  {"available_count":3,"credits":[{"status":"available","expires_at":"2027-03-09T07:59:00Z"},{"status":"available","expires_at":"2027-03-09T07:59:00Z"},{"status":"available"}]},
	  null,
	  {"available_count":2},
	  {"available_count":0},
	  {"available_count":1,"credits":[{"status":"available"}]}]`, resets())
	fetched := resets()
	p.now = func() time.Time { return time.Date(2027, 3, 9, 7, 59, 0, 0, time.UTC) }
	require.JSONEq(t, `[{"available_count":0},null,{"available_count":1,"credits":[{"status":"available"}]},null,
	  {"available_count":2},{"available_count":0},{"available_count":1,"credits":[{"status":"available"}]}]`, resets(), "a kept reading drops what expired since")
	p.now = func() time.Time { return ompNow }
	require.JSONEq(t, fetched, resets(), "reading the card does not change it")
	public, err := json.Marshal(report)
	require.NoError(t, err)
	require.NotContains(t, string(public), "available_count")
}

func TestOmpCountsSavedResetsItDoesNotList(t *testing.T) {
	resets := ompResetCredits([]byte(`{"availableCount":3,"redeemableCount":1,"credits":[{"status":"available","expiresAt":"2026-12-24T13:00:00Z"}]}`))
	require.Equal(t, 3, *resets.remaining(ompNow).AvailableCount)
	require.Len(t, resets.remaining(ompNow).Credits, 3, "the panel counts the list")
	later := resets.remaining(ompNow.Add(2 * time.Hour))
	require.Equal(t, 2, *later.AvailableCount)
	require.Equal(t, []ResetCredit{{Status: "available"}, {Status: "available"}}, later.Credits)
}

func TestOmpAmountText(t *testing.T) {
	for want, amount := range map[string]struct {
		value float64
		unit  string
	}{
		"$9.20": {9.2, "usd"}, "0.0041 kWh": {0.00412, "kwh"}, "0.0041 credits": {0.00412, "credits"},
		"1200.5 credits": {1200.5, "credits"}, "0 requests": {0, "requests"}, "3": {3, "unknown"},
	} {
		require.Equal(t, want, ompAmountText(amount.value, amount.unit))
	}
}

func TestOmpKeepsCursorsOwnLimitNames(t *testing.T) {
	doc := ompDoc(`{"provider":"cursor","fetchedAt":1798113600000,"limits":[{"id":"cursor:usd:individual-api","label":"Other Models (prepaid credit)","amount":{"usedFraction":0.2}}]}`)
	require.Equal(t, "Other Models (prepaid credit)", ompSignedIn(t, ompPlugin(t, nil, nil, &doc))[0].Windows[0].AccountLabel)
}

func TestCodexbarIsNeverAskedForOmp(t *testing.T) {
	doc := ompDoc(ompClaudeReport)
	for _, list := range []string{"omp", "omp,claude"} {
		p := ompPlugin(t, map[string]any{"codexbar_providers": list}, map[string][]byte{"claude": []byte(ompCodexbarClaude)}, &doc)
		require.NotContains(t, p.providerList(context.Background()), providerOmp)
		require.NotNil(t, p.providerList(context.Background()), "an empty list is not a full sweep")
		require.Empty(t, p.pollOnce(context.Background(), 0).Unavailable, list)
	}
}
