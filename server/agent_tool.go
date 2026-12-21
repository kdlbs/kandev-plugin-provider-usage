package main

// The agent tool deliberately projects the poller's in-memory report. An MCP
// call must never start codexbar, read configuration, or use the Host API.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
)

const providerUsageTool = "get_provider_usage"

var _ pluginsdk.AgentToolPlugin = (*plugin)(nil)

func (p *plugin) InvokeAgentTool(_ context.Context, req *pluginsdk.AgentToolRequest) (*pluginsdk.AgentToolResult, error) {
	if req == nil || req.Name != providerUsageTool {
		return nil, fmt.Errorf("unknown agent tool")
	}
	if len(req.Arguments) != 0 {
		return nil, fmt.Errorf("get_provider_usage accepts no arguments")
	}
	now := p.now().UTC()
	snap, at := p.currentSnapshot()
	content := providerUsageProjection(snap, at, now, req.Context.WorkspaceID)
	return &pluginsdk.AgentToolResult{Text: providerUsageText(content), StructuredContent: content}, nil
}

func providerUsageProjection(snap *AllProvidersReport, snapshotAt, now time.Time, workspaceID string) map[string]any {
	poll := int64(defaultPollMinutes * 60)
	if snap != nil && snap.PollMinutes >= minPollMinutes {
		poll = int64(snap.PollMinutes * 60)
	}
	staleAfter := poll * 2
	result := map[string]any{
		"schema_version": "1", "evaluated_at": now.Format(time.RFC3339),
		"snapshot_generated_at": nil, "poll_interval_seconds": poll,
		"stale_after_seconds": staleAfter, "partial": snap == nil || !snap.Codexbar.Installed,
		"scope":     map[string]any{"usage_scope": "instance", "user_scoped": false, "invocation_workspace_id": workspaceID},
		"providers": []any{},
	}
	if snap == nil {
		return result
	}
	generated := parseTimeOr(snap.GeneratedAt, snapshotAt).UTC()
	if !generated.IsZero() {
		result["snapshot_generated_at"] = generated.Format(time.RFC3339)
	}
	providers := make([]any, 0, len(snap.Providers)+len(snap.Unavailable))
	failed := map[string]bool{}
	emitted := map[string]bool{}
	for _, unavailable := range snap.Unavailable {
		failed[unavailable.Provider] = true
	}
	for _, usage := range snap.Providers {
		record := providerUsageRecord(usage, generated, now, staleAfter)
		if failed[usage.Provider] {
			warnings, _ := record["warnings"].([]any)
			record["warnings"] = append(warnings, "Latest provider refresh failed; cached telemetry is retained.")
			result["partial"] = true
		}
		if usage.accountsUnread > 0 {
			warnings, _ := record["warnings"].([]any)
			record["warnings"] = append(warnings, "One or more accounts could not be read.")
			result["partial"] = true
		}
		providers = append(providers, record)
		emitted[usage.Provider] = true
	}
	for _, unavailable := range snap.Unavailable {
		if emitted[unavailable.Provider] {
			result["partial"] = true
			continue
		}
		state, reason := sanitizedFailureState(unavailable)
		providers = append(providers, map[string]any{"provider_id": unavailable.Provider, "provider_name": providerDisplayName(unavailable.Provider), "account": nil, "support_state": supportFor(state), "availability_state": state, "fetched_at": nil, "age_seconds": int64(0), "stale": false, "windows": []any{}, "reason": reason})
		result["partial"] = true
	}
	result["providers"] = providers
	return result
}

