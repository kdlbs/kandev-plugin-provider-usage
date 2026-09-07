package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
)

// `omp usage --json` is an optional second usage source. It reports the
// accounts signed in to the omp CLI, which may have no local agent login that
// codexbar can read, and may include several accounts for one provider.

const (
	configKeyOmpEnabled = "omp_usage_enabled"
	configKeyOmpCommand = "omp_usage_command"

	sourceOmp = "omp"

	// stageFetch marks a source whose `--version` probe passed but whose usage
	// run failed.
	stageFetch = "fetch"

	// ompSettingName is how the command field is labelled in Settings.
	ompSettingName = `"omp CLI path"`
)

// ompProviderAliases maps omp's provider ids onto the ids used by the provider
// cards. Other ids pass through unchanged and get their own card.
var ompProviderAliases = map[string]string{
	"openai-codex":   "codex",
	"anthropic":      "claude",
	"github-copilot": "copilot",
	"opencode-go":    "opencodego",
}

func ompProviderID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if alias := ompProviderAliases[id]; alias != "" {
		return alias
	}
	return id
}

// --- `omp usage --json` wire types (subset) ------------------------------------

type ompReport struct {
	Provider  string         `json:"provider"`
	FetchedAt float64        `json:"fetchedAt"` // epoch ms
	Limits    []ompLimit     `json:"limits"`
	Metadata  map[string]any `json:"metadata"` // provider-specific
}

type ompLimit struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Scope struct {
		Tier    string `json:"tier"`
		ModelID string `json:"modelId"`
	} `json:"scope"`
	Window struct {
		DurationMs float64 `json:"durationMs"`
		ResetsAt   float64 `json:"resetsAt"` // epoch ms
		ResetLabel string  `json:"resetLabel"`
	} `json:"window"`
	Amount ompAmount `json:"amount"`
}

// ompAmount's numbers are all optional: providers report whichever they have.
type ompAmount struct {
	Used              *float64 `json:"used"`
	Limit             *float64 `json:"limit"`
	UsedFraction      *float64 `json:"usedFraction"`
	RemainingFraction *float64 `json:"remainingFraction"`
	Unit              string   `json:"unit"`
}

// usedPercent follows omp's own order of preference. ok is false when the
// amount says nothing about utilization, such as an unlimited quota.
func (a ompAmount) usedPercent() (pct float64, ok bool) {
	switch {
	case a.UsedFraction != nil:
		return *a.UsedFraction * 100, true
	case a.Used != nil && a.Limit != nil && *a.Limit > 0:
		return *a.Used / *a.Limit * 100, true
	case a.Used != nil && a.Unit == "percent":
		return *a.Used, true
	case a.RemainingFraction != nil:
		return max(0, 1-*a.RemainingFraction) * 100, true
	}
	return 0, false
}

func (r ompReport) metadata(key string) string { return trimmedString(r.Metadata[key]) }

func (r ompReport) plan() string {
	for _, key := range []string{"subscriptionPlan", "planType"} {
		if plan := r.metadata(key); plan != "" {
			return plan
		}
	}
	// Copilot names its plan in each limit's tier.
	if r.Provider == "github-copilot" && len(r.Limits) > 0 {
		return r.Limits[0].Scope.Tier
	}
	return ""
}

func ompTime(ms float64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms)).UTC()
}

// toProviderUsage converts one account's report. It returns nil when no window
// has a usage reading, so an empty report never replaces a working card.
func (r ompReport) toProviderUsage(now time.Time) *ProviderUsage {
	usage := &ProviderUsage{
		Provider:     ompProviderID(r.Provider),
		Plan:         r.plan(),
		Source:       sourceOmp,
		FetchedAt:    ompTime(r.FetchedAt),
		accountEmail: r.metadata("email"),
	}
	if usage.FetchedAt.IsZero() || usage.FetchedAt.After(now) {
		usage.FetchedAt = now
	}
	for _, limit := range r.Limits {
		if window, ok := limit.toWindow(r.Provider, usage.FetchedAt); ok {
			usage.Windows = append(usage.Windows, window)
		}
	}
	if len(usage.Windows) == 0 {
		return nil
	}
	return usage
}

