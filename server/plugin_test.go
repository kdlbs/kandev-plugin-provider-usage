// Package main tests. Exercises plugin.HandleWebhook end to end against a fake
// Host and an injected runner — no go-plugin spawn and no real codexbar needed,
// mirroring the other kandev plugins' test approach.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
	"github.com/stretchr/testify/require"
)

// fakeHost serves GetConfig and Sessions() — the only Host surfaces this plugin
// uses. Everything else comes from UnimplementedHostData.
type fakeHost struct {
	pluginsdk.UnimplementedHostData
	config   map[string]any
	sessions []pluginsdk.Session
}

func (h *fakeHost) GetState(context.Context, string, string, string) (map[string]any, bool, error) {
	return nil, false, nil
}
func (h *fakeHost) SetState(context.Context, string, string, string, map[string]any) error {
	return nil
}
func (h *fakeHost) DeleteState(context.Context, string, string, string) error { return nil }
func (h *fakeHost) ListState(context.Context, string, string) ([]pluginsdk.StateEntry, error) {
	return nil, nil
}
func (h *fakeHost) GetConfig(context.Context) (map[string]any, error) {
	if h.config == nil {
		return map[string]any{}, nil
	}
	return h.config, nil
}
func (h *fakeHost) RevealSecret(context.Context, string) (string, error) { return "", nil }
func (h *fakeHost) GetSecret(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (h *fakeHost) SetSecret(context.Context, string, string) error         { return nil }
func (h *fakeHost) DeleteSecret(context.Context, string) error              { return nil }
func (h *fakeHost) EmitEvent(context.Context, string, map[string]any) error { return nil }

func (h *fakeHost) Sessions() pluginsdk.SessionReader {
	return fakeSessionReader{sessions: h.sessions}
}

type fakeSessionReader struct {
	sessions []pluginsdk.Session
}

func (r fakeSessionReader) List(context.Context, pluginsdk.SessionFilter, pluginsdk.Page) ([]pluginsdk.Session, *pluginsdk.PageInfo, error) {
	return r.sessions, nil, nil
}
func (r fakeSessionReader) CodeStats(context.Context, pluginsdk.SessionFilter, pluginsdk.Page) ([]pluginsdk.SessionCodeStats, *pluginsdk.PageInfo, error) {
	return nil, nil, nil
}

func noLookPath(string) (string, error) { return "", errors.New("not found") }

// newTestPlugin wires a plugin with a scripted runner, no PATH lookup, and a
// downloader that never hits the network (so an unconfigured resolve fails
// cleanly instead of downloading). Pass config {"codexbar_command":"codexbar"} to select
// the settings source.
func newTestPlugin(t *testing.T, config map[string]any, sessions []pluginsdk.Session, run runner) *plugin {
	t.Helper()
	p := newPlugin()
	p.cursor = nil         // Cursor auth and HTTP are opted into by integration tests.
	p.scanProviders = nil  // Tests never discover the developer's installed providers.
	p.disablePoller = true // build the snapshot synchronously in the webhook path
	p.lookPath = noLookPath
	p.run = run
	p.dl = &downloader{
		cacheDir: t.TempDir(),
		platform: "linux-amd64",
		fetch: func(context.Context, string) (io.ReadCloser, error) {
			return nil, errors.New("no network in tests")
		},
	}
	// Default: Augment API is never reached in tests unless a test opts in.
	p.httpPost = func(context.Context, string, string, []byte) (int, []byte, error) {
		return 0, nil, errors.New("no augment network in tests")
	}
	// Default: Mistral billing is never reached and no Vibe login resolves,
	// so existing tests see no mistral reading unless they opt in.
	p.httpGet = func(context.Context, string, string) (int, []byte, error) {
		return 0, nil, errors.New("no mistral network in tests")
	}
	p.mistralResolve = func() mistralCredential { return mistralCredential{state: mistralCredSetup} }
	p.SetHost(&fakeHost{config: config, sessions: sessions})
	return p
}

func webhookGet(key, query string) *pluginsdk.WebhookRequest {
	return &pluginsdk.WebhookRequest{WebhookKey: key, Method: "GET", Query: query}
}

// usageRunner answers `--version` probes and returns `out`/`err` for any usage
// run, counting usage invocations atomically (the providers path runs providers
// concurrently).
func usageRunner(usageCalls *int32, out []byte, err error) runner {
	return func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "--version" {
			return []byte("CodexBar 0.45.2\n"), nil
		}
		if usageCalls != nil {
			atomic.AddInt32(usageCalls, 1)
		}
		return out, err
	}
}

// providerRunner returns per-provider output keyed by the `--provider` value; a
// provider absent from the map returns an exec error (unavailable).
func providerRunner(usageCalls *int32, byProvider map[string][]byte) runner {
	return func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "--version" {
			return []byte("CodexBar 0.45.2\n"), nil
		}
		if usageCalls != nil {
			atomic.AddInt32(usageCalls, 1)
		}
		if out, ok := byProvider[argValue(args, "--provider")]; ok {
			return out, nil
		}
		return []byte("[]"), errors.New("exit status 1")
	}
}

func argValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func codexbarConfig(extra map[string]any) map[string]any {
	cfg := map[string]any{"codexbar_command": "codexbar"}
	for k, v := range extra {
		cfg[k] = v
	}
	return cfg
}

func sampleAll() []byte {
	return []byte("[" + sampleClaudeInner() + "," + sampleCodexEntry + "," + sampleCursorError + "]")
}

// sampleClaudeInner returns the single claude entry (without array brackets).
func sampleClaudeInner() string {
	entries, _ := parseCodexbarUsage([]byte(sampleClaudeJSON))
	b, _ := json.Marshal(entries[0])
	return string(b)
}

func session(id, provider string) pluginsdk.Session {
	return pluginsdk.Session{ID: id, TaskID: "task-1", AgentDisplayName: provider}
}

// --- status webhook -----------------------------------------------------------

