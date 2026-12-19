package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type openCodeDBKey struct{}

func useAuthJSON(cfg map[string]any) bool {
	return cfg["opencodego_login"] == "auth_json"
}

func (p *plugin) queryProvider(ctx context.Context, cmd resolvedCommand, provider string) ([]cbEntry, error) {
	if provider == "opencodego" && openCodeOAuth(p.config(ctx)) {
		return p.queryOpenCodeOAuth(ctx, cmd)
	}
	if provider != "opencodego" || !useAuthJSON(p.config(ctx)) {
		return runUsageFast(ctx, cmd, p.run, provider)
	}
	// CodexBar prefers a v2 credential table even when OpenCode v1 is
	// actively updating auth.json. Point only this child at a missing DB.
	// :memory: would disable file lookup altogether.
	dir, err := os.MkdirTemp("", "opencode-usage-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx = context.WithValue(ctx, openCodeDBKey{}, filepath.Join(dir, "unused.db"))
	entries, err := runUsageSource(ctx, cmd, p.run, provider, "api")
	if err != nil {
		return nil, err
	}
	var providerFailure *cbEntry
	for i := range entries {
		e := &entries[i]
		if e.Provider != provider {
			continue
		}
		if e.Source == "cli" && e.Usage != nil && e.Error == nil {
			return []cbEntry{*e}, nil
		}
		if providerFailure == nil && e.Error != nil && strings.TrimSpace(e.Error.Message) != "" {
			providerFailure = e
		}
	}
	if providerFailure != nil {
		return []cbEntry{*providerFailure}, nil
	}
	return nil, errors.New("OpenCode Go quota unavailable. Check the opencode-go login in auth.json and remove any CodexBar API key override.")
}

// Require an actual CLI subscription reading. Local estimates and API key
// overrides cannot establish whose subscription they represent.
func (p *plugin) queryOpenCodeOAuth(ctx context.Context, cmd resolvedCommand) ([]cbEntry, error) {
	before := readOpenCodeAccounts(ctx)
	if before.Error != "" {
		return nil, errors.New(before.Error)
	}
	if before.Active == "" {
		return nil, errors.New("Choose an OpenCode OAuth account or connect with /connect.")
	}
	entries, err := runUsageSource(ctx, cmd, p.run, "opencodego", "api")
	if err == nil {
		after := readOpenCodeAccounts(ctx)
		for _, e := range entries {
			if after.Error == "" && after.Active == before.Active && e.Provider == "opencodego" && e.Source == "cli" && e.Usage != nil && e.Error == nil {
				return []cbEntry{e}, nil
			}
		}
	}
	return nil, errors.New("OpenCode quota unavailable. Refresh or reconnect with /connect.")
}