func providerUsageRecord(u ProviderUsage, fetched, now time.Time, staleAfter int64) map[string]any {
	if !u.FetchedAt.IsZero() {
		fetched = u.FetchedAt.UTC()
	}
	age := int64(0)
	if !fetched.IsZero() && now.After(fetched) {
		age = int64(now.Sub(fetched).Seconds())
	}
	stale := age >= staleAfter || u.outdated
	state := "available"
	warnings := []any{}
	windows := make([]any, 0, len(u.Windows))
	accounts := map[int]bool{}
	// recovery is when each exhausted account's last blocking window resets,
	// or zero when one of them does not say.
	recovery := map[int]time.Time{}
	omp := u.Provider == providerOmp
	block := func(account int, until time.Time) {
		at, blocked := recovery[account]
		replace := until.IsZero() || !at.IsZero() && until.After(at)
		if !omp {
			// Other providers report the first upcoming reset.
			replace = until.After(now) && (!at.After(now) || until.Before(at))
		}
		if !blocked || replace {
			recovery[account] = until
		}
	}
	// Alternatives block an account together, until the first of them resets.
	type alternatives struct {
		left  bool
		reset time.Time
	}
	pools := map[int]*alternatives{}
	if u.balance != nil {
		// CodexBar's window percentage is a placeholder, not a share of a quota.
		u.Windows = nil
		if u.balance.Status != balanceAvailable {
			state = "quota_exhausted"
		}
	}
	for i, w := range u.Windows {
		stale, fetched := stale, fetched
		if !w.FetchedAt.IsZero() {
			fetched = w.FetchedAt
			stale = int64(now.Sub(fetched).Seconds()) >= staleAfter || u.outdated
		}
		accounts[w.Account] = true
		full, scoped := w.UtilizationPct >= 100, w.Scoped || w.partOnly
		if omp {
			full = w.exhausted(fetched, now)
		}
		until := w.ResetAt
		if overage := w.overageResetAt; !overage.IsZero() {
			if !overage.After(now) {
				scoped = true // paid usage may cover requests again
			} else if until.IsZero() || overage.Before(until) {
				until = overage
			}
		}
		windowState := "available"
		if stale {
			windowState = "telemetry_stale"
		} else if full && u.Provider != "augment" {
			windowState = "quota_exhausted"
		}
		if w.alternative {
			pool := pools[w.Account]
			if pool == nil {
				pool = &alternatives{}
				pools[w.Account] = pool
			}
			if stale || !full || scoped {
				pool.left = true
			} else if !w.ResetAt.IsZero() && (pool.reset.IsZero() || w.ResetAt.Before(pool.reset)) {
				pool.reset = w.ResetAt
			}
		} else if !stale && full && !scoped && u.Provider != "augment" {
			block(w.Account, until)
		}
		if !stale && full && scoped {
			warnings = append(warnings, "A scoped usage window is exhausted.")
		}
		if !stale && w.UtilizationPct >= 100 && u.Provider == "augment" {
			warnings = append(warnings, "Augment display budget reached; provider quota is unverified.")
		}
		if omp && w.UsageUnknown {
			continue // the schema has no unknown percentage; the state covers it
		}
		percent := boundedPercent(w.UtilizationPct)
		name := w.Label
		if w.Account > 0 {
			name = fmt.Sprintf("Account %d · %s", w.Account, name)
		}
		window := map[string]any{"window_id": stableWindowID(i, w), "window_name": name, "window_seconds": nil, "scoped": scoped, "utilization_percentage": percent, "remaining_percentage": 100 - percent, "reset_at": nil, "availability_state": windowState}
		if w.WindowSeconds != nil && *w.WindowSeconds >= 0 {
			window["window_seconds"] = *w.WindowSeconds
		}
		if !w.ResetAt.IsZero() {
			window["reset_at"] = w.ResetAt.UTC().Format(time.RFC3339)
		}
		windows = append(windows, window)
	}
	for account, pool := range pools {
		if !pool.left {
			block(account, pool.reset)
		}
	}
	// The provider stays usable through any account that is not known to be at
	// its limit, including accounts without a reading.
	var earliest time.Time
	if len(recovery) > 0 && len(recovery) == len(accounts) && u.accountsHidden == 0 {
		state = "quota_exhausted"
		for _, at := range recovery {
			if at.After(now) && (earliest.IsZero() || at.Before(earliest)) {
				earliest = at
			}
		}
	} else if len(recovery) > 0 {
		warnings = append(warnings, "One or more accounts have exhausted their quota.")
	}
	if stale {
		state = "telemetry_stale"
		// The retained windows are contextual only once they cross the freshness
		// boundary. Do not report a current quota-exhaustion reason for them.
		earliest = time.Time{}
	}
	r := map[string]any{"provider_id": u.Provider, "provider_name": providerDisplayName(u.Provider), "account": nil, "support_state": "supported", "availability_state": state, "fetched_at": nil, "age_seconds": age, "stale": stale, "windows": windows}
	if !fetched.IsZero() {
		r["fetched_at"] = fetched.Format(time.RFC3339)
	}
	if !earliest.IsZero() {
		r["reason"] = map[string]any{"code": "quota_exhausted", "retryable": false, "user_action_required": false, "reset_at": earliest.UTC().Format(time.RFC3339)}
	} else if u.balance != nil && state == "quota_exhausted" {
		// A prepaid balance is topped up by the user, so no reset time applies.
		r["reason"] = map[string]any{"code": "quota_exhausted", "retryable": false, "user_action_required": true}
	}
	if len(warnings) > 0 {
		r["warnings"] = warnings
	}
	return r
}

func stableWindowID(i int, w UtilizationWindow) string {
	if w.Scoped {
		if w.sourceExtraID != "" {
			sum := sha256.Sum256([]byte(w.sourceExtraID))
			return "extra-id-" + hex.EncodeToString(sum[:8])
		}
		if w.sourceExtraAt != nil {
			return fmt.Sprintf("extra-slot-%d", *w.sourceExtraAt+1)
		}
		return "extra-" + strings.ToLower(strings.ReplaceAll(w.Label, " ", "-"))
	}
	if w.sourceSlot != nil {
		return fmt.Sprintf("window-%d", *w.sourceSlot+1)
	}
	return fmt.Sprintf("window-%d", i+1)
}
func boundedPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
func providerDisplayName(id string) string {
	if id == "" {
		return "Provider"
	}
	if id == "mistral" {
		return "Mistral Vibe"
	}
	return strings.ToUpper(id[:1]) + id[1:]
}
func supportFor(state string) string {
	if state == "unsupported" {
		return "unsupported"
	}
	return "unknown"
}
func sanitizedFailureState(e ProviderError) (string, map[string]any) {
	switch e.Kind {
	case "not_configured":
		return "not_configured", map[string]any{"code": "not_configured", "retryable": false, "user_action_required": true}
	case "unsupported":
		return "unsupported", map[string]any{"code": "unsupported", "retryable": false, "user_action_required": false}
	case "provider_unavailable":
		return "provider_unavailable", map[string]any{"code": "provider_unavailable", "retryable": true, "user_action_required": false}
	default:
		return "unknown", map[string]any{"code": "unknown", "retryable": false, "user_action_required": false}
	}
}
func providerUsageText(content map[string]any) string {
	return "Provider usage is instance-wide cached telemetry. See structured content for freshness and availability."
}
