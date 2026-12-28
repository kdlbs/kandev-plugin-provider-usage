package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExtraProvidersAddToThePolledOnes(t *testing.T) {
	with := func(ids ...string) []string { return append(slices.Clone(defaultProviders), ids...) }
	for _, tc := range []struct {
		name, list, extra, disabled string
		want                        []string
	}{
		{"empty keeps automatic detection", "", "", "", with()},
		{"separators only count as empty", "", " , ,", "", with()},
		{"empty keeps the list", "claude,cursor", "", "", []string{"claude", "cursor"}},
		{"with automatic detection", "", "deepseek, openrouter", "", with("deepseek", "openrouter")},
		{"with a list", "claude,codex", "deepseek", "", []string{"claude", "codex", "deepseek"}},
		{"list of all", "all", "deepseek", "", []string{"all"}},
		{"all as an extra", "claude", "deepseek,all", "", []string{"all"}},
		{"all inside a list", "all,claude", "deepseek", "", []string{"all"}},
		{"all inside a list without extras", "all,claude", "", "", []string{"all", "claude"}},
		{"duplicates and spacing", "claude, codex", " DeepSeek ,codex,, deepseek,opencode, opencodego ", "",
			[]string{"claude", "codex", "deepseek", "opencodego"}},
		{"duplicate of an automatic provider", "", "claude,deepseek", "", with("deepseek")},
		{"paused extra", "", "deepseek,openrouter", "deepseek", with("openrouter")},
		{"providers CodexBar does not read", "claude", "omp,augment", "", []string{"claude"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var polled []string
			run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if args[len(args)-1] == "--version" {
					return []byte("CodexBar 0.45.2\n"), nil
				}
				id := argValue(args, "--provider")
				mu.Lock()
				defer mu.Unlock()
				polled = append(polled, id)
				return []byte(`[{"provider":"` + id + `","usage":{"primary":{"usedPercent":12}}}]`), nil
			}
			p := newTestPlugin(t, codexbarConfig(map[string]any{
				configKeyProviders: tc.list, configKeyExtra: tc.extra, configKeyDisabledProviders: tc.disabled,
			}), nil, run)
			p.pollOnce(context.Background(), 0)
			require.ElementsMatch(t, tc.want, polled)
		})
	}
}

func TestFullSweepExplainsAnExtraItDidNotReport(t *testing.T) {
	const sweep = `[{"provider":"claude","usage":{"primary":{"usedPercent":12}}},{"provider":"deepseek","error":{"message":"DeepSeek API key is missing"}}]`
	for _, tc := range []struct {
		name string
		err  error
		out  string
		want map[string]string
	}{
		{"names left out", nil, sweep, map[string]string{
			"deepseek": "DeepSeek API key is missing", "deepsek": "CodexBar reported no usage for this provider. Check its name."}},
		{"failed sweep", errors.New("exit status 1"), "", map[string]string{"all": "running codexbar: exit status 1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestPlugin(t, codexbarConfig(map[string]any{
				configKeyProviders: "all", configKeyExtra: "claude,deepseek,deepsek,deepsek,openroutr,omp", configKeyDisabledProviders: "openroutr",
			}), nil, usageRunner(nil, []byte(tc.out), tc.err))
			failures := map[string]string{}
			for _, failure := range p.pollOnce(context.Background(), 0).Unavailable {
				require.NotContains(t, failures, failure.Provider)
				failures[failure.Provider] = failure.Message
			}
			require.Equal(t, tc.want, failures)
		})
	}
}

func TestUnavailableExtraProvidersDoNotAffectTheOthers(t *testing.T) {
	const deepSeek = `[{"provider":"deepseek","error":{"message":"DeepSeek API key is missing","kind":"provider"}}]`
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		switch argValue(args, "--provider") {
		case "deepseek":
			return []byte(deepSeek), errors.New("exit status 1")
		case "not-a-provider":
			return []byte(`[{"provider":"cli","source":"cli","error":{"kind":"args","message":"Error: unknown provider 'not-a-provider'"}}]`), errors.New("exit status 1")
		}
		return perProviderRunner(nil)(ctx, name, args...)
	}
	cfg := codexbarConfig(map[string]any{
		configKeyProviders: "claude,codex", configKeyExtra: "deepseek,not-a-provider,openrouter", configKeyDisabledProviders: "openrouter",
	})
	p := newTestPlugin(t, cfg, nil, run)
	var report, scan AllProvidersReport
	for key, into := range map[string]*AllProvidersReport{webhookKeyProviders: &report, webhookKeyDiscovery: &scan} {
		resp, err := p.HandleWebhook(context.Background(), webhookGet(key, ""))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(resp.Body, into))
	}

	ids := []string{}
	for _, usage := range report.Providers {
		ids = append(ids, usage.Provider)
	}
	require.ElementsMatch(t, []string{"claude", "codex"}, ids)
	failures := map[string]string{}
	for _, failure := range report.Unavailable {
		failures[failure.Provider] = failure.Message
	}
	require.Len(t, failures, 2)
	require.Equal(t, "DeepSeek API key is missing", failures["deepseek"])
	require.Contains(t, failures["not-a-provider"], "unknown provider")

	// Every extra keeps a section in the settings, even one that is paused.
	for _, id := range []string{"deepseek", "not-a-provider", "openrouter"} {
		require.Contains(t, report.DetectedProviders, detectedProvider{id, "settings"})
		require.Contains(t, scan.DetectedProviders, detectedProvider{id, "settings"})
	}
}