func TestHandleWebhook_UnknownKey(t *testing.T) {
	p := newTestPlugin(t, nil, nil, usageRunner(nil, nil, nil))
	resp, err := p.HandleWebhook(context.Background(), webhookGet("nope", ""))
	require.NoError(t, err)
	require.Equal(t, int32(404), resp.Status)
}

func TestHandleWebhook_Status(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(nil), nil, usageRunner(nil, nil, nil))
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyStatus, ""))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)

	var status InstallStatus
	require.NoError(t, json.Unmarshal(resp.Body, &status))
	require.True(t, status.Installed)
	require.Equal(t, "0.45.2", status.Version)
	require.Equal(t, sourceSettings, status.Source)
}

func TestHandleWebhook_StatusDegradesWhenMissing(t *testing.T) {
	// No config command + not on PATH + no-network downloader -> unresolved.
	run := func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("should not run")
	}
	p := newTestPlugin(t, nil, nil, run)
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyStatus, ""))
	require.NoError(t, err)

	var status InstallStatus
	require.NoError(t, json.Unmarshal(resp.Body, &status))
	require.False(t, status.Installed)
	require.Equal(t, sourceDownload, status.Source)
	require.Contains(t, status.Error, "no network", "download failure surfaced as degraded status")
}

// --- providers webhook --------------------------------------------------------

// perProviderRunner maps the three sample providers by their --provider value;
// everything else (e.g. the rest of the default set) errors → unavailable.
func perProviderRunner(calls *int32) runner {
	return providerRunner(calls, map[string][]byte{
		"claude": []byte("[" + sampleClaudeInner() + "]"),
		"codex":  []byte("[" + sampleCodexEntry + "]"),
		"cursor": []byte("[" + sampleCursorError + "]"),
	})
}

func TestHandleWebhook_ProvidersPartitions(t *testing.T) {
	var calls int32
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude, codex, cursor"})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(&calls))

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.True(t, report.Codexbar.Installed)
	require.Len(t, report.Providers, 2, "claude + codex have usage")
	require.Len(t, report.Unavailable, 1, "cursor reports an error entry")
	require.Equal(t, "cursor", report.Unavailable[0].Provider)
	require.Equal(t, defaultWarnThreshold, report.WarnThreshold)
	require.Equal(t, defaultHighThreshold, report.HighThreshold)
	// >= 3: each provider is queried once; providers with no usage on the fast
	// oauth source are retried once on the default source.
	require.GreaterOrEqual(t, calls, int32(3))
}

func TestHandleWebhook_ProvidersDefaultSet(t *testing.T) {
	var calls int32
	// No `providers` config -> the curated default set is queried; providers
	// absent from the runner map surface as unavailable.
	p := newTestPlugin(t, codexbarConfig(nil), nil, perProviderRunner(&calls))

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.GreaterOrEqual(t, calls, int32(len(defaultProviders)), "at least one run per default provider")
	require.Len(t, report.Providers, 2, "only claude + codex have usage in the default set")
	// cursor (error entry) + the default providers with no mapping are unavailable.
	require.NotEmpty(t, report.Unavailable)
}

// TestConfiguredProviders_AliasesLegacyOpenCode covers the upgrade path: an
// allowlist saved as `opencode` (codexbar's old browser-cookie id) must keep
// polling the opencodego provider the plugin now uses.
func TestConfiguredProviders_AliasesLegacyOpenCode(t *testing.T) {
	var calls int32
	var polled []string
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "--version" {
			return []byte("CodexBar 0.45.2\n"), nil
		}
		atomic.AddInt32(&calls, 1)
		polled = append(polled, argValue(args, "--provider"))
		return []byte("[]"), nil
	}
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "opencode"})
	p := newTestPlugin(t, cfg, nil, run)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)
	require.GreaterOrEqual(t, calls, int32(1))
	require.NotEmpty(t, polled)
	for _, provider := range polled {
		require.Equal(t, "opencodego", provider, "legacy opencode allowlist entry canonicalized to opencodego")
	}
}

func TestHandleWebhook_ProvidersAllSweep(t *testing.T) {
	var calls int32
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "all"})
	p := newTestPlugin(t, cfg, nil, usageRunner(&calls, sampleAll(), nil))

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, int32(1), calls, `"all" is a single codexbar sweep`)
	require.Len(t, report.Providers, 2)
	require.Len(t, report.Unavailable, 1)
}

func TestQueryProvidersClassifiesHardCommandFailures(t *testing.T) {
	const notInstalled = "Provider not installed: Codex auth.json not found"
	for _, tc := range []struct {
		name      string
		providers []string
		provider  string
		message   string
		want      string
	}{
		{name: "all sweep auth failure", providers: nil, provider: providersAll, message: notInstalled, want: "not_configured"},
		{name: "fast provider auth failure", providers: []string{"codex"}, provider: "codex", message: notInstalled, want: "not_configured"},
		{name: "unknown failure remains unavailable", providers: []string{"codex"}, provider: "codex", message: "exit status 1", want: "provider_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlugin()
			p.run = func(context.Context, string, ...string) ([]byte, error) {
				return nil, errors.New(tc.message)
			}
			report := &AllProvidersReport{}
			p.queryProviders(context.Background(), resolvedCommand{Argv: []string{"codexbar"}}, tc.providers, report)
			require.Len(t, report.Unavailable, 1)
			require.Equal(t, tc.provider, report.Unavailable[0].Provider)
			require.Equal(t, tc.want, report.Unavailable[0].Kind)
			require.Contains(t, report.Unavailable[0].Message, tc.message)
		})
	}
}

func TestHandleWebhook_ProvidersDegradesWhenMissing(t *testing.T) {
	run := func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("exec: codexbar: not found")
	}
	p := newTestPlugin(t, codexbarConfig(nil), nil, run)

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status, "a missing CLI is a degraded report, not a 500")

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.False(t, report.Codexbar.Installed, "probe fails -> degraded")
	require.Empty(t, report.Providers)
	require.Empty(t, report.Unavailable, "no providers are queried once the probe fails")
}