func (l ompLimit) toWindow(provider string, fetchedAt time.Time) (UtilizationWindow, bool) {
	pct, ok := l.Amount.usedPercent()
	if !ok {
		return UtilizationWindow{}, false
	}
	window := UtilizationWindow{
		Label:            l.Label,
		UtilizationPct:   pct,
		ResetAt:          ompTime(l.Window.ResetsAt),
		ResetDescription: l.Window.ResetLabel,
		Scoped:           l.Scope.ModelID != "" || (l.Scope.Tier != "" && provider != "github-copilot"),
		sourceExtraID:    l.ID,
	}
	duration := time.Duration(l.Window.DurationMs) * time.Millisecond
	if duration > 0 {
		seconds := int64(duration / time.Second)
		window.WindowSeconds = &seconds
		if !window.ResetAt.IsZero() && pct <= 100 {
			window.Pace = linearUsagePace(pct, window.ResetAt.Add(-duration), window.ResetAt, fetchedAt)
		}
	}
	switch provider {
	case "openai-codex", "anthropic":
		// Their account-wide windows are named by duration, like codexbar's.
		if label := windowLabelFromMinutes(int(duration / time.Minute)); label != "" && !window.Scoped {
			window.Label = label
		}
	case "cursor":
		// The Cursor panel identifies its three allowances by these labels.
		switch l.ID {
		case "cursor:usd:individual-auto":
			window.Label, window.Scoped = "Auto Usage", true
		case "cursor:usd:individual-api":
			window.Label, window.Scoped = "API Usage", true
		case "cursor:usd:individual-plan", "cursor:usd:individual-overall":
			window.Label = "Total Usage"
		}
	}
	return window, true
}

// ompProviderCards groups account reports into one card per provider. With
// several accounts, each window carries its account's 1-based position and the
// names stay in ompAccounts, which only the authenticated webhook publishes.
func ompProviderCards(reports []ompReport, now time.Time) []ProviderUsage {
	var order []string
	accounts := map[string][]*ProviderUsage{}
	names := map[string][]string{}
	for _, report := range reports {
		usage := report.toProviderUsage(now)
		if usage == nil || usage.Provider == "" {
			continue
		}
		id := usage.Provider
		if accounts[id] == nil {
			order = append(order, id)
		}
		name := usage.accountEmail
		if org := report.metadata("orgName"); org != "" && slices.ContainsFunc(accounts[id], func(other *ProviderUsage) bool {
			return name != "" && strings.EqualFold(other.accountEmail, name)
		}) {
			name += " · " + org // one login with several organizations
		}
		accounts[id] = append(accounts[id], usage)
		names[id] = append(names[id], name)
	}

	cards := make([]ProviderUsage, 0, len(order))
	for _, id := range order {
		group := accounts[id]
		card := *group[0]
		if len(group) > 1 {
			card.Windows = nil
			card.ompAccounts = names[id]
			for i, usage := range group {
				for _, window := range usage.Windows {
					window.Account = i + 1
					window.sourceExtraID = fmt.Sprintf("%d/%s", i+1, window.sourceExtraID)
					card.Windows = append(card.Windows, window)
				}
				if usage.Plan != card.Plan {
					card.Plan = ""
				}
				if usage.FetchedAt.Before(card.FetchedAt) {
					card.FetchedAt = usage.FetchedAt
				}
			}
		}
		for _, usage := range group {
			card.ompEmails = append(card.ompEmails, usage.accountEmail)
		}
		cards = append(cards, card)
	}
	return cards
}

// --- command -------------------------------------------------------------------

func (p *plugin) resolveOmpCommand(cfg map[string]any) resolvedCommand {
	if argv := parseConfiguredCommand(trimmedString(cfg[configKeyOmpCommand])); len(argv) > 0 {
		return resolvedCommand{Argv: argv, Source: sourceSettings}
	}
	path, err := p.lookPath("omp")
	if err != nil {
		return resolvedCommand{Source: sourcePath, Err: errors.New("omp was not found on PATH")}
	}
	return resolvedCommand{Argv: []string{path}, Source: sourcePath}
}

