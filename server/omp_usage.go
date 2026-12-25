package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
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
	"openai-codex":     "codex",
	"anthropic":        "claude",
	"github-copilot":   "copilot",
	"opencode-go":      "opencodego",
	"xai-oauth":        "grok",
	"kimi-code":        "kimi",
	"kimi-code-global": "kimi",
	"minimax-code":     "minimax",
	"ollama-cloud":     "ollama",
	"cline-pass":       "clinepass",
	"muse-code":        "muse",
}

func ompProviderID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if alias := ompProviderAliases[id]; alias != "" {
		return alias
	}
	return id
}

// --- `omp usage --json` wire types (subset) ------------------------------------

type ompOutput struct {
	Reports []ompReport `json:"reports"`
	// Stored credentials with no usage report this time.
	AccountsWithoutUsage []struct {
		Provider  string `json:"provider"`
		Type      string `json:"type"` // "oauth" or "api_key"
		Email     string `json:"email"`
		AccountID string `json:"accountId"`
		ProjectID string `json:"projectId"`
		OrgID     string `json:"orgId"`
		OrgName   string `json:"orgName"`
	} `json:"accountsWithoutUsage"`
}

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
	// Status is omp's verdict. It can differ from the percentage, for example
	// when paid overage keeps a fully used window working.
	Status string `json:"status"`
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

// --- accounts ------------------------------------------------------------------

// ompIdentity tells accounts apart. It never leaves the plugin.
type ompIdentity struct {
	email, accountID, projectID, orgID string
}

func identityConflict(a, b string) bool { return a != "" && b != "" && !strings.EqualFold(a, b) }

func (a ompIdentity) conflicts(b ompIdentity) bool {
	return identityConflict(a.email, b.email) || identityConflict(a.accountID, b.accountID) ||
		identityConflict(a.projectID, b.projectID) || identityConflict(a.orgID, b.orgID)
}

// same reports whether two identities share an identifier and disagree on none.
// An organization alone is not enough: its members have separate quotas.
func (a ompIdentity) same(b ompIdentity) bool {
	return !a.conflicts(b) && (a.email != "" && b.email != "" || a.accountID != "" && b.accountID != "" ||
		a.projectID != "" && b.projectID != "")
}

// ompAccount is one signed-in account and its latest known reading.
type ompAccount struct {
	ompIdentity
	name      string
	orgName   string
	plan      string
	fetchedAt time.Time
	windows   []UtilizationWindow // empty when no reading is known
	unread    bool                // not read this time; windows, if any, are an earlier reading
	apiKey    bool
}

func (r ompReport) account(now time.Time) ompAccount {
	account := ompAccount{
		ompIdentity: ompIdentity{
			email: r.metadata("email"), accountID: r.metadata("accountId"),
			projectID: r.metadata("projectId"), orgID: r.metadata("orgId"),
		},
		orgName:   r.metadata("orgName"),
		plan:      r.plan(),
		fetchedAt: ompTime(r.FetchedAt),
		// Usage-billed seats legitimately have no limits.
		unread: len(r.Limits) == 0 && r.Metadata["spendOnly"] != true,
	}
	if account.fetchedAt.IsZero() || account.fetchedAt.After(now) {
		account.fetchedAt = now
	}
	for _, limit := range r.Limits {
		if window, ok := limit.toWindow(r, account.fetchedAt); ok {
			account.windows = append(account.windows, window)
		}
	}
	return account
}

func (r ompReport) limit(id string) *ompLimit {
	i := slices.IndexFunc(r.Limits, func(l ompLimit) bool { return l.ID == id })
	if i < 0 {
		return nil
	}
	return &r.Limits[i]
}

// scoped reports whether a limit covers only part of the account's usage, such
// as one model, or an extra allowance beside the plan. Reaching a scoped limit
// does not stop the account.
func (l ompLimit) scoped(r ompReport) bool {
	if l.Scope.ModelID != "" {
		return true
	}
	switch r.Provider {
	case "github-copilot", "muse-code":
		return false // tier names the plan
	case "devin":
		return !strings.HasPrefix(l.ID, "devin:quota:")
	case "anthropic":
		return l.Scope.Tier != "" || l.ID == "anthropic:extra"
	case "openai-codex":
		if l.ID == "openai-codex:spend-cap" {
			// The cap limits the account only on seats without plan windows.
			return r.limit("openai-codex:primary") != nil || r.limit("openai-codex:secondary") != nil
		}
	case "cursor":
		switch l.ID {
		case "cursor:usd:individual-auto", "cursor:usd:individual-api", "cursor:usd:individual-ondemand":
			return true
		}
	case "xai-oauth":
		return l.ID != "xai-oauth:credits:1w" && l.ID != "xai-oauth:included:1mo"
	case "kiro":
		return l.ID != "kiro:credits"
	case "umans":
		return l.ID == "umans:concurrency"
	}
	return l.Scope.Tier != ""
}

