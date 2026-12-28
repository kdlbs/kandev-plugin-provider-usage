package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kdlbs/kandev/pluginsdk"
)

// omp is a provider with one card, like Claude or Codex. The card lists every
// account signed in to the omp CLI, whichever provider the account belongs to.

const (
	providerOmp = "omp"

	configKeyOmpEnabled = "omp_usage_enabled" // "off" (default) or "on"
	configKeyOmpCommand = "omp_usage_command"
)

var errOmpNotFound = errors.New(`omp was not found on PATH. Install it on the machine running Kandev, or set "omp CLI path"`)

// ompProviderNames are the usage providers omp itself ships. Extensions can add
// others, whose ids are not published because they can say anything.
var ompProviderNames = map[string]string{
	"alibaba-token-plan": "Alibaba Token Plan",
	"anthropic":          "Claude",
	"charm-hyper":        "Charm Hyper",
	"cline-pass":         "ClinePass",
	"commandcode":        "Command Code",
	"cursor":             "Cursor",
	"devin":              "Devin",
	"fireworks-nexus":    "Fireworks Nexus",
	"github-copilot":     "Copilot",
	"google-ai-ultra":    "Google AI Ultra",
	"kimi-code":          "Kimi Code",
	"kimi-code-global":   "Kimi Code Global",
	"kiro":               "Kiro",
	"litellm":            "LiteLLM",
	"minimax-code":       "MiniMax",
	"muse-code":          "Muse Code",
	"neuralwatt":         "Neuralwatt",
	"ollama":             "Ollama",
	"ollama-cloud":       "Ollama Cloud",
	"openai-codex":       "Codex",
	"opencode-go":        "OpenCode Go",
	"stencil":            "Stencil",
	"synthetic":          "Synthetic",
	"umans":              "Umans",
	"venice":             "Venice",
	"xai-oauth":          "Grok",
	"zai":                "Z.ai",
}

// ompLoginOnly are the providers for which omp reads usage with a login but not
// with an ordinary API key.
var ompLoginOnly = []string{"anthropic", "google-ai-ultra", "muse-code", "openai-codex", "xai-oauth"}

func ompEnabled(cfg map[string]any) bool {
	return cfg[configKeyOmpEnabled] == "on" && !providerDisabled(cfg, providerOmp)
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
		OrgID     string `json:"orgId"`
		// HTTP status when the provider refused the credential.
		UsageAuthRejected int `json:"usageAuthRejected"`
	} `json:"accountsWithoutUsage"`
}

type ompReport struct {
	Provider  string         `json:"provider"`
	FetchedAt float64        `json:"fetchedAt"` // epoch ms
	Limits    []ompLimit     `json:"limits"`
	Metadata  map[string]any `json:"metadata"` // provider-specific
	// Decoded separately, so that a malformed value does not hide the limits.
	ResetCredits json.RawMessage `json:"resetCredits"`
}

type ompLimit struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Scope struct {
		Tier string `json:"tier"`
		// Either of these, even empty, limits one part of the account's quota.
		ModelID     *string `json:"modelId"`
		SharedGroup *string `json:"sharedGroup"`
		Shared      bool    `json:"shared"` // covers the whole account
		AccountID   string  `json:"accountId"`
		ProjectID   string  `json:"projectId"`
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
	Status string   `json:"status"`
	Notes  []string `json:"notes"`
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
	defer func() {
		if math.IsInf(pct, 0) || math.IsNaN(pct) { // JSON cannot encode them
			pct, ok = 0, false
		}
		// 0.57 * 100 is just below 57, which would miss a warning threshold of 57.
		// Rounding must not use up a limit that has something left.
		if exact, _ := strconv.ParseFloat(strconv.FormatFloat(pct, 'g', 12, 64), 64); pct >= 100 || exact < 100 {
			pct = exact
		}
	}()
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

// ompAmountText formats an absolute amount with omp's own precision, so that a
// small balance does not look like none.
func ompAmountText(value float64, unit string) string {
	round := func(decimals float64) string {
		scale := math.Pow(10, decimals)
		return strconv.FormatFloat(math.Round(value*scale)/scale, 'f', -1, 64)
	}
	switch {
	case unit == "usd":
		return fmt.Sprintf("$%.2f", value)
	case unit == "kwh":
		return round(4) + " kWh"
	}
	amount := round(2)
	if size := math.Abs(value); size > 0 && size < 1 {
		amount = round(1 - math.Floor(math.Log10(size))) // two significant digits
	}
	if unit == "" || unit == "unknown" {
		return amount
	}
	return amount + " " + unit
}

func (r ompReport) metadata(key string) string { return trimmedString(r.Metadata[key]) }

// plan is the account's plan, for display behind sign-in only.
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

// ompMaxTime is the end of the year 9999. JSON cannot encode later times, which
// extensions can use to say "never".
const ompMaxTime = 253402300799999

func ompTime(ms float64) time.Time {
	if ms <= 0 || ms > ompMaxTime {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms)).UTC()
}