func TestHandleWebhook_ProvidersCached(t *testing.T) {
	var calls int32
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude"})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(&calls))
	ctx := context.Background()

	_, err := p.HandleWebhook(ctx, webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	_, err = p.HandleWebhook(ctx, webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, int32(1), calls, "second hit inside TTL serves the cache")

	_, err = p.HandleWebhook(ctx, webhookGet(webhookKeyProviders, "refresh=1"))
	require.NoError(t, err)
	require.Equal(t, int32(2), calls, "refresh=1 bypasses the cache")
}

// --- session webhook ----------------------------------------------------------

func TestSessionFallbackCachesGeminiUntilRefresh(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload []byte
		failed  bool
	}{
		{"usage", []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`), false},
		{"empty result", []byte(`[]`), false},
		{"provider error", []byte(`[{"provider":"gemini","error":{"message":"Sign in required"}}]`), true},
		{"command failure", []byte(`broken output`), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
				[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, providerRunner(&calls, map[string][]byte{
					"codex": []byte("[" + sampleCodexEntry + "]"), "gemini": tc.payload,
				}))
			ctx := context.Background()
			original := p.pollOnce(ctx, 0)
			var first SessionUsageReport
			require.NoError(t, json.Unmarshal(p.sessionJSON(ctx, "task-1", "gemini-session", false), &first))
			require.Equal(t, tc.failed, first.Error != "")
			if tc.name == "usage" {
				require.Equal(t, 25.0, first.Usage.Windows[0].UtilizationPct)
			} else {
				require.Nil(t, first.Usage)
			}
			afterFirst := atomic.LoadInt32(&calls)
			var again SessionUsageReport
			require.NoError(t, json.Unmarshal(p.sessionJSON(ctx, "task-1", "gemini-session", false), &again))
			require.Equal(t, afterFirst, atomic.LoadInt32(&calls), "repeated hovers must reuse the fallback, including failures")
			require.Equal(t, first.Usage, again.Usage)
			require.Equal(t, first.Error, again.Error)
			current, _ := p.currentSnapshot()
			require.Len(t, current.Providers, 1, "session fallbacks must not alter the background report")
			require.Empty(t, current.Unavailable, "an empty session result is not a provider failure")
			require.Len(t, original.Providers, 1, "publishing a fallback must not mutate a previously served snapshot")
			require.Empty(t, original.Unavailable)
			p.sessionJSON(ctx, "task-1", "gemini-session", true)
			require.Greater(t, atomic.LoadInt32(&calls), afterFirst, "explicit refresh must rebuild fallback usage")
		})
	}
}

func TestSessionFallbackDoesNotWaitForPoll(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
		[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, providerRunner(nil, map[string][]byte{
			"codex":  []byte("[" + sampleCodexEntry + "]"),
			"gemini": []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`),
		}))
	p.pollOnce(context.Background(), 0)
	p.pollMu.Lock()
	done := make(chan struct{})
	response := make(chan []byte, 1)
	go func() {
		defer close(done)
		response <- p.sessionJSON(context.Background(), "task-1", "gemini-session", false)
	}()
	select {
	case raw := <-response:
		var report SessionUsageReport
		require.NoError(t, json.Unmarshal(raw, &report))
		require.Equal(t, 25.0, report.Usage.Windows[0].UtilizationPct)
	case <-time.After(time.Second):
		t.Error("session read waited behind the background poll")
	}
	p.pollMu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("session read did not finish after the poll lock was released")
	}
}

func TestSessionFallbackWaitIsCancellable(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var geminiCalls atomic.Int32
	base := providerRunner(nil, map[string][]byte{
		"codex":  []byte("[" + sampleCodexEntry + "]"),
		"gemini": []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`),
	})
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
		[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, func(ctx context.Context, command string, args ...string) ([]byte, error) {
			if argValue(args, "--provider") == "gemini" && geminiCalls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return base(ctx, command, args...)
		})
	p.pollOnce(context.Background(), 0)
	leaderDone := make(chan struct{})
	go func() {
		defer close(leaderDone)
		p.sessionJSON(context.Background(), "task-1", "gemini-session", false)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("provider lookup did not start")
	}
	defer func() {
		close(release)
		select {
		case <-leaderDone:
		case <-time.After(time.Second):
			t.Error("provider lookup did not finish after release")
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan []byte, 1)
	go func() { waiter <- p.sessionJSON(ctx, "task-1", "gemini-session", false) }()
	cancel()
	select {
	case raw := <-waiter:
		var report SessionUsageReport
		require.NoError(t, json.Unmarshal(raw, &report))
		require.Nil(t, report.Usage)
		require.Contains(t, report.Error, "cancel")
	case <-time.After(time.Second):
		t.Error("cancelled waiter remained blocked behind another query")
	}
	require.EqualValues(t, 1, geminiCalls.Load())
}

type observedDoneContext struct {
	context.Context
	observed chan struct{}
	once     sync.Once
}

func (c *observedDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Done()
}

func TestCancelledSessionFallbackLeaderDoesNotFailLiveWaiters(t *testing.T) {
	entered := make(chan struct{})
	var attempts atomic.Int32
	base := providerRunner(nil, map[string][]byte{
		"codex":  []byte("[" + sampleCodexEntry + "]"),
		"gemini": []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`),
	})
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
		[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, func(ctx context.Context, command string, args ...string) ([]byte, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if argValue(args, "--provider") == "gemini" && attempts.Add(1) == 1 {
				close(entered)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return base(ctx, command, args...)
		})
	p.pollOnce(context.Background(), 0)
	leaderCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	leader := make(chan []byte, 1)
	go func() { leader <- p.sessionJSON(leaderCtx, "task-1", "gemini-session", false) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("leader lookup did not start")
	}
	readResponse := func(label string, responses <-chan []byte) []byte {
		t.Helper()
		select {
		case raw := <-responses:
			return raw
		case <-time.After(time.Second):
			t.Fatalf("%s did not finish after leader cancellation", label)
			return nil
		}
	}
	responses := make(chan []byte, 2)
	for range 2 {
		ctx := &observedDoneContext{Context: context.Background(), observed: make(chan struct{})}
		go func() { responses <- p.sessionJSON(ctx, "task-1", "gemini-session", false) }()
		select {
		case <-ctx.observed:
		case <-time.After(time.Second):
			t.Fatal("live waiter did not join the in-flight lookup")
		}
	}
	cancel()
	for range 2 {
		var report SessionUsageReport
		require.NoError(t, json.Unmarshal(readResponse("live waiter", responses), &report))
		require.Empty(t, report.Error)
		require.NotNil(t, report.Usage)
		require.Equal(t, 25.0, report.Usage.Windows[0].UtilizationPct)
	}
	var cancelled SessionUsageReport
	require.NoError(t, json.Unmarshal(readResponse("cancelled leader", leader), &cancelled))
	require.Contains(t, cancelled.Error, "cancel")
	require.EqualValues(t, 2, attempts.Load(), "live waiters must share one replacement query")
}

