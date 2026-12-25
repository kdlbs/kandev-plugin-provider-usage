package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os/exec"
	"slices"
	"strconv"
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
	"openai-codex":       "codex",
	"alibaba-token-plan": "alibabatokenplan",
	"anthropic":          "claude",
	"github-copilot":     "copilot",
	"opencode-go":        "opencodego",
	"xai-oauth":          "grok",
	"kimi-code":          "kimi",
	"kimi-code-global":   "kimi",
	"minimax-code":       "minimax",
	"ollama-cloud":       "ollama",
	"cline-pass":         "clinepass",
	"muse-code":          "muse",
	"charm-hyper":        "hyper",
}

func ompProviderID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if alias := ompProviderAliases[id]; alias != "" {
		return alias
	}
	if codexbarOutputID(id) != id || providerAliases[id] != "" || slices.Contains(codexbarOtherNames, id) || slices.Contains(reservedIDs, id) {
		return "omp-" + id // an extension's own id, which settings read as something else
	}
	return id
}

// reservedIDs are not providers: settings use them as selectors, and "omp" for
// the source itself.
var reservedIDs = []string{providersAll, providersBoth, pillCurrent, sourceOmp}

// ompBuiltinProviders are the usage providers omp itself ships. They name their
// plans and limits after products, so those names are safe to publish. An omp
// extension can put anything in them, including the account.
var ompBuiltinProviders = []string{
	"alibaba-token-plan", "anthropic", "charm-hyper", "cline-pass", "commandcode", "cursor", "devin",
	"fireworks-nexus", "github-copilot", "google-ai-ultra", "kimi-code", "kimi-code-global", "kiro",
	"litellm", "minimax-code", "muse-code", "neuralwatt", "ollama", "ollama-cloud", "openai-codex",
	"opencode-go", "stencil", "synthetic", "umans", "venice", "xai-oauth", "zai",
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
		// When this login was made, in epoch ms.
		AuthorizedAt float64 `json:"authorizedAt"`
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
		Tier        string `json:"tier"`
		ModelID     string `json:"modelId"`
		SharedGroup string `json:"sharedGroup"` // one part of the account's quota
		AccountID   string `json:"accountId"`
		ProjectID   string `json:"projectId"`
		OrgID       string `json:"orgId"`
		Shared      bool   `json:"shared"` // covers the whole account
	} `json:"scope"`
	Window struct {
		ID         string  `json:"id"`
		Label      string  `json:"label"`
		DurationMs float64 `json:"durationMs"`
		ResetsAt   float64 `json:"resetsAt"`   // epoch ms
		ResetLabel string  `json:"resetLabel"` // set when resetsAt is not a full reset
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
	Remaining         *float64 `json:"remaining"`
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
	if r.Provider == "umans" {
		return r.metadata("plan")
	}
	// These name their plan in each limit's tier.
	if (r.Provider == "github-copilot" || r.Provider == "muse-code") && len(r.Limits) > 0 {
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
	// provider is omp's own id. Several of them can share one card, such as
	// Kimi's two deployments, and their accounts are unrelated.
	provider                                    string
	email, accountID, projectID, orgID, orgName string
	// credentialID is the login omp stored. Only reports carry it.
	credentialID string
	// unclear marks a report that names more than one account.
	unclear bool
	// reported marks an identity from a usage report. Reports name the credential
	// they were read with, unless omp does not store it.
	reported bool
	// combined marks a report that omp built from several logins of one account.
	// credentialID then names them all.
	combined bool
}

// mayHideOrg reports a reading that omp may have combined from organizations or
// members with separate quotas. It keeps one limit of each kind, so another one
// can have some left. omp only tells organizations apart for these two, and
// members only by their email.
func (a ompIdentity) mayHideOrg() bool {
	return a.combined && (a.orgID == "" || a.email == "" || a.provider != "openai-codex" && a.provider != "anthropic")
}

func identityConflict(a, b string) bool { return a != "" && b != "" && !strings.EqualFold(a, b) }
func idConflict(a, b string) bool       { return a != "" && b != "" && a != b }

// same reports whether two omp identities are certainly one account. A wrong
// match would show one account's usage under another, so anything unclear is a
// different account. The organization must match even when absent. An account ID
// alone can name a workspace that several members share, except on GitHub. An
// API key without a login has nothing to match.
func (a ompIdentity) same(b ompIdentity) bool {
	github := a.provider == "github-copilot"
	if github { // logins are not case-sensitive, unlike other ids
		a.accountID, b.accountID = strings.ToLower(a.accountID), strings.ToLower(b.accountID)
	}
	if a.unclear || b.unclear || a.provider != b.provider || a.orgID != b.orgID || a.orgName != b.orgName ||
		idConflict(a.credentialID, b.credentialID) || identityConflict(a.email, b.email) ||
		idConflict(a.accountID, b.accountID) || idConflict(a.projectID, b.projectID) {
		return false
	}
	switch {
	case a.credentialID != "" && b.credentialID != "":
		return true
	case a.combined || b.combined:
		return false // part of the usage can belong to a login that is gone
	case a.reported && b.reported:
		return false // one user can have several keys with their own limits
	case a.email != "" || b.email != "":
		return a.email != "" && b.email != ""
	}
	return github && a.accountID != "" && b.accountID != ""
}

// ompAccount is one signed-in account and its latest known reading.
type ompAccount struct {
	ompIdentity
	plan      string
	fetchedAt time.Time
	windows   []UtilizationWindow // empty when no reading is known
	readFrom  ompIdentity         // the account as it was when windows were read
	unread    bool                // not read this time; windows, if any, are an earlier reading
	apiKey    bool
	// unmetered marks a key that is probably billed by use, so it has no quota to
	// read. It is not listed, but it can still have something left.
	unmetered bool
	loginAt   time.Time // when an unread account signed in, if known
}

// identity combines the report's metadata with the scopes of its limits.
func (r ompReport) identity() ompIdentity {
	identity := ompIdentity{provider: r.Provider, reported: true, email: r.metadata("email"), orgName: r.metadata("orgName")}
	if id, ok := r.Metadata["credentialId"].(float64); ok {
		identity.credentialID = strconv.FormatFloat(id, 'f', -1, 64)
	}
	if ids, ok := r.Metadata["credentialIds"].([]any); ok && len(ids) > 1 {
		identity.credentialID, identity.combined = fmt.Sprint(ids...), true // omp sorts them
	}
	resolve := func(key string, scope func(ompLimit) string) string {
		id := r.metadata(key)
		for _, limit := range r.Limits {
			identity.unclear = identity.unclear || idConflict(id, scope(limit))
			id = cmp.Or(id, scope(limit))
		}
		return id
	}
	identity.accountID = resolve("accountId", func(l ompLimit) string { return l.Scope.AccountID })
	identity.projectID = resolve("projectId", func(l ompLimit) string { return l.Scope.ProjectID })
	identity.orgID = resolve("orgId", func(l ompLimit) string { return l.Scope.OrgID })
	return identity
}

func (r ompReport) account(now time.Time) ompAccount {
	account := ompAccount{
		ompIdentity: r.identity(),
		plan:        r.plan(),
		fetchedAt:   ompTime(r.FetchedAt),
		// Other providers report no limits when there is nothing to meter.
		unread: len(r.Limits) == 0 && r.Provider == "anthropic" && r.Metadata["spendOnly"] != true,
	}
	account.readFrom = account.ompIdentity
	if account.fetchedAt.IsZero() || account.fetchedAt.After(now) {
		account.fetchedAt = now
	}
	labels := map[string]int{}
	var durations []string
	for _, limit := range r.Limits {
		if window, ok := limit.toWindow(r, account.fetchedAt); ok {
			account.windows = append(account.windows, window)
			durations = append(durations, limit.Window.Label)
			labels[window.Label]++
		}
	}
	for i := range account.windows {
		// Some providers give every limit the same name, told apart by window.
		if window := &account.windows[i]; labels[window.Label] > 1 && durations[i] != "" {
			window.Label = strings.TrimPrefix(window.Label+" · "+durations[i], " · ")
		}
	}
	if !slices.Contains(ompBuiltinProviders, r.Provider) {
		for i := range account.windows {
			account.windows[i].hideLabel(i + 1)
		}
	}
	return account
}

// hideLabel keeps the window's own name for the authenticated webhook and
// publishes a neutral one.
func (w *UtilizationWindow) hideLabel(number int) {
	w.privateLabel, w.Label = w.Label, fmt.Sprintf("Limit %d", number)
	w.sourceExtraID = w.Label
	if w.WindowSeconds != nil {
		if duration := windowLabelFromMinutes(int(*w.WindowSeconds / 60)); duration != "" {
			w.Label += " · " + duration
		}
	}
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
	case "github-copilot":
		return l.ID == "copilot:chat" || l.ID == "copilot:completions"
	case "muse-code":
		return false // tier names the plan
	case "devin":
		// Some plans leave a model outside the quota.
		return !strings.HasPrefix(l.ID, "devin:quota:") || r.Metadata["sweFree"] == true
	case "anthropic":
		if l.ID == "anthropic:extra" {
			// Usage-billed seats have no other quota.
			return r.Metadata["spendOnly"] != true || slices.ContainsFunc(r.Limits, func(l ompLimit) bool { return l.Scope.Shared })
		}
	case "openai-codex":
		if l.ID == "openai-codex:spend-cap" {
			// The cap limits the account only on seats without plan windows.
			return r.limit("openai-codex:primary") != nil || r.limit("openai-codex:secondary") != nil
		}
	case "cursor":
		switch l.ID {
		case "cursor:usd:individual-plan", "cursor:usd:individual-overall":
			return false
		case "cursor:usd:individual-auto", "cursor:usd:individual-api", "cursor:usd:individual-ondemand":
			return true
		}
		// Older plans count requests per model. The current quotas replace them.
		return strings.HasPrefix(l.ID, "cursor:requests:") || slices.ContainsFunc(r.Limits, func(other ompLimit) bool {
			return strings.HasPrefix(other.ID, "cursor:usd:individual-") && other.ID != "cursor:usd:individual-ondemand"
		})
	case "xai-oauth":
		return l.ID != "xai-oauth:credits:1w" && l.ID != "xai-oauth:included:1mo"
	case "kiro":
		return l.ID != "kiro:credits"
	case "kimi-code", "kimi-code-global":
		return l.Window.ID != "5h" && l.Window.ID != "7d" // purchased and total amounts
	case "umans":
		return l.ID == "umans:concurrency"
	}
	// Like omp, let only account-wide limits count when the report has any.
	return l.Scope.Tier != "" || l.Scope.SharedGroup != "" || !l.Scope.Shared && slices.ContainsFunc(r.Limits, func(other ompLimit) bool {
		return other.Scope.Shared && other.Scope.SharedGroup == "" && other.Scope.ModelID == ""
	})
}