// --- accounts ------------------------------------------------------------------

// login is who the account belongs to. It never leaves the plugin without sign-in.
func (r ompReport) login() string {
	login := cmp.Or(r.metadata("email"), r.metadata("accountId"), r.metadata("projectId"))
	for i := 0; login == "" && i < len(r.Limits); i++ {
		login = cmp.Or(r.Limits[i].Scope.AccountID, r.Limits[i].Scope.ProjectID)
	}
	return login
}

// mayHideQuota reports a reading that says nothing certain about being out of
// quota. Extensions can put several accounts in one report. omp also combines
// logins of one user, and only for these two providers does it keep apart the
// organizations and members that have their own quotas.
func (r ompReport) mayHideQuota() bool {
	if ompProviderNames[r.Provider] == "" {
		return true
	}
	ids, _ := r.Metadata["credentialIds"].([]any)
	return len(ids) > 1 && (r.metadata("orgId") == "" || r.metadata("email") == "" || r.Provider != "openai-codex" && r.Provider != "anthropic")
}

// windows lists the account's limits. Label never contains omp's own text: an
// extension can replace any provider and name its limits after the account.
func (r ompReport) windows(fetchedAt time.Time) []UtilizationWindow {
	var windows []UtilizationWindow
	labels := map[string]int{}
	var durations []string
	for _, limit := range r.Limits {
		window := limit.toWindow(r, fetchedAt)
		windows = append(windows, window)
		durations = append(durations, limit.Window.Label)
		labels[window.accountLabel]++
	}
	name := ompProviderNames[r.Provider]
	if len(windows) == 0 {
		windows = []UtilizationWindow{{accountLabel: "Usage", UsageUnknown: true, Detail: "No limits reported"}}
		durations = []string{""}
	}
	used := map[string]bool{}
	for i := range windows {
		window := &windows[i]
		// Some providers give every limit the same name, told apart by window.
		if labels[window.accountLabel] > 1 && durations[i] != "" {
			window.accountLabel = strings.TrimPrefix(window.accountLabel+" · "+durations[i], " · ")
		}
		window.privateLabel = window.accountLabel
		if !strings.HasPrefix(window.accountLabel, name) {
			window.privateLabel = name + " " + window.accountLabel
		}
		duration := ""
		if window.WindowSeconds != nil {
			duration = windowLabelFromMinutes(int(*window.WindowSeconds / 60))
		}
		window.Label = name + " " + duration
		if name == "" || duration == "" || window.Scoped || used[window.Label] {
			window.Label = strings.TrimSpace(fmt.Sprintf("%s limit %d", name, i+1))
			if name == "" {
				window.Label = fmt.Sprintf("Limit %d", i+1)
			}
			if duration != "" {
				window.Label += " · " + duration
			}
		}
		used[window.Label] = true
	}
	return windows
}

// ompAccountNames labels the reports as "Claude · login · plan", with the
// organization when a login repeats, and a number when that is not enough.
func ompAccountNames(reports []ompReport) []string {
	key := func(r ompReport) string { return r.Provider + "/" + strings.ToLower(r.login()) }
	seen := map[string]int{}
	for _, r := range reports {
		seen[key(r)]++
	}
	names := make([]string, len(reports))
	for i, r := range reports {
		parts := []string{cmp.Or(ompProviderNames[r.Provider], r.Provider), r.login(), "", r.plan()}
		if seen[key(r)] > 1 {
			parts[2] = cmp.Or(r.metadata("orgName"), r.metadata("orgId"))
			if r.Provider == "openai-codex" { // its orgName is the plan at sign-in
				parts[2] = cmp.Or(r.metadata("orgId"), r.metadata("accountId"))
			}
		}
		names[i] = strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · ")
	}
	same := map[string]int{}
	for _, name := range names {
		same[name]++
	}
	number := map[string]int{}
	for i, name := range names {
		if same[name] > 1 {
			number[name]++
			names[i] = fmt.Sprintf("%s · #%d", name, number[name])
		}
	}
	return names
}