func TestSessionFallbackInvalidatedByFailedPoll(t *testing.T) {
	base := providerRunner(nil, map[string][]byte{
		"codex":  []byte("[" + sampleCodexEntry + "]"),
		"gemini": []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`),
	})
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
		[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, base)
	ctx := context.Background()
	var before SessionUsageReport
	require.NoError(t, json.Unmarshal(p.sessionJSON(ctx, "task-1", "gemini-session", false), &before))
	require.NotNil(t, before.Usage)
	p.run = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("codexbar unavailable")
	}
	p.pollOnce(ctx, 0)
	var after SessionUsageReport
	require.NoError(t, json.Unmarshal(p.sessionJSON(ctx, "task-1", "gemini-session", false), &after))
	require.False(t, after.Codexbar.Installed)
	require.Nil(t, after.Usage, "a failed poll must also invalidate the separate session cache")
}

func TestConcurrentSessionFallbacksShareOneQuery(t *testing.T) {
	var calls int32
	p := newTestPlugin(t, codexbarConfig(map[string]any{configKeyProviders: "codex"}),
		[]pluginsdk.Session{session("gemini-session", "Gemini CLI")}, providerRunner(&calls, map[string][]byte{
			"codex":  []byte("[" + sampleCodexEntry + "]"),
			"gemini": []byte(`[{"provider":"gemini","usage":{"primary":{"usedPercent":25}}}]`),
		}))
	p.pollOnce(context.Background(), 0)
	before := atomic.LoadInt32(&calls)
	start := make(chan struct{})
	responses := make(chan []byte, 8)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			<-start
			responses <- p.sessionJSON(context.Background(), "task-1", "gemini-session", false)
		})
	}
	close(start)
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("concurrent session reads did not finish")
	}
	close(responses)
	for raw := range responses {
		var report SessionUsageReport
		require.NoError(t, json.Unmarshal(raw, &report))
		require.Empty(t, report.Error)
		require.Equal(t, 25.0, report.Usage.Windows[0].UtilizationPct)
	}
	require.Equal(t, before+1, atomic.LoadInt32(&calls))
}

func TestHandleWebhook_SessionResolvesProvider(t *testing.T) {
	// The chat icon serves from the same polled snapshot as the Settings page.
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, codexbarConfig(nil), sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "claude", report.Provider)
	require.True(t, report.Codexbar.Installed)
	require.NotNil(t, report.Usage)
	require.Equal(t, "claude", report.Usage.Provider)
	require.NotEmpty(t, report.Usage.Windows)
}

func TestHandleWebhook_SessionUnknownProvider(t *testing.T) {
	sessions := []pluginsdk.Session{session("kandev-sess", "Mystery Agent")}
	p := newTestPlugin(t, codexbarConfig(nil), sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "", report.Provider)
	require.Nil(t, report.Usage)
	require.True(t, report.Codexbar.Installed, "still reports codexbar status")
}

func TestHandleWebhook_SessionProviderError(t *testing.T) {
	// cursor is in the default polled set and reports an error entry in the
	// snapshot; the session picks that up as its error.
	sessions := []pluginsdk.Session{session("kandev-sess", "Cursor Agent")}
	p := newTestPlugin(t, codexbarConfig(nil), sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "cursor", report.Provider)
	require.Nil(t, report.Usage)
	require.Contains(t, report.Error, "Cursor")
}

func TestHandleWebhook_SessionOnDemandForUnpolledProvider(t *testing.T) {
	// Operator narrowed the polled set to codex, but the session runs claude —
	// the snapshot doesn't cover it, so the session fetches claude on demand.
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "codex"})
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, cfg, sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "claude", report.Provider)
	require.NotNil(t, report.Usage, "claude fetched on demand though outside the polled set")
	require.Equal(t, "claude", report.Usage.Provider)
}

func TestHandleWebhook_SessionOnDemandReportsCommandError(t *testing.T) {
	// A hard command error outside the polled set must reach the session card,
	// instead of returning an empty report after logging the error only.
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "--version" {
			return []byte("CodexBar 0.45.2\n"), nil
		}
		return nil, errors.New("exec: codexbar: crashed")
	}
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "codex"})
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, cfg, sessions, run)

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "claude", report.Provider)
	require.Contains(t, report.Error, "running codexbar")
}

func TestHandleWebhook_SessionThresholdsFromConfig(t *testing.T) {
	cfg := codexbarConfig(map[string]any{"display_threshold_warn": 60.0, "display_threshold_high": 85.0})
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, cfg, sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeySession, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)

	var report SessionUsageReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, 60.0, report.WarnThreshold)
	require.Equal(t, 85.0, report.HighThreshold)
}

func TestSessionAndProvidersShareSnapshot(t *testing.T) {
	// A session read serves the snapshot built by the first read; a second read
	// (session or providers) doesn't re-run codexbar until a refresh.
	var calls int32
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, codexbarConfig(nil), sessions, perProviderRunner(&calls))
	ctx := context.Background()
	q := "task_id=task-1&active=kandev-sess"

	_, err := p.HandleWebhook(ctx, webhookGet(webhookKeySession, q))
	require.NoError(t, err)
	first := atomic.LoadInt32(&calls)
	require.Positive(t, first, "first read builds the snapshot")

	_, err = p.HandleWebhook(ctx, webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, first, atomic.LoadInt32(&calls), "providers read serves the same snapshot")

	_, err = p.HandleWebhook(ctx, webhookGet(webhookKeySession, q+"&refresh=1"))
	require.NoError(t, err)
	require.Greater(t, atomic.LoadInt32(&calls), first, "refresh=1 rebuilds the snapshot")
}

func TestHandleWebhook_ProvidersIncludesAugment(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers": "codex", // keep the codexbar set tiny
		"augment_api_token":  "tok",
		"augment_email":      "a@b.com",
	})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))
	p.now = midMonth
	p.httpPost = fakePoster(nil, map[string]postResp{
		"/cost-analytics":            {200, augCostSample},
		"/get-user-budget-overrides": {200, `{"overrides":[]}`},
	})

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	var aug *ProviderUsage
	for i := range report.Providers {
		if report.Providers[i].Provider == "augment" {
			aug = &report.Providers[i]
		}
	}
	require.NotNil(t, aug, "augment appears alongside codexbar providers")
	require.Equal(t, "959,232 credits this month", aug.Detail)
	require.Len(t, aug.Windows, 1, "credits plan gets the 2.5M default budget bar")
	require.InDelta(t, 959232.0/2_500_000*100, aug.Windows[0].UtilizationPct, 1e-9)
}

func TestAugmentDefaultBudget(t *testing.T) {
	require.Equal(t, defaultAugmentCreditsBudget, augmentDefaultBudget(augmentResourceCredits))
	require.Zero(t, augmentDefaultBudget(augmentResourceUSD))
}

func TestHandleWebhook_AugmentErrorIsUnavailable(t *testing.T) {
	cfg := codexbarConfig(map[string]any{
		"codexbar_providers": "codex",
		"augment_api_token":  "tok",
		"augment_email":      "a@b.com",
	})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))
	p.now = midMonth
	p.httpPost = fakePoster(nil, map[string]postResp{
		"/cost-analytics": {400, `{"error":{"message":"user_email(s) not found"}}`},
	})

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	var found bool
	for _, e := range report.Unavailable {
		if e.Provider == "augment" {
			found = true
			require.Contains(t, e.Message, "not found")
		}
	}
	require.True(t, found, "an augment fetch error lists it as unavailable")
}

func TestHandleWebhook_NoAugmentWithoutConfig(t *testing.T) {
	// Without a token/email, the Augment API is never called (poster would error).
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "codex"}), nil, perProviderRunner(nil))
	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	for _, pr := range report.Providers {
		require.NotEqual(t, "augment", pr.Provider)
	}
	for _, e := range report.Unavailable {
		require.NotEqual(t, "augment", e.Provider)
	}
}

func TestHandleWebhook_Overview(t *testing.T) {
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	p := newTestPlugin(t, codexbarConfig(nil), sessions, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(),
		webhookGet(webhookKeyOverview, "task_id=task-1&active=kandev-sess"))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)

	var report OverviewReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "claude", report.CurrentProvider, "resolves the session's provider")
	require.Equal(t, []string{"claude"}, report.PillProviders, "pill defaults to the current provider")
	require.NotNil(t, report.AllProvidersReport)
	// The snapshot fields are flattened alongside current_provider.
	var flat map[string]any
	require.NoError(t, json.Unmarshal(resp.Body, &flat))
	require.Contains(t, flat, "providers")
	require.Contains(t, flat, "current_provider")
	require.NotEmpty(t, report.Providers)
}

// A page-wide toolbar has workspace context but no task or active session.
func TestHandleWebhook_OverviewWithoutSession(t *testing.T) {
	var calls int32
	p := newTestPlugin(t, codexbarConfig(nil), []pluginsdk.Session{session("unrelated", "Claude Code")}, perProviderRunner(&calls))
	for _, query := range []string{"", "task_id=&active=", "task_id=&active=&refresh=1"} {
		before := atomic.LoadInt32(&calls)
		resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyOverview, query))
		require.NoError(t, err)
		require.Equal(t, int32(200), resp.Status)
		var report OverviewReport
		require.NoError(t, json.Unmarshal(resp.Body, &report))
		require.Empty(t, report.CurrentProvider, "must not borrow an unrelated session")
		require.Empty(t, report.PillProviders, "status-bar current selection stays unscoped")
		require.NotEmpty(t, report.Providers, "toolbar can select from account snapshots")
		if strings.Contains(query, "refresh=1") {
			require.Greater(t, atomic.LoadInt32(&calls), before)
		} else if before > 0 {
			require.Equal(t, before, atomic.LoadInt32(&calls), "warm reads reuse the snapshot")
		}
	}
}

func TestOverviewPillProviders(t *testing.T) {
	sessions := []pluginsdk.Session{session("kandev-sess", "Claude Code")}
	byProvider := map[string][]byte{
		"claude":     []byte("[" + sampleClaudeInner() + "]"),
		"codex":      []byte("[" + sampleCodexEntry + "]"),
		"opencodego": []byte("[" + sampleOpenCodeGoEntry + "]"),
	}
	cases := []struct {
		name      string
		providers string
		pill      string
		want      []string
	}{
		{"default is current", "claude,codex", "", []string{"claude"}},
		{"current + explicit", "claude,codex", "current, codex", []string{"claude", "codex"}},
		{"all", "claude,codex", "all", []string{"claude", "codex"}},
		{"drops unavailable + dedupes", "claude,codex", "codex, codex, gemini", []string{"codex"}},
		{"legacy opencode aliases to opencodego", "opencodego", "opencode", []string{"opencodego"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{"codexbar_providers": c.providers, "display_pill_providers": c.pill})
			p := newTestPlugin(t, cfg, sessions, providerRunner(nil, byProvider))
			resp, err := p.HandleWebhook(context.Background(),
				webhookGet(webhookKeyOverview, "task_id=task-1&active=kandev-sess"))
			require.NoError(t, err)
			var report OverviewReport
			require.NoError(t, json.Unmarshal(resp.Body, &report))
			require.Equal(t, c.want, report.PillProviders)
		})
	}
}

func TestOverviewStatusBarMode(t *testing.T) {
	cases := []struct {
		name string
		mode any
		want string
	}{
		{name: "defaults off", want: "off"},
		{name: "percentage is opt in", mode: "percentage", want: "percentage"},
		{name: "meter is opt in", mode: "meter", want: "meter"},
		{name: "both is opt in", mode: "both", want: "both"},
		{name: "mode is normalized", mode: " BOTH ", want: "both"},
		{name: "unknown value stays off", mode: "unexpected", want: "off"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude"})
			if c.mode != nil {
				cfg["display_status_bar_mode"] = c.mode
			}
			p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))

			resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyOverview, ""))
			require.NoError(t, err)
			var report map[string]any
			require.NoError(t, json.Unmarshal(resp.Body, &report))
			require.Equal(t, c.want, report["status_bar_mode"])
		})
	}
}

func TestProvidersStatusBarMode(t *testing.T) {
	p := newTestPlugin(t, codexbarConfig(map[string]any{
		"codexbar_providers":      "claude",
		"display_status_bar_mode": "both",
	}), nil, perProviderRunner(nil))

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	var report map[string]any
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.Equal(t, "both", report["status_bar_mode"])
}

func TestProvidersTopBarModeSetting(t *testing.T) {
	for mode, want := range map[string]string{
		"": "highest", "highest": "highest", "rings": "rings",
		"percentages": "percentages", " Both ": "both", "unexpected": "highest",
	} {
		t.Run(mode, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude"})
			if mode != "" {
				cfg[configKeyTopBarMode] = mode
			}
			p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))

			resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
			require.NoError(t, err)
			var report map[string]any
			require.NoError(t, json.Unmarshal(resp.Body, &report))
			require.Equal(t, want, report["top_bar_mode"])
		})
	}
}

func TestProvidersFollowSessionSetting(t *testing.T) {
	for _, tt := range []struct {
		name string
		mode string
		want bool
	}{
		{name: "default", want: true},
		{name: "explicit on", mode: "on", want: true},
		{name: "explicit off", mode: "off", want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude"})
			if tt.mode != "" {
				cfg[configKeyFollowSession] = tt.mode
			}
			p := newTestPlugin(t, cfg, nil, perProviderRunner(nil))

			resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
			require.NoError(t, err)
			var report map[string]any
			require.NoError(t, json.Unmarshal(resp.Body, &report))
			require.Equal(t, tt.want, report["follow_session"])
		})
	}
}

// TestHandleWebhook_ProvidersReportsInstallFailure covers what the Settings card
// renders when the auto-download can't run: the raw error, the stage it failed
// at, and the hint that names the operator's next step.
func TestHandleWebhook_ProvidersReportsInstallFailure(t *testing.T) {
	p := newTestPlugin(t, map[string]any{}, nil, nil) // empty config + no PATH -> download path
	p.dl.platform = "linux-386"                       // no prebuilt CLI exists for this one

	resp, err := p.HandleWebhook(context.Background(), webhookGet(webhookKeyProviders, ""))
	require.NoError(t, err)
	require.Equal(t, int32(200), resp.Status)

	var report AllProvidersReport
	require.NoError(t, json.Unmarshal(resp.Body, &report))
	require.False(t, report.Codexbar.Installed)
	require.Equal(t, sourceDownload, report.Codexbar.Source)
	require.Equal(t, stageResolve, report.Codexbar.Stage)
	require.Contains(t, report.Codexbar.Error, "no prebuilt CLI for linux-386")
	require.Contains(t, report.Codexbar.Hint, "No prebuilt codexbar CLI is published for this platform")
}

// TestWithStderr keeps a failing codexbar's reason visible: exec.Cmd.Output()
// reports only "exit status N", while its stderr holds the actual cause.
func TestWithStderr(t *testing.T) {
	t.Setenv(helperEnv, "stderr-exit")
	_, err := exec.Command(os.Args[0]).Output()
	require.Error(t, err)
	require.Equal(t, "exit status 3: config file is corrupt", withStderr(err).Error())

	plain := errors.New("fork/exec /opt/codexbar: no such file or directory")
	require.Equal(t, plain, withStderr(plain), "non-exit errors pass through unchanged")
}

// TestWithStderr_SkipsTracingLines covers the Win-CodexBar port, which writes
// structured log lines to stderr ahead of the actual cause.
func TestWithStderr_SkipsTracingLines(t *testing.T) {
	t.Setenv(helperEnv, "tracing-stderr")
	_, err := exec.Command(os.Args[0]).Output()
	require.Error(t, err)
	require.Equal(t, "exit status 1: provider claude is not signed in", withStderr(err).Error())
}

func TestFirstLine(t *testing.T) {
	require.Equal(t, "cause", firstLine("\n\n  cause  \nstack frame\n"))
	require.Equal(t, "", firstLine("   \n"))
	require.Equal(t, strings.Repeat("x", 200)+"…", firstLine(strings.Repeat("x", 400)))
}

func TestFirstUsefulLine(t *testing.T) {
	// The captured line still carries codexbar's color escapes.
	tracing := sampleTracingStderr + "provider claude is not signed in\n"
	require.Equal(t, "provider claude is not signed in", firstUsefulLine(tracing))

	// A killed run can emit nothing else; the log line beats an empty message —
	// but never with escape bytes in it.
	got := firstUsefulLine(sampleTracingStderr)
	require.Contains(t, got, "ABE) detected")
	require.NotContains(t, got, "\x1b", "escape sequences never reach the operator")

	// The same line without color must be recognized too, for a build or a
	// platform where the logging layer honours NO_COLOR.
	require.Equal(t, "the real cause",
		firstUsefulLine(stripSGR(sampleTracingStderr)+"the real cause\n"))

	// Upstream codexbar's swift-log writes a colon-less UTC offset, which is not
	// RFC3339 — its stderr selection is unchanged by the skip.
	const swiftLog = "2026-08-27T22:01:41+0000 error CodexBar : keychain item not found\n"
	require.Equal(t, "2026-08-27T22:01:41+0000 error CodexBar : keychain item not found", firstUsefulLine(swiftLog))

	require.Equal(t, "plain cause", firstUsefulLine("plain cause\nstack frame\n"))
	require.Equal(t, "", firstUsefulLine("  \n"))
}

// TestRunnerBoundsWaitOnLeakedPipe pins the WaitDelay on the production runner:
// without it, Wait blocks until every process holding the output pipe exits, so
// a codexbar run that leaks its handles would wedge the poller behind pollMu.
func TestRunnerBoundsWaitOnLeakedPipe(t *testing.T) {
	stop := filepath.Join(t.TempDir(), "release-holder")
	t.Cleanup(func() {
		_ = os.WriteFile(stop, nil, 0o644)
		for range 500 {
			if _, err := os.Stat(stop + ".released"); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // let the announced exit actually happen
	})
	t.Setenv(helperStopEnv, stop)
	t.Setenv(helperEnv, "spawn-holder")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	_, err := newPlugin().run(ctx, os.Args[0])
	elapsed := time.Since(start)

	// Assert the mechanism, not just "an error": the helper's own failure paths
	// also produce an ExitError quickly, which would green-light a broken setup.
	require.ErrorIs(t, err, exec.ErrWaitDelay,
		"run must return on WaitDelay, not on the helper's own exit status")
	// Coarse backstop only — process start on Windows can cost seconds when the
	// test binary is cold.
	require.Less(t, elapsed, 20*time.Second,
		"run must return on WaitDelay, not wait out the process holding the pipe")
}

func TestParseConfiguredCommand(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "code xbar cli.exe")
	require.NoError(t, os.WriteFile(exe, []byte("binary"), 0o644))
	missing := filepath.Join(t.TempDir(), "missing xbar cli.exe")

	require.Equal(t, []string{exe}, parseConfiguredCommand(exe),
		"a path that exists is taken whole, spaces included")
	require.Equal(t, []string{exe}, parseConfiguredCommand(`"`+exe+`"`),
		`Explorer's "Copy as path" wraps the path in quotes`)
	require.Equal(t, []string{missing}, parseConfiguredCommand(`"`+missing+`"`),
		"a missing quoted path stays whole for a useful probe error")
	require.Equal(t, []string{exe}, parseConfiguredCommand("  "+exe+"  "))

	require.Equal(t, []string{"npx", "codexbar"}, parseConfiguredCommand("npx codexbar"),
		"a command with arguments keeps the whitespace split")
	require.Equal(t, []string{"codexbar"}, parseConfiguredCommand("codexbar"))

	require.Nil(t, parseConfiguredCommand(""), "the unconfigured default")
	require.Nil(t, parseConfiguredCommand("   "))
	require.Equal(t, []string{`"`}, parseConfiguredCommand(`"`), "a lone quote is not a quoted path")
	require.Nil(t, parseConfiguredCommand(`""`))
}

func TestPollOnceDedupsWithinMaxAge(t *testing.T) {
	var calls int32
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude"})
	p := newTestPlugin(t, cfg, nil, perProviderRunner(&calls))
	ctx := context.Background()

	p.pollOnce(ctx, cacheTTL)
	p.pollOnce(ctx, cacheTTL)
	require.Equal(t, int32(1), atomic.LoadInt32(&calls), "second poll within maxAge reuses the snapshot")

	p.pollOnce(ctx, 0)
	require.Equal(t, int32(2), atomic.LoadInt32(&calls), "maxAge 0 forces a rebuild")
}

func TestPollOnceRetainsOrdinaryProviderFailure(t *testing.T) {
	var fail atomic.Bool
	p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "claude"}), nil,
		func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if len(args) > 0 && args[len(args)-1] == "--version" {
				return []byte("CodexBar 0.45.2\n"), nil
			}
			if fail.Load() {
				return nil, errors.New("temporary provider failure")
			}
			return []byte(sampleClaudeJSON), nil
		})
	first := p.pollOnce(context.Background(), 0)
	require.Len(t, first.Providers, 1)
	fail.Store(true)
	second := p.pollOnce(context.Background(), 0)
	require.Len(t, second.Providers, 1)
	require.Equal(t, first.Providers[0], second.Providers[0])
	require.Len(t, second.Unavailable, 1)
	require.Equal(t, "claude", second.Unavailable[0].Provider)
}