// limitReached returns omp's verdict, or nil when it gave none.
func (l ompLimit) limitReached(r ompReport) *bool {
	if l.Status == "" {
		return nil
	}
	reached := l.Status == "exhausted"
	if reached && r.Provider == "xai-oauth" && !l.scoped(r) {
		// Spent credits keep working while on-demand headroom remains.
		if onDemand := r.limit("xai-oauth:on-demand"); onDemand != nil && onDemand.Status != "exhausted" {
			reached = false
		}
	}
	return &reached
}

func (l ompLimit) toWindow(r ompReport, fetchedAt time.Time) (UtilizationWindow, bool) {
	pct, ok := l.Amount.usedPercent()
	if !ok {
		return UtilizationWindow{}, false
	}
	window := UtilizationWindow{
		Label:            l.Label,
		UtilizationPct:   pct,
		ResetAt:          ompTime(l.Window.ResetsAt),
		ResetDescription: l.Window.ResetLabel,
		Scoped:           l.scoped(r),
		sourceExtraID:    l.ID,
		limitReached:     l.limitReached(r),
	}
	duration := time.Duration(l.Window.DurationMs) * time.Millisecond
	if duration > 0 {
		seconds := int64(duration / time.Second)
		window.WindowSeconds = &seconds
		if !window.ResetAt.IsZero() && pct <= 100 {
			window.Pace = linearUsagePace(pct, window.ResetAt.Add(-duration), window.ResetAt, fetchedAt)
		}
	}
	switch r.Provider {
	case "openai-codex", "anthropic":
		// Their account-wide windows are named by duration, like codexbar's.
		if label := windowLabelFromMinutes(int(duration / time.Minute)); label != "" && !window.Scoped {
			window.Label = label
		}
	case "cursor":
		// The Cursor panel identifies its three allowances by these labels.
		switch l.ID {
		case "cursor:usd:individual-auto":
			window.Label = "Auto Usage"
		case "cursor:usd:individual-api":
			window.Label = "API Usage"
		case "cursor:usd:individual-plan", "cursor:usd:individual-overall":
			window.Label = "Total Usage"
		}
	}
	return window, true
}

// ompProvider is every signed-in account of one provider.
type ompProvider struct {
	id       string
	accounts []ompAccount
}

func (d ompOutput) providers(now time.Time) []ompProvider {
	var providers []ompProvider
	add := func(id string, account ompAccount) {
		if id = ompProviderID(id); id == "" {
			return
		}
		i := slices.IndexFunc(providers, func(p ompProvider) bool { return p.id == id })
		if i < 0 {
			i = len(providers)
			providers = append(providers, ompProvider{id: id})
		}
		if account.unread && slices.ContainsFunc(providers[i].accounts, func(other ompAccount) bool { return other.same(account.ompIdentity) }) {
			return // omp also lists an account whose cached report it returned
		}
		providers[i].accounts = append(providers[i].accounts, account)
	}
	for _, report := range d.Reports {
		add(report.Provider, report.account(now))
	}
	for _, a := range d.AccountsWithoutUsage {
		add(a.Provider, ompAccount{
			ompIdentity: ompIdentity{email: a.Email, accountID: a.AccountID, projectID: a.ProjectID, orgID: a.OrgID},
			orgName:     a.OrgName, unread: true, apiKey: a.Type == "api_key",
		})
	}
	return providers
}

// withEarlierReadings gives each unread account its own last reading, and keeps
// accounts in their earlier order so their numbers stay stable.
func (p ompProvider) withEarlierReadings(earlier []ompAccount) ompProvider {
	position := func(account ompAccount) int {
		i := slices.IndexFunc(earlier, func(e ompAccount) bool { return e.same(account.ompIdentity) })
		if i < 0 && len(p.accounts) == 1 && len(earlier) == 1 && account.ompIdentity == (ompIdentity{}) &&
			(account.apiKey || earlier[0].ompIdentity == (ompIdentity{})) {
			return 0 // API keys carry no identity; a sole account is still itself
		}
		return i
	}
	accounts := make([]ompAccount, 0, len(p.accounts))
	order := map[int]int{}
	for _, account := range p.accounts {
		i := position(account)
		if account.unread {
			if i >= 0 && len(earlier[i].windows) > 0 {
				account = earlier[i]
				account.unread = true
			} else if account.apiKey {
				continue // most API keys have no quota to read
			}
		}
		if i < 0 {
			i = len(earlier) + len(accounts)
		}
		order[len(accounts)] = i
		accounts = append(accounts, account)
	}
	indices := make([]int, len(accounts))
	for i := range indices {
		indices[i] = i
	}
	slices.SortStableFunc(indices, func(a, b int) int { return order[a] - order[b] })
	p.accounts = make([]ompAccount, len(accounts))
	for to, from := range indices {
		p.accounts[to] = accounts[from]
	}
	return p
}