// usage combines every account into the omp card. It is nil when there is
// nothing to show, and an error when no account could be read.
func (d ompOutput) usage(now time.Time) (*ProviderUsage, error) {
	card := &ProviderUsage{Provider: providerOmp, Source: providerOmp}
	var shown []ompReport
	for _, r := range d.Reports {
		fetchedAt := ompTime(r.FetchedAt)
		if fetchedAt.IsZero() || fetchedAt.After(now) {
			fetchedAt = now
		}
		windows := r.windows(fetchedAt)
		shown = append(shown, r)
		card.accountProviders = append(card.accountProviders, r.Provider)
		card.accountResets = append(card.accountResets, ompResetCredits(r.ResetCredits))
		if fetchedAt.After(card.FetchedAt) {
			card.FetchedAt = fetchedAt
		}
		for _, window := range windows {
			window.Account, window.FetchedAt = len(shown), fetchedAt
			window.sourceExtraID = fmt.Sprintf("%d/%s", len(shown), window.Label)
			card.Windows = append(card.Windows, window)
		}
	}
	for _, a := range d.AccountsWithoutUsage {
		// omp also lists an account whose cached report it returned. A refused
		// login can look like a report's account and still be another one.
		if a.UsageAuthRejected == 0 && slices.ContainsFunc(d.Reports, func(r ompReport) bool {
			return r.Provider == a.Provider && r.metadata("orgId") == a.OrgID && cmp.Or(a.Email, a.AccountID) != "" &&
				strings.EqualFold(r.metadata("email"), a.Email) && (a.AccountID == "" || r.metadata("accountId") == a.AccountID)
		}) {
			continue
		}
		card.accountsHidden++
		// A key for one of these is billed by use, with no quota to read.
		if a.Type != "api_key" || a.UsageAuthRejected != 0 || !slices.Contains(ompLoginOnly, a.Provider) {
			card.accountsUnread++
		}
	}
	card.accountNames = ompAccountNames(shown)
	if len(shown) == 0 {
		if card.accountsUnread > 0 {
			return nil, errors.New("omp could not read any of its accounts")
		}
		return nil, nil
	}
	if card.accountsUnread > 0 {
		card.DetailWarning = fmt.Sprintf("omp could not read %d of %d accounts.", card.accountsUnread, card.accountsUnread+len(shown))
	}
	return card, nil
}

// --- limits --------------------------------------------------------------------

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
	// Like omp, let only account-wide limits count when the report has any.
	if l.Scope.ModelID != nil || l.Scope.SharedGroup != nil || !l.Scope.Shared && slices.ContainsFunc(r.Limits, func(other ompLimit) bool {
		return other.Scope.Shared && other.Scope.SharedGroup == nil && other.Scope.ModelID == nil
	}) {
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
			return r.Metadata["spendOnly"] != true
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
	return l.Scope.Tier != ""
}

// ompOverage names the limit that pays for requests once the plan is spent. The
// other providers with such a fallback include it in the plan's own status.
var ompOverage = map[string]string{
	"anthropic": "anthropic:extra",
	"cursor":    "cursor:usd:individual-ondemand",
	"xai-oauth": "xai-oauth:on-demand",
}

// partOnly reports whether requests can still work, or may, once a limit is
// spent, although the limit belongs in the headline percentage.
func (l ompLimit) partOnly(r ompReport, fetchedAt time.Time) bool {
	hasLeft := func(limit ompLimit) bool {
		spent := limit.limitReached(fetchedAt)
		return spent == nil || !*spent
	}
	if r.mayHideQuota() || ompAlternatives(r) && slices.ContainsFunc(r.Limits, hasLeft) {
		return true
	}
	switch r.Provider {
	case "opencode-go":
		// Paid balance can take over, which omp cannot read.
		return l.ID == "monthly"
	case "github-copilot":
		// omp mentions paid requests only in a note.
		return slices.ContainsFunc(l.Notes, func(note string) bool { return strings.HasPrefix(note, "Overage") })
	}
	overage := r.limit(ompOverage[r.Provider])
	return overage != nil && overage.ID != l.ID && hasLeft(*overage)
}