func TestPollOnceRetainsReportWideFailure(t *testing.T) {
	for _, failure := range []string{"sweep", "probe"} {
		t.Run(failure, func(t *testing.T) {
			var fail atomic.Bool
			p := newTestPlugin(t, codexbarConfig(map[string]any{"codexbar_providers": "all"}), nil,
				func(_ context.Context, _ string, args ...string) ([]byte, error) {
					if len(args) > 0 && args[len(args)-1] == "--version" {
						if fail.Load() && failure == "probe" {
							return nil, errors.New("probe failed")
						}
						return []byte("CodexBar 0.45.2\n"), nil
					}
					if fail.Load() {
						return nil, errors.New("sweep failed")
					}
					return []byte("[" + sampleClaudeInner() + "," + sampleCodexEntry + "]"), nil
				})
			first := p.pollOnce(context.Background(), 0)
			require.Len(t, first.Providers, 2)
			fail.Store(true)
			second := p.pollOnce(context.Background(), 0)
			require.Len(t, second.Providers, 2)
			for _, id := range []string{"claude", "codex"} {
				require.Condition(t, func() bool {
					for _, item := range second.Unavailable {
						if item.Provider == id && item.Kind == "provider_unavailable" {
							return true
						}
					}
					return false
				})
			}
			projection := providerUsageProjection(second, p.now(), p.now(), "workspace")
			require.True(t, projection["partial"].(bool))
		})
	}
}