func (p ompProvider) any(match func(ompAccount) bool) bool {
	return slices.ContainsFunc(p.accounts, match)
}

func ompHasReading(a ompAccount) bool   { return len(a.windows) > 0 }
func ompFreshReading(a ompAccount) bool { return len(a.windows) > 0 && !a.unread }
func ompUnread(a ompAccount) bool       { return a.unread }

// card combines the accounts into one provider card. With several accounts each
// window carries its account's 1-based position; the names stay private.
func (p ompProvider) card() ProviderUsage {
	card := ProviderUsage{Provider: p.id, Source: sourceOmp, omp: slices.Clone(p.accounts)}
	unread, planSet := 0, false
	for i := range card.omp {
		account := &card.omp[i]
		account.name = account.email
		if account.orgName != "" && account.email != "" && slices.ContainsFunc(card.omp[:i], func(other ompAccount) bool {
			return strings.EqualFold(other.email, account.email)
		}) {
			account.name += " · " + account.orgName // one login with several organizations
		}
		if account.unread {
			unread++
		}
		if !ompHasReading(*account) {
			continue
		}
		if !planSet {
			card.Plan, planSet = account.plan, true
		} else if card.Plan != account.plan {
			card.Plan = ""
		}
		if account.fetchedAt.After(card.FetchedAt) {
			card.FetchedAt = account.fetchedAt
		}
		for _, window := range account.windows {
			if len(card.omp) > 1 {
				window.Account = i + 1
				window.FetchedAt = account.fetchedAt
				window.sourceExtraID = fmt.Sprintf("%d/%s", i+1, window.sourceExtraID)
			}
			card.Windows = append(card.Windows, window)
		}
	}
	if unread > 0 && len(card.omp) > 1 {
		card.DetailWarning = fmt.Sprintf("omp could not read %d of %d accounts.", unread, len(card.omp))
	}
	return card
}

func (u *ProviderUsage) ompAccountNames() []string {
	if len(u.omp) < 2 {
		return nil
	}
	names := make([]string, len(u.omp))
	for i, account := range u.omp {
		names[i] = account.name
	}
	return names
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
		status.Stage, status.Error = stageProbe, ompError(err).Error()
		status.Hint = "Check that " + commandDisplay(cmd) + " exists and is executable, or change " + ompSettingName + "."
		return status
	}
	status.Installed = true
	// "omp/19.8.11"
	status.Version = strings.TrimPrefix(firstLine(string(out)), "omp/")
	return status
}

// ompError removes the command's own output from an error. It can name an
// account, and the status is logged and published without authentication.
func ompError(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return errors.New(exitErr.ProcessState.String())
	}
	return err
}

func runOmpUsage(ctx context.Context, cmd resolvedCommand, run runner) (doc ompOutput, err error) {
	ctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	out, runErr := run(ctx, cmd.Argv[0], append(argvTail(cmd), "usage", "--json")...)
	parseErr := json.Unmarshal(out, &doc)
	switch {
	case parseErr == nil && (runErr == nil || len(doc.Reports) > 0):
		return doc, nil
	case ctx.Err() != nil:
		return doc, fmt.Errorf("omp usage timed out: %w", ctx.Err())
	case runErr != nil:
		return doc, ompError(runErr)
	default:
		return doc, fmt.Errorf("parsing omp usage output: %w", parseErr)
	}
}

// --- merging into the report -----------------------------------------------------

type ompResult struct {
	status    InstallStatus
	providers []ompProvider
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
		doc, err := runOmpUsage(ctx, cmd, p.run)
		if err == nil {
			result.providers = doc.providers(p.now())
			return result
		}
		result.status.Installed = false
		result.status.Stage, result.status.Error = stageFetch, err.Error()
		result.status.Hint = "Run `omp usage` on the machine running Kandev to see why, then refresh usage."
	}
	log.Printf("omp usage unavailable at %s stage: %s", result.status.Stage, result.status.Error)
	return result
}

