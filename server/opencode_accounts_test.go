package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdlbs/kandev/pluginsdk"
	"github.com/stretchr/testify/require"
)

func fakeOpenCodeDB(t *testing.T) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dummy.db")
	t.Setenv("OPENCODE_DB", path)
	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("CODEXBAR_CONFIG", filepath.Join(dir, "empty.json"))
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE credential(integration_id TEXT,id TEXT,label TEXT,active INTEGER,value TEXT);
 INSERT INTO credential VALUES
 ('opencode','cred_a','Work',1,'{"type":"oauth","access":"private-a"}'),
 ('opencode','cred_b','Personal',NULL,'{"type":"oauth","refresh":"private-b"}'),
 ('opencode','cred_other','API',0,'{"type":"api","key":"private-key"}'),
 ('other','irrelevant','Other',1,'{"type":"oauth"}')`)
	require.NoError(t, err)
	return db
}

func postAccount(t *testing.T, p *plugin, body string) *pluginsdk.WebhookResponse {
	t.Helper()
	response, err := p.HandleWebhook(t.Context(), &pluginsdk.WebhookRequest{WebhookKey: webhookOpenCodeAccount, Method: "POST", Body: []byte(body)})
	require.NoError(t, err)
	return response
}

const switchToB = `{"active":"cred_a","id":"cred_b"}`

func TestOpenCodeOAuthSwitch(t *testing.T) {
	for _, providers := range []string{"opencodego", "all"} {
		t.Run(providers, func(t *testing.T) {
			db := fakeOpenCodeDB(t)
			cfg := codexbarConfig(map[string]any{"opencodego_login": "v2_oauth", "codexbar_providers": providers})
			var switches int
			quota := "100"
			run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "fake-opencode" {
					if strings.Join(args, " ") == "debug paths db" {
						return []byte(openCodePath() + "\n"), nil
					}
					if strings.Join(args, " ") != "auth switch opencode cred_b --standalone" {
						t.Errorf("unexpected command %v", args)
					}
					switches++
					_, err := db.Exec("UPDATE credential SET active=(id='cred_b') WHERE integration_id='opencode'")
					return nil, err
				}
				if args[0] == "--version" {
					return []byte("CodexBar 0.83.0"), nil
				}
				if argValue(args, "--provider") == "all" {
					return []byte("[" + sampleOpenCodeGoEntry + "]"), nil
				}
				if argValue(args, "--source") != "api" {
					t.Error("expected CLI-backed API usage")
				}
				if quota == "" {
					return nil, errors.New("private-codexbar-error")
				}
				return []byte(`[{"provider":"opencodego","source":"cli","usage":{"primary":{"usedPercent":` + quota + `}}}]`), nil
			}
			p := newTestPlugin(t, cfg, nil, run)
			p.lookPath = func(string) (string, error) { return "fake-opencode", nil }
			ctx := t.Context()
			first := p.pollOnce(ctx, 0)
			require.Len(t, first.Providers, 1)
			require.Equal(t, 100., first.Providers[0].Windows[0].UtilizationPct)
			require.Equal(t, "cred_a", first.openCode.Active)
			require.Len(t, first.openCode.Accounts, 2)
			auth := string(p.providersJSON(ctx, false))
			require.Contains(t, auth, "Personal")
			for _, s := range []string{"private-", "cred_other", "irrelevant"} {
				require.NotContains(t, auth, s)
			}
			require.NotContains(t, string(p.overviewJSON(ctx, "", "", false)), "cred_a")
			require.EqualValues(t, 200, postAccount(t, p, switchToB).Status)
			require.Equal(t, 1, switches)
			require.Len(t, first.Providers, 1, "do not mutate prior snapshots")
			invalid, _ := p.currentSnapshot()
			require.Empty(t, invalid.Providers)
			quota = ""
			failed := p.snapshotForRead(ctx, false)
			require.Empty(t, failed.Providers)
			require.Equal(t, "cred_b", failed.openCode.Active)
			require.NotContains(t, string(p.providersJSON(ctx, false)), "private-")
			quota = "12"
			fresh := p.pollOnce(ctx, 0)
			require.Equal(t, 12., fresh.Providers[0].Windows[0].UtilizationPct)
			require.EqualValues(t, 409, postAccount(t, p, switchToB).Status)
			require.EqualValues(t, 200, postAccount(t, p, `{"active":"cred_b","id":"cred_b"}`).Status)
			require.Equal(t, 1, switches)
		})
	}
}

func TestOpenCodeOAuthGuards(t *testing.T) {
	db := fakeOpenCodeDB(t)
	cfg := codexbarConfig(nil)
	p := newTestPlugin(t, cfg, nil, func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("unexpected CLI call")
		return nil, nil
	})
	p.lookPath = func(string) (string, error) { return "fake", nil }
	require.EqualValues(t, 403, postAccount(t, p, switchToB).Status)
	cfg["opencodego_login"] = "v2_oauth"
	resp, err := p.HandleWebhook(t.Context(), webhookGet(webhookOpenCodeAccount, ""))
	require.NoError(t, err)
	require.EqualValues(t, 405, resp.Status)
	require.EqualValues(t, 400, postAccount(t, p, `{"id":"--help"}`).Status)
	require.EqualValues(t, 409, postAccount(t, p, `{"active":"cred_a","id":"cred_other"}`).Status)
	p.openCodeMu.Lock()
	require.EqualValues(t, 409, postAccount(t, p, switchToB).Status)
	p.openCodeMu.Unlock()
	t.Setenv("OPENCODE_API_KEY", "private-key")
	require.EqualValues(t, 409, postAccount(t, p, switchToB).Status)
	t.Setenv("OPENCODE_API_KEY", "")
	_, err = db.Exec(`INSERT INTO credential VALUES ('opencode-go','go','Go',1,'{"type":"api"}')`)
	require.NoError(t, err)
	require.EqualValues(t, 409, postAccount(t, p, switchToB).Status)
}

func TestOpenCodeOAuthExternalSwitchDuringPoll(t *testing.T) {
	db := fakeOpenCodeDB(t)
	cfg := codexbarConfig(map[string]any{"opencodego_login": "v2_oauth", "codexbar_providers": "opencodego"})
	p := newTestPlugin(t, cfg, nil, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("CodexBar 0.83.0"), nil
		}
		_, err := db.Exec("UPDATE credential SET active=(id='cred_b') WHERE integration_id='opencode'")
		return []byte(`[{"provider":"opencodego","source":"cli","usage":{"primary":{"usedPercent":100}}}]`), err
	})
	report := p.pollOnce(t.Context(), 0)
	require.Equal(t, "cred_b", report.openCode.Active)
	require.Empty(t, report.Providers)
	require.Len(t, report.Unavailable, 1)
}

func TestOpenCodeOAuthFailedSwitch(t *testing.T) {
	fakeOpenCodeDB(t)
	cfg := codexbarConfig(map[string]any{"opencodego_login": "v2_oauth"})
	path := "different.db"
	p := newTestPlugin(t, cfg, nil, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "debug" {
			return []byte(path), nil
		}
		return []byte("private-stdout"), errors.New("private-stderr")
	})
	p.lookPath = func(string) (string, error) { return "fake", nil }
	require.EqualValues(t, 409, postAccount(t, p, switchToB).Status)
	path = openCodePath()
	result := postAccount(t, p, switchToB)
	require.EqualValues(t, 502, result.Status)
	require.NotContains(t, string(result.Body), "private")
	require.Equal(t, "cred_a", readOpenCodeAccounts(t.Context()).Active)
}

func TestOpenCodeOAuthSwitchOverlapsPoll(t *testing.T) {
	db := fakeOpenCodeDB(t)
	cfg := codexbarConfig(map[string]any{"opencodego_login": "v2_oauth", "codexbar_providers": "opencodego"})
	started, release := make(chan struct{}), make(chan struct{})
	first := true
	p := newTestPlugin(t, cfg, nil, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "fake-opencode" {
			if args[0] == "debug" {
				return []byte(openCodePath()), nil
			}
			_, err := db.Exec("UPDATE credential SET active=(id='cred_b') WHERE integration_id='opencode'")
			return nil, err
		}
		if args[0] == "--version" {
			return []byte("CodexBar 0.83.0"), nil
		}
		if first {
			first = false
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []byte(`[{"provider":"opencodego","source":"cli","usage":{"primary":{"usedPercent":100}}}]`), nil
		}
		return []byte(`[{"provider":"opencodego","source":"cli","usage":{"primary":{"usedPercent":12}}}]`), nil
	})
	p.lookPath = func(string) (string, error) { return "fake-opencode", nil }
	done := make(chan *AllProvidersReport, 1)
	go func() { done <- p.pollOnce(t.Context(), 0) }()
	select {
	case <-started:
	case <-done:
		t.Fatal("poll skipped quota fetch")
	}
	result := postAccount(t, p, switchToB)
	close(release)
	report := <-done
	require.EqualValues(t, 200, result.Status)
	require.Equal(t, "cred_b", report.openCode.Active)
	require.Len(t, report.Providers, 1)
	require.Equal(t, 12., report.Providers[0].Windows[0].UtilizationPct)
}