func TestPollOnceDoesNotReviveAugmentAfterCredentialsRemoved(t *testing.T) {
	config := codexbarConfig(map[string]any{"codexbar_providers": "all"})
	p := newTestPlugin(t, config, nil, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[len(args)-1] == "--version" {
			return nil, errors.New("probe failed")
		}
		return nil, errors.New("unreachable")
	})
	p.snapshot = &AllProvidersReport{Providers: []ProviderUsage{{Provider: "augment", Detail: "old budget"}, {Provider: "codex"}}}
	report := p.pollOnce(context.Background(), 0)
	require.Len(t, report.Providers, 1)
	require.Equal(t, "codex", report.Providers[0].Provider)
	for _, unavailable := range report.Unavailable {
		require.NotEqual(t, "augment", unavailable.Provider)
	}
}

func TestProviderErrMessage(t *testing.T) {
	failed := errors.New("exit status 1: not signed in")

	live := context.Background()
	require.Equal(t, failed.Error(), providerErrMessage(failed, live, live),
		"an ordinary failure keeps its own message")

	expired, cancel := context.WithCancel(context.Background())
	cancel()
	require.Equal(t, "codexbar timed out after 20s", providerErrMessage(failed, expired, live),
		"this provider's own deadline is reported as a timeout")

	require.Equal(t, failed.Error(), providerErrMessage(failed, expired, expired),
		"a cancelled report is not this provider's timeout, so the run error is more useful")
}