func (p *plugin) probeOmp(ctx context.Context, cmd resolvedCommand) InstallStatus {
	status := InstallStatus{Command: commandDisplay(cmd), Source: cmd.Source}
	if cmd.Err != nil {
		status.Stage, status.Error = stageResolve, cmd.Err.Error()
		status.Hint = "Install omp on the machine running Kandev, or set its path in " + ompSettingName + "."
		return status
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := p.run(ctx, cmd.Argv[0], append(argvTail(cmd), "--version")...)
	if err != nil {
		status.Stage, status.Error = stageProbe, err.Error()
		status.Hint = "Check that " + commandDisplay(cmd) + " exists and is executable, or change " + ompSettingName + "."
		return status
	}
	status.Installed = true
	// "omp/19.8.11"
	status.Version = strings.TrimPrefix(firstLine(string(out)), "omp/")
	return status
}

func runOmpUsage(ctx context.Context, cmd resolvedCommand, run runner) ([]ompReport, error) {
	ctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	out, runErr := run(ctx, cmd.Argv[0], append(argvTail(cmd), "usage", "--json")...)
	var doc struct {
		Reports []ompReport `json:"reports"`
	}
	parseErr := json.Unmarshal(out, &doc)
	switch {
	case parseErr == nil && (runErr == nil || len(doc.Reports) > 0):
		return doc.Reports, nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("omp usage timed out: %w", ctx.Err())
	case runErr != nil:
		return nil, runErr
	default:
		return nil, fmt.Errorf("parsing omp usage output: %w", parseErr)
	}
}

// --- merging into the report -----------------------------------------------------

type ompResult struct {
	status InstallStatus
	cards  []ProviderUsage
}

// startOmp reads omp in the background so it shares the report deadline with
// codexbar instead of extending it. The returned function waits for the result,
// which is nil when the source is off.
func (p *plugin) startOmp(ctx context.Context, cfg map[string]any) func() *ompResult {
	if cfg[configKeyOmpEnabled] != "on" {
		return func() *ompResult { return nil }
	}
	done := make(chan *ompResult, 1)
	go func() { done <- p.collectOmp(ctx, cfg) }()
	return func() *ompResult { return <-done }
}

func (p *plugin) collectOmp(ctx context.Context, cfg map[string]any) *ompResult {
	cmd := p.resolveOmpCommand(cfg)
	result := &ompResult{status: p.probeOmp(ctx, cmd)}
	if result.status.Installed {
		reports, err := runOmpUsage(ctx, cmd, p.run)
		if err == nil {
			result.cards = ompProviderCards(reports, p.now())
			return result
		}
		result.status.Installed = false
		result.status.Stage, result.status.Error = stageFetch, err.Error()
		result.status.Hint = "Run `omp usage` on the machine running Kandev to see why, then refresh usage."
	}
	log.Printf("omp usage unavailable at %s stage: %s", result.status.Stage, result.status.Error)
	return result
}

// mergeOmp adds omp's readings to a report that the other sources have filled.
func (r *AllProvidersReport) mergeOmp(cfg map[string]any, result *ompResult) {
	if result == nil {
		return
	}
	r.OmpUsage = &result.status
	allowed := parseProviderList(trimmedString(cfg[configKeyProviders]))
	for _, card := range result.cards {
		id := card.Provider
		if id == "augment" || id == "auggie" {
			continue // read from its own Analytics API
		}
		// Listed in Settings even when the allowlist excludes it, so its Show
		// usage switch can add it.
		r.ompDetected = append(r.ompDetected, id)
		if len(allowed) > 0 && !slices.Contains(allowed, providersAll) && !slices.Contains(allowed, id) {
			continue
		}
		existing := slices.IndexFunc(r.Providers, func(u ProviderUsage) bool { return u.Provider == id })
		switch id {
		case "opencodego":
			if useAuthJSON(cfg) || openCodeOAuth(cfg) {
				continue // the operator pinned which login to report
			}
		case "cursor":
			// Cursor's own integration has more detail and honors the selected
			// team. omp only fills in when it has no usage and no team failed.
			if existing >= 0 || r.cursorVerificationFailed {
				continue
			}
		}
		if existing >= 0 {
			r.Providers[existing].applyOmp(card)
		} else {
			r.Providers = append(r.Providers, card)
		}
		r.Unavailable = slices.DeleteFunc(r.Unavailable, func(e ProviderError) bool { return e.Provider == id })
	}
}

// applyOmp updates a card's quota windows and plan. Details only codexbar has,
// such as reset credits, stay unless they belong to a different account.
func (u *ProviderUsage) applyOmp(card ProviderUsage) {
	if u.accountEmail != "" && !slices.Contains(card.ompEmails, "") &&
		!slices.ContainsFunc(card.ompEmails, func(email string) bool { return strings.EqualFold(email, u.accountEmail) }) {
		*u = card
		return
	}
	if card.Plan != "" || len(card.ompAccounts) > 0 {
		u.Plan = card.Plan
	}
	u.Windows, u.FetchedAt, u.Source = card.Windows, card.FetchedAt, card.Source
	u.ompAccounts, u.ompEmails = card.ompAccounts, card.ompEmails
	// These described codexbar's windows. omp's windows carry their own pace.
	u.PacePrime, u.PaceSec = nil, nil
}