// overageResetAt returns when the spent limit on paid usage renews, or zero. omp
// can then allow requests again although l is still spent. The time can precede
// the reading: omp keeps old limits when it refreshes only part of a report.
func (l ompLimit) overageResetAt(r ompReport) time.Time {
	id := ompOverage[r.Provider]
	if r.Provider == "openai-codex" {
		// Not in ompOverage: omp counts headroom under the cap in the plan's status.
		id = "openai-codex:spend-cap"
	}
	overage := r.limit(id)
	if overage == nil || overage.ID == l.ID {
		return time.Time{}
	}
	// The zero time asks for the verdict even if its period has ended since.
	if spent := overage.limitReached(time.Time{}); spent == nil || !*spent {
		return time.Time{}
	}
	return ompTime(overage.Window.ResetsAt)
}

// ompAlternatives reports whether the provider's limits stand in for each
// other, so that requests work while any of them has something left.
func ompAlternatives(r ompReport) bool { return r.Provider == "neuralwatt" || r.Provider == "venice" }

// limitReached returns omp's verdict, or nil when it gave none.
func (l ompLimit) limitReached(fetchedAt time.Time) *bool {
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
	return &reached
}

// ompResetVerbs covers limits whose resetsAt is not a full reset.
var ompResetVerbs = map[string]string{"expires": "expires", "regen": "partly refills", "tick": "partly refills"}

// ompDurationLabel matches omp's own duration names: "Claude 5 Hour", "7 days".
var ompDurationLabel = regexp.MustCompile(`^(Claude )?\d+ (?i:hour|day)s?$`)

func (l ompLimit) toWindow(r ompReport, fetchedAt time.Time) UtilizationWindow {
	window := UtilizationWindow{
		accountLabel: l.Label,
		ResetAt:      ompTime(l.Window.ResetsAt),
		ResetVerb:    ompResetVerbs[l.Window.ResetLabel],
		Scoped:       l.scoped(r),
		partOnly:     l.partOnly(r, fetchedAt),
		alternative:  ompAlternatives(r),
		limitReached: l.limitReached(fetchedAt),

		overageResetAt: l.overageResetAt(r),
	}
	pct, ok := l.Amount.usedPercent()
	if !ok {
		// A balance has no percentage, but it can be spent. Neither has open-ended use.
		window.UsageUnknown = true
		switch remaining, used := l.Amount.Remaining, l.Amount.Used; {
		case remaining != nil && *remaining < 0:
			window.accountDetail = ompAmountText(-*remaining, l.Amount.Unit) + " debt"
		case remaining != nil:
			window.accountDetail = ompAmountText(*remaining, l.Amount.Unit) + " left"
		case used != nil:
			window.accountDetail = ompAmountText(*used, l.Amount.Unit) + " used"
		case slices.Contains(l.Notes, "Unlimited"):
			window.accountDetail = "Unlimited"
		case l.Amount.Limit != nil && l.Amount.Unit != "percent":
			window.accountDetail = "Limit of " + ompAmountText(*l.Amount.Limit, l.Amount.Unit)
		}
	}
	window.UtilizationPct = pct
	var duration time.Duration
	if ms := l.Window.DurationMs; ms < math.MaxInt64/float64(time.Millisecond) { // else it stands for "forever"
		duration = time.Duration(ms) * time.Millisecond
	}
	if duration > 0 {
		seconds := int64(duration / time.Second)
		window.WindowSeconds = &seconds
		if ok && !window.ResetAt.IsZero() && l.Window.ResetLabel == "" && pct <= 100 {
			window.Pace = linearUsagePace(pct, window.ResetAt.Add(-duration), window.ResetAt, fetchedAt)
		}
	}
	// Their account-wide windows are named by duration, like codexbar's. An
	// extension that replaces the provider can use other names, which stay.
	if (r.Provider == "openai-codex" || r.Provider == "anthropic") && (l.Label == "" || ompDurationLabel.MatchString(l.Label)) {
		if label := windowLabelFromMinutes(int(duration / time.Minute)); label != "" && !window.Scoped {
			window.accountLabel = label
		}
	}
	return window
}

