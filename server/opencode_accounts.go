package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
)

const webhookOpenCodeAccount = "opencode-account"

func openCodeOAuth(cfg map[string]any) bool {
	return cfg["opencodego_login"] == "v2_oauth" && !providerDisabled(cfg, "opencodego")
}

type openCodeAccount struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type openCodeAccounts struct {
	Accounts []openCodeAccount `json:"accounts"`
	Active   string            `json:"active,omitempty"`
	Error    string            `json:"error,omitempty"`
}

// Match CodexBar's OpenCodeGoLocalUsageReader. Refuse to switch if the CLI
// resolves another database (for example a different release channel).
func openCodePath() string {
	name := os.Getenv("OPENCODE_DB")
	if filepath.IsAbs(name) {
		return name
	}
	if name == ":memory:" {
		return ""
	}
	if name == "" {
		name = "opencode.db"
	}
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "opencode", name)
}

func readOpenCodeAccounts(ctx context.Context) *openCodeAccounts {
	result := &openCodeAccounts{Accounts: []openCodeAccount{}}
	conflict := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) != ""
	for _, p := range configuredCodexbarProviders() {
		if p.Provider == "opencodego" || p.Provider == "opencode" {
			conflict = true
		}
	}
	if conflict {
		result.Error = "Remove the OpenCode API key override from CodexBar or its environment before switching."
		return result
	}
	accounts, err := openCodeMetadata(ctx, openCodePath())
	if err != nil {
		result.Error = "Cannot read the OpenCode v2 account store. Connect with /connect and refresh."
		return result
	}
	return accounts
}

// Read only display metadata. Never fetch the credential payload into Go,
// launch an OpenCode server during polling, or assume CLI list order is stable.
func openCodeMetadata(ctx context.Context, path string) (*openCodeAccounts, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("invalid database path")
	}
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=ro&_pragma=busy_timeout(250)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
 SELECT integration_id,id,label,coalesce(active,0),coalesce(json_extract(value,'$.type')='oauth',0)
 FROM credential WHERE integration_id='opencode' OR (integration_id='opencode-go' AND active=1)
 ORDER BY label,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &openCodeAccounts{Accounts: []openCodeAccount{}}
	for rows.Next() {
		var integration string
		var a openCodeAccount
		var active, oauth bool
		if err := rows.Scan(&integration, &a.ID, &a.Label, &active, &oauth); err != nil {
			return nil, err
		}
		if integration == "opencode-go" {
			result.Error = "A separate opencode-go login takes precedence. Disconnect it in OpenCode before switching."
			continue
		}
		if !oauth {
			continue
		}
		if active {
			if result.Active != "" {
				return nil, errors.New("ambiguous active account")
			}
			result.Active = a.ID
		}
		result.Accounts = append(result.Accounts, a)
	}
	return result, rows.Err()
}

func accountFailure(code int, message string) *pluginsdk.WebhookResponse {
	return jsonResponse(int32(code), marshalOr(map[string]string{"error": message}, "{}"))
}

func (p *plugin) switchOpenCode(ctx context.Context, req *pluginsdk.WebhookRequest) *pluginsdk.WebhookResponse {
	if req.Method != "POST" {
		return accountFailure(405, "POST required.")
	}
	if !openCodeOAuth(p.config(ctx)) {
		return accountFailure(403, "Enable OpenCode v2 OAuth switching in Provider Usage settings.")
	}
	var input struct {
		ID     string `json:"id"`
		Active string `json:"active"`
	}
	if len(req.Body) > 1024 || json.Unmarshal(req.Body, &input) != nil || input.ID == "" || strings.HasPrefix(input.ID, "-") {
		return accountFailure(400, "Invalid account selection.")
	}
	if !p.openCodeMu.TryLock() {
		return accountFailure(409, "An account switch is already in progress.")
	}
	defer p.openCodeMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	current := readOpenCodeAccounts(ctx)
	if current.Error != "" {
		return accountFailure(409, current.Error)
	}
	if current.Active != input.Active || !slices.ContainsFunc(current.Accounts, func(a openCodeAccount) bool { return a.ID == input.ID }) {
		return accountFailure(409, "OpenCode accounts changed. Refresh and choose again.")
	}
	if current.Active == input.ID {
		return jsonResponse(200, []byte("{}"))
	}
	cli, err := p.lookPath("opencode")
	if err != nil {
		return accountFailure(503, "Install OpenCode v2 on the plugin host.")
	}
	path, err := p.run(ctx, cli, "debug", "paths", "db")
	if err != nil || filepath.Clean(strings.TrimSpace(string(path))) != openCodePath() {
		return accountFailure(409, "OpenCode v2 and CodexBar must use the same local database.")
	}
	// A timeout may happen after the CLI committed. Invalidate regardless of exit status.
	p.setOpenCodeSwitching(true)
	defer p.setOpenCodeSwitching(false)
	// CLI output can contain private details. Trust the read-back even when
	// the CLI exits unsuccessfully after committing the change.
	_, _ = p.run(ctx, cli, "auth", "switch", "opencode", input.ID, "--standalone")
	after := readOpenCodeAccounts(ctx)
	if after.Error != "" || after.Active != input.ID {
		return accountFailure(502, "Could not confirm the switch. Refresh or reconnect in OpenCode with /connect.")
	}
	return jsonResponse(200, []byte("{}"))
}

func (p *plugin) setOpenCodeSwitching(switching bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.openCodeSwitching = switching
	p.openCodeRevision++
	if p.snapshot != nil {
		next := *p.snapshot
		next.openCode = nil
		next.clearOpenCode()
		p.snapshot = &next
		// The next UI read rebuilds once for all mounted usage views.
		p.snapshotAt = time.Time{}
	}
}

func (next *AllProvidersReport) clearOpenCode() {
	next.Providers = slices.DeleteFunc(slices.Clone(next.Providers), func(u ProviderUsage) bool { return u.Provider == "opencodego" })
	next.Unavailable = slices.DeleteFunc(slices.Clone(next.Unavailable), func(e ProviderError) bool { return e.Provider == "opencodego" })
	next.Unavailable = append(next.Unavailable, ProviderError{Provider: "opencodego", Kind: "provider_unavailable", Message: "OpenCode quota unavailable. Refresh after checking the active OAuth account."})
	next.codexbarCards = maps.Clone(next.codexbarCards)
	delete(next.codexbarCards, "opencodego")
}