func ompAllowed(cfg map[string]any, id string) bool {
	allowed := parseProviderList(trimmedString(cfg[configKeyProviders]))
	return len(allowed) == 0 || slices.Contains(allowed, providersAll) || slices.Contains(allowed, id)
}

// mergeOmp adds omp's readings to a report that the other sources have filled.
// earlier is the previous report. An account keeps its reading from there only
// while omp fails or still has the account but could not read it.
func (r *AllProvidersReport) mergeOmp(cfg map[string]any, result *ompResult, earlier *AllProvidersReport) {
	if result == nil {
		return
	}
	r.OmpUsage = &result.status
	cached := map[string]*ProviderUsage{}
	if earlier != nil {
		for i := range earlier.Providers {
			cached[earlier.Providers[i].Provider] = &earlier.Providers[i]
		}
	}
	providers, reason := result.providers, "omp could not read usage for this provider"
	if !result.status.Installed {
		reason = "omp usage failed: " + result.status.Error
		for id, card := range cached {
			if len(card.omp) == 0 {
				continue
			}
			provider := ompProvider{id: id, accounts: slices.Clone(card.omp)}
			for i := range provider.accounts {
				provider.accounts[i].unread = true
			}
			providers = append(providers, provider)
		}
		slices.SortFunc(providers, func(a, b ompProvider) int { return strings.Compare(a.id, b.id) })
	}
	for _, provider := range providers {
		id := provider.id
		before := cached[id]
		if before != nil {
			provider = provider.withEarlierReadings(before.omp)
		} else {
			provider = provider.withEarlierReadings(nil)
		}
		if len(provider.accounts) == 0 || id == "augment" || id == "auggie" {
			continue // Augment is read from its own Analytics API
		}
		// Listed in Settings even when the allowlist excludes it, so its Show
		// usage switch can add it.
		r.ompDetected = append(r.ompDetected, id)
		if !ompAllowed(cfg, id) {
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
		if !provider.any(ompFreshReading) {
			// Another source's fresh reading beats an earlier one from omp.
			if existing >= 0 {
				continue
			}
			if provider.any(ompUnread) {
				r.addFailure(id, reason)
			}
			if provider.any(ompHasReading) {
				card := provider.card()
				if before != nil && before.hasCodexbarDetails() {
					details := *before
					details.applyOmp(card)
					card = details
				}
				r.Providers = append(r.Providers, card)
			}
			continue
		}
		card := provider.card()
		if existing < 0 && before != nil && before.hasCodexbarDetails() && r.codexbarFailed(id) {
			details := *before
			details.applyOmp(card)
			if details.hasCodexbarDetails() {
				// The failure entry marks these details as an earlier reading.
				r.addFailure(id, "CodexBar could not refresh this provider's extra details")
				r.Providers = append(r.Providers, details)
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

func (r *AllProvidersReport) addFailure(id, message string) {
	if !slices.ContainsFunc(r.Unavailable, func(e ProviderError) bool { return e.Provider == id }) {
		r.Unavailable = append(r.Unavailable, ProviderError{Provider: id, Kind: "provider_unavailable", Message: message})
	}
}

// codexbarFailed reports a CodexBar failure that says nothing about whether the
// account is still signed in there.
func (r *AllProvidersReport) codexbarFailed(id string) bool {
	return !r.Codexbar.Installed || slices.ContainsFunc(r.Unavailable, func(e ProviderError) bool {
		return (e.Provider == id || e.Provider == providersAll) && e.Kind != "not_configured"
	})
}

// hasCodexbarDetails reports details that omp usage does not replace.
func (u *ProviderUsage) hasCodexbarDetails() bool {
	return u.ResetCredits != nil || u.codexCreditBalance != nil || u.CopilotCredits != nil
}

// applyOmp updates a card's quota windows and plan. Details only codexbar has,
// such as reset credits, stay unless they belong to a different account.
func (u *ProviderUsage) applyOmp(card ProviderUsage) {
	codexbar := ompIdentity{email: u.accountEmail}
	if u.Provider == "codex" {
		codexbar.accountID = u.accountID // both sources use the ChatGPT account id
	}
	if !slices.ContainsFunc(card.omp, func(a ompAccount) bool { return !codexbar.conflicts(a.ompIdentity) }) {
		*u = card
		return
	}
	if card.Plan != "" || len(card.omp) > 1 {
		u.Plan = card.Plan
	}
	u.Windows, u.FetchedAt, u.Source = card.Windows, card.FetchedAt, card.Source
	u.omp, u.DetailWarning = card.omp, card.DetailWarning
	// These described codexbar's windows. omp's windows carry their own pace.
	u.PacePrime, u.PaceSec = nil, nil
}