func TestShowTabPercentages(t *testing.T) {
	require.False(t, showTabPercentages("", 2))
	require.True(t, showTabPercentages("", 3))
	require.True(t, showTabPercentages("auto", 4))
	require.False(t, showTabPercentages("off", 3))
	require.True(t, showTabPercentages("on", 2))
}

func TestPollOnceCountsRetainedProvidersForAutomaticTabs(t *testing.T) {
	responses := map[string][]byte{
		"claude":     []byte(sampleClaudeJSON),
		"codex":      []byte("[" + sampleCodexEntry + "]"),
		"opencodego": []byte("[" + sampleOpenCodeGoEntry + "]"),
	}
	cfg := codexbarConfig(map[string]any{"codexbar_providers": "claude,codex,opencodego"})
	p := newTestPlugin(t, cfg, nil, providerRunner(nil, responses))
	first := p.pollOnce(context.Background(), 0)
	require.Len(t, first.Providers, 3)
	require.True(t, first.TabPercentage)

	responses["claude"] = []byte(`[{"provider":"claude","error":{"kind":"provider","message":"Temporary failure","code":1}}]`)
	second := p.pollOnce(context.Background(), 0)
	require.Len(t, second.Unavailable, 1)
	require.Equal(t, "claude", second.Unavailable[0].Provider)
	require.Len(t, second.Providers, 3)
	require.True(t, second.TabPercentage)
}