// partOnly reports whether a limit can be spent while requests still work,
// although it belongs in the headline percentage.
func (l ompLimit) partOnly(r ompReport, fetchedAt time.Time) bool {
	switch r.Provider {
	case "opencode-go":
		// Paid balance can take over, which omp cannot read.
		return l.ID == "monthly"
	}
	return ompAlternatives(r) && slices.ContainsFunc(r.Limits, func(other ompLimit) bool {
		spent := other.limitReached(r, fetchedAt)
		return spent == nil || !*spent
	})
}

// ompAlternatives reports whether the provider's limits stand in for each
// other, so that requests work while any of them has something left.
func ompAlternatives(r ompReport) bool { return r.Provider == "neuralwatt" || r.Provider == "venice" }

// limitReached returns omp's verdict, or nil when it gave none.
func (l ompLimit) limitReached(r ompReport, fetchedAt time.Time) *bool {
	if reset := ompTime(l.Window.ResetsAt); !reset.IsZero() && !reset.After(fetchedAt) {
		// omp can still return a period that has ended. It says nothing about
		// the current one.
		return new(bool)
	}
	if l.Status == "" {
		if _, ok := l.Amount.usedPercent(); !ok && l.Amount.Remaining != nil {
			spent := *l.Amount.Remaining <= 0
			return &spent
		}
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

// ompResetVerbs covers limits whose resetsAt is not a full reset.
var ompResetVerbs = map[string]string{"expires": "expires", "regen": "partly refills", "tick": "partly refills"}

func (l ompLimit) toWindow(r ompReport, fetchedAt time.Time) (UtilizationWindow, bool) {
	window := UtilizationWindow{
		Label:         l.Label,
		ResetAt:       ompTime(l.Window.ResetsAt),
		ResetVerb:     ompResetVerbs[l.Window.ResetLabel],
		Scoped:        l.scoped(r),
		partOnly:      l.partOnly(r, fetchedAt),
		alternative:   ompAlternatives(r),
		sourceExtraID: l.ID,
		limitReached:  l.limitReached(r, fetchedAt),
	}
	pct, ok := l.Amount.usedPercent()
	if !ok {
		// A balance can be spent without having a percentage.
		if window.limitReached == nil || !*window.limitReached {
			return UtilizationWindow{}, false
		}
		window.UsageUnknown, window.Detail = true, "Limit reached"
	}
	window.UtilizationPct = pct
	duration := time.Duration(l.Window.DurationMs) * time.Millisecond
	if duration > 0 {
		seconds := int64(duration / time.Second)
		window.WindowSeconds = &seconds
		if ok && !window.ResetAt.IsZero() && l.Window.ResetLabel == "" && pct <= 100 {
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
			ompIdentity: ompIdentity{provider: a.Provider, email: a.Email, accountID: a.AccountID, projectID: a.ProjectID, orgID: a.OrgID, orgName: a.OrgName},
			unread:      true, apiKey: a.Type == "api_key", loginAt: ompTime(a.AuthorizedAt),
		})
	}
	return providers
}

// earlierPositions finds each account in the earlier list, or -1.
func (p ompProvider) earlierPositions(earlier []ompAccount) []int {
	positions, claimed := make([]int, len(p.accounts)), make([]bool, len(earlier))
	for i, account := range p.accounts {
		positions[i] = -1
		for j, e := range earlier {
			// Compare with the account the reading came from. What omp said since
			// can be less specific.
			if ompHasReading(e) {
				e.ompIdentity = e.readFrom
			}
			if !claimed[j] && e.same(account.ompIdentity) {
				positions[i], claimed[j] = j, true
				break
			}
		}
	}
	return positions
}

// withEarlierReadings gives each account that omp could not read its own last
// reading, and keeps accounts in their earlier order so their numbers stay
// stable. A report always stands as it is, even without limits: the key behind
// a stored login can change, and omp removes limits that a saved reset cleared.
func (p ompProvider) withEarlierReadings(earlier []ompAccount) ompProvider {
	type placed struct {
		ompAccount
		position int
	}
	var accounts []placed
	positions := p.earlierPositions(earlier)
	for i, account := range p.accounts {
		position := positions[i]
		if account.unread && !account.reported && ompNoReading(account) {
			if position >= 0 && ompHasReading(earlier[position]) && !account.loginAt.After(earlier[position].fetchedAt) {
				account.windows, account.plan, account.fetchedAt = earlier[position].windows, earlier[position].plan, earlier[position].fetchedAt
				account.readFrom = earlier[position].readFrom
			} else if account.apiKey && account.provider == "anthropic" {
				account.unmetered, account.unread = true, false
			}
		}
		if account.unmetered {
			position = math.MaxInt // after the listed accounts, which are numbered
		} else if position < 0 {
			position = len(earlier) + i
		}
		accounts = append(accounts, placed{account, position})
	}
	slices.SortStableFunc(accounts, func(a, b placed) int { return cmp.Compare(a.position, b.position) })
	p.accounts = make([]ompAccount, len(accounts))
	for i, account := range accounts {
		p.accounts[i] = account.ompAccount
	}
	return p
}

// metered returns the accounts to list. The others are always last.
func (p ompProvider) metered() []ompAccount {
	if i := slices.IndexFunc(p.accounts, func(a ompAccount) bool { return a.unmetered }); i >= 0 {
		return p.accounts[:i]
	}
	return p.accounts
}

func countAccounts(accounts []ompAccount, match func(ompAccount) bool) (count int) {
	for _, account := range accounts {
		if match(account) {
			count++
		}
	}
	return count
}

func (p ompProvider) any(match func(ompAccount) bool) bool {
	return slices.ContainsFunc(p.accounts, match)
}

func ompHasReading(a ompAccount) bool   { return len(a.windows) > 0 }
func ompNoReading(a ompAccount) bool    { return len(a.windows) == 0 }
func ompFreshReading(a ompAccount) bool { return len(a.windows) > 0 && !a.unread }
func ompUnread(a ompAccount) bool       { return a.unread }

// ompAccountNames labels accounts, adding detail only to names that repeat.
func ompAccountNames(accounts []ompAccount) []string {
	names := make([]string, len(accounts))
	for i, account := range accounts {
		names[i] = cmp.Or(account.email, account.accountID, account.projectID)
	}
	for _, detail := range []func(ompAccount) string{
		func(a ompAccount) string { return a.orgName },
		func(a ompAccount) string { return a.orgID },
		func(a ompAccount) string { return a.accountID },
	} {
		seen := map[string]int{}
		for _, name := range names {
			seen[strings.ToLower(name)]++
		}
		for i, account := range accounts {
			if extra := detail(account); names[i] != "" && extra != "" && extra != names[i] && seen[strings.ToLower(names[i])] > 1 {
				names[i] += " · " + extra
			}
		}
	}
	return names
}

// card combines the accounts into one provider card. With several accounts each
// window carries its account's 1-based position; the names stay private.
func (p ompProvider) card() (card ProviderUsage) {
	hidden := countAccounts(p.accounts, func(a ompAccount) bool { return ompNoReading(a) || a.mayHideOrg() })
	p.accounts = p.metered()
	card = ProviderUsage{
		Provider: p.id, Source: sourceOmp, accounts: p.accounts,
		accountsUnread: countAccounts(p.accounts, ompUnread),
		accountsHidden: hidden,
	}
	several, planSet := len(p.accounts) > 1, false
	defer func() {
		if p.any(func(a ompAccount) bool { return !slices.Contains(ompBuiltinProviders, a.provider) }) {
			card.privatePlan, card.Plan = card.Plan, ""
		}
	}()
	for i, account := range p.accounts {
		if ompNoReading(account) {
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
			if several {
				window.Account, window.FetchedAt = i+1, account.fetchedAt
				window.sourceSlot = nil // a slot is unique only within one account
				if window.sourceExtraID != "" {
					window.sourceExtraID = fmt.Sprintf("%d/%s", i+1, window.sourceExtraID)
				}
			}
			card.Windows = append(card.Windows, window)
		}
	}
	if several {
		card.accountNames = ompAccountNames(p.accounts)
		if card.accountsUnread > 0 {
			card.DetailWarning = fmt.Sprintf("omp could not read %d of %d accounts.", card.accountsUnread, len(p.accounts))
		}
	}
	return card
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

// codexbarOtherNames are the names CodexBar's CLI accepts for providers that omp
// cannot read, where they differ from the id in its output.
var codexbarOtherNames = strings.Fields(`
	11labs abacus-ai abacusai ai& ai-and alibaba-coding-plan aoai ark aws-bedrock azure-openai bailian
	bob bobshell bytedance chutes.ai claude-platform claw-router deep-infra deep-seek dg di ds eleven fw
	gk groq-api groqcloud helm-code hermes hf ibm-bob kilo-ai lc llm-api-key-proxy llm-proxy long-cat
	manicode mistral-ai notion-ai notionai nous-portal open-design openai-api or qwen qwen-cloud
	qwen-token-plan r8 sakana-ai sf step-fun sub-2-api t3 t3-chat trae-cn volcengine warp-ai
	warp-terminal wayfinder-router xiaomi-mimo zen-mux`)

// dropUnrequested removes CodexBar's answers about another provider than the one
// asked for. The allowlist also selects providers that only omp has, and
// CodexBar's CLI answers a name it does not know with its default provider.
func dropUnrequested(cfg map[string]any, entries []cbEntry) []cbEntry {
	return slices.DeleteFunc(entries, func(e cbEntry) bool {
		id := codexbarOutputID(e.requested)
		if id == "" || e.Provider == "" || e.Provider == id || id == providersBoth || slices.Contains(codexbarOtherNames, id) {
			return false
		}
		// An omp extension can have any id, so with omp on no other name is trusted.
		return cfg[configKeyOmpEnabled] == "on" ||
			slices.ContainsFunc(ompBuiltinProviders, func(builtin string) bool { return ompProviderID(builtin) == id })
	})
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
	return !providerDisabled(cfg, id) && (len(allowed) == 0 || slices.ContainsFunc(allowed, func(name string) bool {
		return name == providersAll || codexbarOutputID(name) == id || name == providersBoth && (id == "codex" || id == "claude")
	}))
}

// ompPinned reports a provider whose login the operator chose in Settings.
func ompPinned(cfg map[string]any, id string) bool {
	return id == "opencodego" && (useAuthJSON(cfg) || openCodeOAuth(cfg))
}

// ompUnreadAfter is the age at which a reading counts as unread. omp returns an
// account's last good report when it cannot fetch a new one.
func ompUnreadAfter(pollMinutes float64) time.Duration {
	return max(10*time.Minute, time.Duration(2*pollMinutes*float64(time.Minute)))
}

// mergeOmp adds omp's readings to a report that the other sources have filled.
// earlier is the previous report. An account keeps its reading from there only
// while omp fails or still has the account but could not read it.
func (r *AllProvidersReport) mergeOmp(cfg map[string]any, result *ompResult, earlier *AllProvidersReport, now time.Time) {
	if result == nil {
		return
	}
	r.OmpUsage, r.ompAccounts = &result.status, map[string][]ompAccount{}
	if earlier == nil {
		earlier = &AllProvidersReport{}
	}
	r.keepCodexbarCards(cfg, earlier)
	providers, reason := result.providers, "omp could not read usage for this provider"
	if !result.status.Installed {
		reason = "omp usage failed: " + result.status.Error
		for _, id := range slices.Sorted(maps.Keys(earlier.ompAccounts)) {
			accounts := slices.Clone(earlier.ompAccounts[id])
			for i := range accounts {
				accounts[i].unread = !accounts[i].unmetered
			}
			providers = append(providers, ompProvider{id: id, accounts: accounts})
		}
	}
	for _, provider := range providers {
		id := provider.id
		for i := range provider.accounts {
			if account := &provider.accounts[i]; now.Sub(account.fetchedAt) > ompUnreadAfter(r.PollMinutes) && ompHasReading(*account) {
				account.unread = true
			}
		}
		provider = provider.withEarlierReadings(earlier.ompAccounts[id])
		if len(provider.accounts) == 0 || id == "augment" || id == "auggie" {
			continue // Augment is read from its own Analytics API
		}
		// Listed in Settings even when the allowlist excludes it, so its Show
		// usage switch can add it.
		if len(provider.metered()) > 0 {
			r.ompDetected = append(r.ompDetected, id)
		}
		if !ompAllowed(cfg, id) {
			continue
		}
		if ompPinned(cfg, id) {
			continue
		}
		r.ompAccounts[id] = provider.accounts
		live := slices.IndexFunc(r.Providers, func(u ProviderUsage) bool { return u.Provider == id })
		if id == "cursor" && (live >= 0 || r.cursorVerificationFailed) {
			// Cursor's own integration has more detail and honors the selected
			// team. omp only fills in when it has no usage and no team failed.
			if live >= 0 {
				r.Providers[live].hideAccounts(provider.accounts)
			}
			continue
		}
		card, fresh := provider.card(), provider.any(ompFreshReading)
		codexbar, known := r.codexbarCards[id]
		if !known {
			codexbarFailed := r.codexbarFailed(id)
			if fresh {
				r.Unavailable = slices.DeleteFunc(r.Unavailable, func(e ProviderError) bool { return e.Provider == id })
			} else if provider.any(ompUnread) && r.addFailure(id, reason) && !codexbarFailed {
				r.ompOnlyFailures = append(r.ompOnlyFailures, id)
			}
			if len(card.Windows) > 0 {
				r.Providers = append(r.Providers, card)
			}
			continue
		}
		// The two sources' quotas are never combined: codexbar rarely says enough
		// to prove which of several logins it read.
		measured := len(codexbar.Windows) > 0
		if !fresh && (len(card.Windows) == 0 || measured && !codexbar.FetchedAt.Before(card.FetchedAt)) {
			codexbar.hideAccounts(provider.accounts)
		} else {
			if !fresh {
				r.addFailure(id, reason)
			}
			another := !codexbar.sharesAccount(card.accounts)
			codexbar.applyOmp(card)
			if measured {
				// Codexbar may have newer usage of an unread account.
				codexbar.accountsHidden = max(codexbar.accountsHidden, codexbar.accountsUnread)
			}
			if another {
				codexbar.accountsHidden++ // a login that omp does not know
			}
		}
		if live >= 0 {
			r.Providers[live] = codexbar
			continue
		}
		if fresh && !codexbar.hasCodexbarDetails() {
			r.Unavailable = slices.DeleteFunc(r.Unavailable, func(e ProviderError) bool { return e.Provider == id })
		} else {
			r.addFailure(id, codexbarFailure) // marks what it supplied as earlier
			r.codexbarRestored = true
		}
		r.Providers = append(r.Providers, codexbar)
	}
	// omp has no account left for these, so only codexbar's own card remains.
	for _, id := range slices.Sorted(maps.Keys(r.codexbarCards)) {
		if !slices.ContainsFunc(r.Providers, func(u ProviderUsage) bool { return u.Provider == id }) {
			r.addFailure(id, codexbarFailure)
			r.codexbarRestored = true
			r.Providers = append(r.Providers, r.codexbarCards[id])
		}
	}
}

const codexbarFailure = "CodexBar could not refresh this provider"

// keepCodexbarCards records codexbar's own cards before omp changes them, and
// keeps the earlier ones that codexbar failed to refresh.
func (r *AllProvidersReport) keepCodexbarCards(cfg map[string]any, earlier *AllProvidersReport) {
	r.codexbarCards = map[string]ProviderUsage{}
	for _, card := range r.Providers {
		if card.Provider != "augment" { // read from its own API, with its own credentials
			r.codexbarCards[card.Provider] = card
		}
	}
	for id, card := range earlier.codexbarCards {
		// Cursor's integration handles its own failures.
		if _, live := r.codexbarCards[id]; !live && id != "cursor" && !ompPinned(cfg, id) && ompAllowed(cfg, id) && r.codexbarFailed(id) {
			r.codexbarCards[id] = card
		}
	}
}

// addFailure reports whether the provider had no failure yet.
func (r *AllProvidersReport) addFailure(id, message string) bool {
	if slices.ContainsFunc(r.Unavailable, func(e ProviderError) bool { return e.Provider == id }) {
		return false
	}
	r.Unavailable = append(r.Unavailable, ProviderError{Provider: id, Kind: "provider_unavailable", Message: message})
	return true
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

// hideAccounts records omp accounts that this codexbar card does not cover.
func (u *ProviderUsage) hideAccounts(accounts []ompAccount) {
	if u.Provider == "cursor" {
		// Cursor's integration knows its login. A selected team stands alone.
		accounts = slices.DeleteFunc(slices.Clone(accounts), func(a ompAccount) bool {
			return u.TeamID != "" || a.email != "" && strings.EqualFold(a.email, u.accountEmail)
		})
	}
	u.accountsHidden, u.accountsUnread = len(accounts), countAccounts(accounts, ompUnread)
}

// sharesAccount reports whether codexbar may have read one of these accounts.
func (u *ProviderUsage) sharesAccount(accounts []ompAccount) bool {
	return slices.ContainsFunc(accounts, func(a ompAccount) bool {
		// The account a kept reading came from can be known better than the
		// login that omp lists now.
		return !u.codexbarConflicts(a.ompIdentity) && (ompNoReading(a) || !u.codexbarConflicts(a.readFrom))
	})
}

// codexbarConflicts reports whether codexbar read a different account than a.
func (u *ProviderUsage) codexbarConflicts(a ompIdentity) bool {
	email, login := u.accountEmail, ""
	if !strings.Contains(email, "@") {
		// CodexBar puts an account's label here when it has no email. For Copilot
		// that is the GitHub login, sometimes followed by the plan.
		login, _, _ = strings.Cut(email, " (")
		email = ""
	}
	return identityConflict(email, a.email) ||
		u.Provider == "copilot" && identityConflict(login, a.accountID) ||
		u.Provider == "codex" && identityConflict(u.accountID, a.accountID) || // both use the ChatGPT account id
		identityConflict(u.accountOrganization, a.orgName) && !strings.EqualFold(u.accountOrganization, a.orgID)
}

// applyOmp updates a card's quota windows and plan. Details only codexbar has,
// such as reset credits, stay unless they belong to a different account.
func (u *ProviderUsage) applyOmp(card ProviderUsage) {
	if !u.sharesAccount(card.accounts) {
		*u = card
		return
	}
	if card.Plan != "" || card.privatePlan != "" || len(card.accounts) > 1 {
		u.Plan, u.privatePlan = card.Plan, card.privatePlan
	}
	u.Windows, u.FetchedAt, u.Source = card.Windows, card.FetchedAt, card.Source
	u.DetailWarning, u.accounts, u.accountNames = card.DetailWarning, card.accounts, card.accountNames
	u.accountsHidden, u.accountsUnread = card.accountsHidden, card.accountsUnread
	// These described codexbar's windows. omp's windows carry their own pace.
	u.PacePrime, u.PaceSec = nil, nil
	u.AntigravityQuotaGroups, u.AntigravityLastReported = nil, nil
}