// --- command -------------------------------------------------------------------

func (p *plugin) resolveOmpCommand(cfg map[string]any) resolvedCommand {
	if argv := parseConfiguredCommand(trimmedString(cfg[configKeyOmpCommand])); len(argv) > 0 {
		return resolvedCommand{Argv: argv, Source: sourceSettings}
	}
	path, err := p.lookPath("omp")
	if err != nil {
		return resolvedCommand{Source: sourcePath, Err: errOmpNotFound}
	}
	return resolvedCommand{Argv: []string{path}, Source: sourcePath}
}

// ompError removes the command's own output and its path from an error. Both can
// name an account, and the message is logged and published without
// authentication.
func ompError(err error) error {
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		return errors.New(exitErr.ProcessState.String())
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, exec.ErrNotFound):
		return errors.New(`omp could not be started: file not found. Check "omp CLI path"`)
	case errors.Is(err, fs.ErrPermission):
		return errors.New(`omp could not be started: permission denied. Check "omp CLI path"`)
	default:
		return errors.New("omp could not be run")
	}
}

func runOmpUsage(ctx context.Context, cmd resolvedCommand, run runner) (doc ompOutput, err error) {
	ctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	out, runErr := run(ctx, cmd.Argv[0], append(argvTail(cmd), "usage", "--json")...)
	parseErr := json.Unmarshal(out, &doc)
	// omp always lists both, also when nobody is signed in.
	complete := len(doc.Reports) > 0 || doc.Reports != nil && doc.AccountsWithoutUsage != nil
	switch {
	case parseErr == nil && complete && (runErr == nil || len(doc.Reports) > 0):
		return doc, nil
	case ctx.Err() != nil:
		return doc, fmt.Errorf("omp usage timed out: %w", ctx.Err())
	case runErr != nil:
		return doc, ompError(runErr)
	case parseErr == nil:
		return doc, errors.New("omp usage output has no list of accounts")
	default:
		return doc, fmt.Errorf("parsing omp usage output: %w", parseErr)
	}
}

// ompUsage reads the omp card. Without any account it returns neither a card nor
// an error.
func (p *plugin) ompUsage(ctx context.Context, cfg map[string]any) (*ProviderUsage, error) {
	cmd := p.resolveOmpCommand(cfg)
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	doc, err := runOmpUsage(ctx, cmd, p.run)
	if err != nil {
		return nil, err
	}
	return doc.usage(p.now())
}

// startOmp reads omp in the background so it shares the report deadline with
// codexbar instead of extending it. The returned function waits for the result
// and adds it to the report.
func (p *plugin) startOmp(ctx context.Context, cfg map[string]any) func(*AllProvidersReport) {
	if !ompEnabled(cfg) {
		return func(*AllProvidersReport) {}
	}
	var usage *ProviderUsage
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		usage, err = p.ompUsage(ctx, cfg)
	}()
	return func(report *AllProvidersReport) {
		<-done
		if err != nil {
			log.Printf("omp usage failed: %v", err)
			kind := "provider_unavailable"
			if errors.Is(err, errOmpNotFound) {
				kind = "not_configured"
			}
			report.Unavailable = append(report.Unavailable, ProviderError{Provider: providerOmp, Kind: kind, Message: err.Error()})
		}
		if usage != nil {
			report.Providers = append(report.Providers, *usage)
		}
	}
}

// ompAgentID is the omp agent in Kandev's registry.
const ompAgentID = "omp-acp"

// isOmpSession reports a session run by the omp agent, whichever model it uses.
// Like providerForSession, it goes by the agent before the profile's own name.
func isOmpSession(s pluginsdk.Session) bool {
	if s.RegistryID() == ompAgentID {
		return true
	}
	if registryProviders[s.RegistryID()] != "" {
		return false
	}
	for _, name := range []string{s.AgentDisplayName, s.AgentProfileName} {
		if slices.Contains(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) }), providerOmp) {
			return true
		}
		if providerForSession(pluginsdk.Session{AgentDisplayName: name}) != "" {
			return false
		}
	}
	return false
}