func TestOpenCodeAuthJSONRefresh(t *testing.T) {
	for _, providers := range []string{"opencodego", "all"} {
		t.Run(providers, func(t *testing.T) {
			cfg := codexbarConfig(map[string]any{"codexbar_providers": providers, "opencodego_login": "auth_json"})
			response := `[{"provider":"opencodego","source":"cli","usage":{"primary":{"usedPercent":100}}}]`
			run := func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				if args[0] == "--version" {
					return []byte("CodexBar 0.83.0"), nil
				}
				if argValue(args, "--provider") == "all" {
					return []byte("[" + sampleOpenCodeGoEntry + "]"), nil
				}
				db, ok := ctx.Value(openCodeDBKey{}).(string)
				if !ok || !filepath.IsAbs(db) || argValue(args, "--source") != "api" {
					t.Error("expected scoped API lookup")
				}
				return []byte(response), nil
			}
			p := newTestPlugin(t, cfg, nil, run)
			refresh := func() *AllProvidersReport { return p.snapshotForRead(context.Background(), true) }
			first := refresh()
			require.Len(t, first.Providers, 1)
			require.Equal(t, 100., first.Providers[0].Windows[0].UtilizationPct)
			response = strings.Replace(response, "100", "0", 1)
			second := refresh()
			require.Len(t, second.Providers, 1)
			require.Zero(t, second.Providers[0].Windows[0].UtilizationPct)
			response = `[{"provider":"claude","error":"unrelated error"},{"provider":"opencodego","error":{"kind":"unsupported","message":"API source disabled"}}]`
			failed := refresh()
			require.Empty(t, failed.Providers)
			require.Equal(t, []ProviderError{{
				Provider: "opencodego",
				Kind:     "unsupported",
				Message:  "API source disabled",
			}}, failed.Unavailable)
			response = "[" + sampleOpenCodeGoEntry + "]"
			estimated := refresh()
			require.Empty(t, estimated.Providers)
			require.Len(t, estimated.Unavailable, 1)
			require.Contains(t, estimated.Unavailable[0].Message, "auth.json")
		})
	}
}

func TestOpenCodeAuthJSONChildEnvironment(t *testing.T) {
	originalDB := filepath.Join(t.TempDir(), "opencode.db")
	t.Setenv("OPENCODE_DB", originalDB)
	t.Setenv(helperEnv, "read-opencode-db")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p := newTestPlugin(t, codexbarConfig(map[string]any{"opencodego_login": "auth_json"}), nil, newPlugin().run)

	entries, err := p.queryProvider(ctx, resolvedCommand{Argv: []string{os.Args[0]}}, "opencodego")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	db := entries[0].Version
	require.True(t, filepath.IsAbs(db))
	require.NotEqual(t, originalDB, db)
	require.NoDirExists(t, filepath.Dir(db))
	require.Equal(t, originalDB, os.Getenv("OPENCODE_DB"))

	out, err := p.run(ctx, os.Args[0])
	require.NoError(t, err)
	require.Equal(t, originalDB, string(out))
}
