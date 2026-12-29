package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kdlbs/kandev/pluginsdk"
)

const (
	webhookKeyUpdate    = "update"
	webhookKeyStatus    = "status"
	webhookKeyProviders = "providers"
	webhookKeySession   = "session"
	// webhookKeySessionProvider only names the provider; it never reads usage.
	webhookKeySessionProvider = "session-provider"
	webhookKeyOverview        = "overview"

	// probeTimeout bounds a `--version` check; perProviderTimeout bounds a single
	// provider's usage run; reportTimeout bounds the whole providers report (all
	// providers run concurrently, so it's the slowest single provider, not the
	// sum). Some agent CLIs (notably `claude`) take several seconds to answer.
	probeTimeout       = 20 * time.Second
	perProviderTimeout = 20 * time.Second
	reportTimeout      = 45 * time.Second

	// cacheTTL bounds how often a webhook hit re-runs codexbar. Matches the
	// native feature's 5-minute utilization cache. The cache is process-local,
	// and kandev restarts the plugin whenever the operator saves settings.
	cacheTTL = 5 * time.Minute

	configKeyCommand       = "codexbar_command"
	configKeyProviders     = "codexbar_providers"
	configKeyExtra         = "codexbar_extra_providers"
	configKeyPollMinutes   = "codexbar_poll_minutes"
	configKeyWarnThreshold = "display_threshold_warn"
	configKeyHighThreshold = "display_threshold_high"
	configKeyPillProviders = "display_pill_providers"
	configKeyStatusBarMode = "display_status_bar_mode"
	configKeyFollowSession = "display_follow_session" // "on" (default) or "off"
	configKeyTopBarMode    = "display_top_bar_mode"

	// configKeyMistralVibe opts into reading Mistral with the Vibe CLI's login.
	configKeyMistralVibe = "mistral_vibe_enabled" // "off" (default) or "on"

	configKeyAugmentToken    = "augment_api_token"
	configKeyAugmentEmail    = "augment_email"
	configKeyAugmentResource = "augment_resource"
	configKeyAugmentBudget   = "augment_monthly_budget"

	// pillCurrent / pillAll are tokens in pill_providers standing for the current
	// session's provider and every available provider.
	pillCurrent = "current"
	pillAll     = "all"

	defaultWarnThreshold = 75.0 // % — a window turns amber at or above this
	defaultHighThreshold = 90.0 // % — a window turns red at or above this

	defaultPollMinutes = 5.0 // background snapshot refresh interval
	minPollMinutes     = 1.0 // floor, so a misconfig can't hammer codexbar

	// providersAll is the config sentinel that opts into codexbar's full
	// ~60-provider sweep (slow; most are web-only and error on this host).
	providersAll = "all"

	topBarModeHighest     = "highest"
	topBarModeRings       = "rings"
	topBarModePercentages = "percentages"
	topBarModeBoth        = "both"

	statusBarModeOff        = "off"
	statusBarModePercentage = "percentage"
	statusBarModeMeter      = "meter"
	statusBarModeBoth       = "both"
)

// defaultProviders is the curated set the Settings page queries when the
// operator hasn't set `providers`. These are the agent providers that read
// LOCAL credentials/CLIs, so they resolve quickly and without web cookies —
// unlike codexbar's ~50 web-only providers, which the `all` sweep wastes time
// probing. Devin is added dynamically when its CLI or CodexBar credentials are
// discovered. Each selected provider is queried; unconfigured ones surface as
// unavailable.
var defaultProviders = []string{
	"claude", "codex", "antigravity", "grok", "copilot", "cursor", "opencodego", "amp",
}

// plugin implements pluginsdk.Plugin (via UnimplementedPlugin). Its read
// webhooks are relayed by kandev from
// GET /api/plugins/kandev-provider-usage/webhooks/{status,providers,session,overview}
// over gRPC. POST /webhooks/update upgrades the managed CLI. The plugin's UI
// bundle is the only intended caller.
//
// A background poller (started once the Host is injected) refreshes a single
// snapshot of every provider's utilization every poll_interval minutes. All
// three webhooks serve that snapshot instantly — codexbar only runs on the
// timer or on an explicit ?refresh=1. This keeps the Settings page and chat-bar
// icon snappy even though the codexbar CLI can take several seconds per run.
type plugin struct {
	pluginsdk.UnimplementedPlugin

	// Seams injected for tests; production values set in newPlugin.
	run            runner
	lookPath       func(string) (string, error)
	now            func() time.Time
	dl             *downloader
	httpPost       jsonPoster               // Augment Analytics API calls
	httpGet        jsonGetter               // Mistral billing API calls
	mistralResolve func() mistralCredential // Vibe login resolution (read-only)
	cursor         *cursorClient
	scanProviders  func(map[string]any) []detectedProvider

	// disablePoller keeps the background goroutine from starting in tests, so
	// the snapshot is built synchronously by the webhook path instead.
	disablePoller bool
	pollerOnce    sync.Once

	// pollMu serializes snapshot rebuilds so the ticker and a manual refresh
	// never run codexbar concurrently.
	pollMu           sync.Mutex
	cursorSettingsMu sync.Mutex
	openCodeMu       sync.Mutex

	// mu guards the snapshot pointer, timestamp, and session fallback coordination.
	mu                      sync.Mutex
	snapshot                *AllProvidersReport
	snapshotAt              time.Time
	cursorSelectionRevision uint64
	openCodeRevision        uint64
	openCodeSwitching       bool
	sessionFallbacks        map[string]*sessionFallback
}

type sessionFallback struct {
	snapshot *AllProvidersReport
	done     chan struct{}
	usage    *ProviderUsage
	errMsg   string
	aborted  bool
}

var _ pluginsdk.Plugin = (*plugin)(nil)

func newPlugin() *plugin {
	return &plugin{
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			// A process tree, so a timed-out codexbar never leaves its children
			// (such as the conhost.exe of a pseudo console) behind.
			out, err := runProcessTree(ctx, 2*time.Second, name, args...)
			return out, withStderr(err)
		},
		lookPath: exec.LookPath,
		now:      time.Now,
		dl:       newDownloader(),
		httpPost: realJSONPost,
		httpGet:  realJSONGet,
		mistralResolve: func() mistralCredential {
			return defaultMistralResolver().resolve()
		},
		cursor: newCursorClient(),
		scanProviders: func(cfg map[string]any) []detectedProvider {
			return append(scanLocalProviders(cfg), configuredCodexbarProviders()...)
		},
	}
}

// SetHost stores the Host and starts the background poller on first injection.
// SetHost is called once, from a Serve goroutine after the host broker dials.
func (p *plugin) SetHost(h pluginsdk.Host) {
	p.UnimplementedPlugin.SetHost(h)
	if p.disablePoller {
		return
	}
	p.pollerOnce.Do(func() { go p.pollLoop() })
}

// pollLoop refreshes the snapshot immediately, then every poll_interval minutes,
// for the life of the plugin subprocess (reaped on process exit).
func (p *plugin) pollLoop() {
	ctx := context.Background()
	p.pollOnce(ctx, 0)
	for {
		timer := time.NewTimer(p.pollInterval(ctx))
		<-timer.C
		p.pollOnce(ctx, 0)
	}
}

// pollOnce rebuilds the snapshot, serialized by pollMu. When maxAge > 0 it skips
// the rebuild if another poll already produced a snapshot younger than maxAge
// (collapsing concurrent first-load requests behind one codexbar run).
func (p *plugin) pollOnce(ctx context.Context, maxAge time.Duration) *AllProvidersReport {
	p.pollMu.Lock()
	defer p.pollMu.Unlock()
	if maxAge > 0 {
		if snap, at := p.currentSnapshot(); snap != nil && p.now().Sub(at) < maxAge {
			return snap
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	for {
		p.mu.Lock()
		revision, openCodeRevision := p.cursorSelectionRevision, p.openCodeRevision
		p.mu.Unlock()
		cfg, cfgErr := p.readConfig(runCtx)
		mode, _ := cfg["display_tab_percentage"].(string)
		var before *openCodeAccounts
		if openCodeOAuth(cfg) {
			before = readOpenCodeAccounts(runCtx)
		}
		report := p.collectProviders(runCtx, cfg)
		if before != nil {
			report.openCode = readOpenCodeAccounts(runCtx)
			if before.Error != "" || before.Active == "" || before.Active != report.openCode.Active || report.openCode.Error != "" {
				report.clearOpenCode()
			}
		}
		p.mu.Lock()
		var prior map[string]ProviderUsage
		if p.snapshot != nil {
			prior = make(map[string]ProviderUsage, len(p.snapshot.Providers))
			for _, usage := range p.snapshot.Providers {
				prior[usage.Provider] = usage
			}
		}
		present := make(map[string]bool, len(report.Providers))
		for i := range report.Providers {
			usage := &report.Providers[i]
			present[usage.Provider] = true
			if usage.Provider == "antigravity" {
				usage.AntigravityLastReported = usage.antigravityLastReading(prior[usage.Provider], p.now())
			}
		}
		if _, shown := prior[providerOmp]; shown && cfgErr != nil {
			// Unread settings do not mean that omp was turned off.
			report.Unavailable = append(report.Unavailable, ProviderError{Provider: providerOmp, Kind: "provider_unavailable", Message: "The plugin settings could not be read"})
		}
		// A failed provider probe must not evict a still-useful value from the
		// previous poll. Retain it alongside the failure so agent-tool consumers
		// receive a partial snapshot without triggering new provider I/O.
		if prior != nil {
			// A failed all-provider sweep or CLI probe has no per-provider
			// failures. Expand it over prior values so consumers can keep usable
			// telemetry while seeing that the latest refresh failed.
			var globalFailure *ProviderError
			for i := range report.Unavailable {
				if report.Unavailable[i].Provider == providersAll {
					globalFailure = &report.Unavailable[i]
					break
				}
			}
			if globalFailure == nil && !report.Codexbar.Installed {
				globalFailure = &ProviderError{Kind: "provider_unavailable", Message: "CodexBar probe failed"}
			}
			if globalFailure != nil {
				seen := make(map[string]bool, len(report.Providers)+len(report.Unavailable))
				for id := range present {
					seen[id] = true
				}
				for _, failure := range report.Unavailable {
					seen[failure.Provider] = true
				}
				cfg := p.config(runCtx)
				expanded := false
				for id := range prior {
					// omp does not use CodexBar and reports its own failures.
					if seen[id] || id == providerOmp || providerDisabled(cfg, id) || (id == "cursor" && report.cursorVerificationFailed) {
						continue
					}
					// A removed Augment credential disables its independent API
					// source. A simultaneous CodexBar failure must not revive it.
					if id == "augment" && (trimmedString(cfg[configKeyAugmentToken]) == "" || trimmedString(cfg[configKeyAugmentEmail]) == "") {
						continue
					}
					report.Unavailable = append(report.Unavailable, ProviderError{Provider: id, Kind: globalFailure.Kind, Message: globalFailure.Message})
					expanded = true
				}
				if expanded {
					failures := report.Unavailable[:0]
					for _, failure := range report.Unavailable {
						if failure.Provider != providersAll {
							failures = append(failures, failure)
						}
					}
					report.Unavailable = failures
				}
			}
			for _, unavailable := range report.Unavailable {
				// A switch can leave the old account at its limit.
				if unavailable.Provider == "opencodego" && (useAuthJSON(cfg) || openCodeOAuth(cfg)) {
					continue
				}
				if unavailable.Provider == "cursor" && report.cursorVerificationFailed {
					continue
				}
				if usage, ok := prior[unavailable.Provider]; ok && !present[unavailable.Provider] {
					if usage.Provider == providerOmp {
						// Another account can have signed in since this reading.
						usage.outdated = true
					}
					report.Providers = append(report.Providers, usage)
					present[unavailable.Provider] = true
				}
			}
		}
		cursorChanged := revision != p.cursorSelectionRevision
		accountChanged := openCodeRevision != p.openCodeRevision
		if !cursorChanged && !accountChanged {
			if p.openCodeSwitching {
				report.clearOpenCode()
				report.openCode = nil
			}
			report.TabPercentage = showTabPercentages(mode, len(report.Providers))
			p.snapshot, p.snapshotAt = report, p.now()
			p.mu.Unlock()
			return report
		}
		p.mu.Unlock()
		// A selection changed mid-poll. Rebuild before publishing.
		if runCtx.Err() != nil {
			if accountChanged {
				report.clearOpenCode()
				report.openCode = nil
			}
			if cursorChanged {
				cursorUnavailable(report, errors.New("Cursor team changed. Refresh to load its usage."))
			}
			report.TabPercentage = showTabPercentages(mode, len(report.Providers))
			return report
		}
	}
}

func (p *plugin) currentSnapshot() (*AllProvidersReport, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshot, p.snapshotAt
}

// snapshotForRead returns the snapshot a webhook should serve: a forced rebuild
// on refresh, the current snapshot when one exists, otherwise a synchronous
// first build (bounded to a recent one so concurrent first-loads share it).
func (p *plugin) snapshotForRead(ctx context.Context, refresh bool) *AllProvidersReport {
	if refresh {
		return p.pollOnce(ctx, 0)
	}
	if snap, at := p.currentSnapshot(); snap != nil && !at.IsZero() {
		return snap
	}
	return p.pollOnce(ctx, cacheTTL)
}

func (p *plugin) HandleWebhook(ctx context.Context, req *pluginsdk.WebhookRequest) (*pluginsdk.WebhookResponse, error) {
	query, err := url.ParseQuery(req.Query)
	if err != nil {
		query = url.Values{}
	}
	refresh := query.Get("refresh") == "1"

	switch req.WebhookKey {
	case webhookKeyDiscovery:
		return p.discoveryWebhook(ctx, req.Method), nil
	case webhookOpenCodeAccount:
		return p.switchOpenCode(ctx, req), nil
	case webhookKeyCursorTeams:
		return p.cursorTeamsWebhook(ctx, req.Method), nil
	case webhookKeyCursorTeam:
		return p.cursorTeamWebhook(ctx, req), nil
	case webhookKeyUpdate:
		return p.updateWebhook(ctx, req.Method), nil
	case webhookKeyStatus:
		return jsonResponse(200, p.statusJSON(ctx, refresh)), nil
	case webhookKeyProviders:
		return jsonResponse(200, p.providersJSON(ctx, refresh)), nil
	case webhookKeySessionProvider:
		provider := p.resolveProvider(ctx, query.Get("task_id"), query.Get("active"))
		return jsonResponse(200, marshalOr(map[string]string{"provider": provider}, `{"provider":""}`)), nil
	case webhookKeySession:
		return jsonResponse(200, p.sessionJSON(ctx, query.Get("task_id"), query.Get("active"), refresh)), nil
	case webhookKeyOverview:
		return jsonResponse(200, p.overviewJSON(ctx, query.Get("task_id"), query.Get("active"), refresh)), nil
	default:
		return jsonResponse(404, []byte(`{"error":"unknown webhook"}`)), nil
	}
}

func jsonResponse(status int32, body []byte) *pluginsdk.WebhookResponse {
	return &pluginsdk.WebhookResponse{
		Status:  status,
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    body,
	}
}

// --- command resolution -------------------------------------------------------

// resolveCommand picks the codexbar invocation: the operator-configured command
// wins, then a `codexbar` binary on PATH, then the pinned per-platform binary
// (downloaded + cached on first use). A resolution failure is carried on the
// returned command's Err so callers can degrade to setup guidance.
func (p *plugin) resolveCommand(ctx context.Context) resolvedCommand {
	if argv := parseConfiguredCommand(p.configuredCommand(ctx)); len(argv) > 0 {
		return resolvedCommand{Argv: argv, Source: sourceSettings}
	}
	if path, err := p.lookPath("codexbar"); err == nil {
		return resolvedCommand{Argv: []string{path}, Source: sourcePath}
	}
	bin, err := p.dl.ensure(ctx)
	if err != nil {
		return resolvedCommand{Source: sourceDownload, CacheDir: p.dl.cacheDir, Err: err}
	}
	return resolvedCommand{Argv: []string{bin}, Source: sourceDownload, CacheDir: p.dl.cacheDir}
}

// parseConfiguredCommand splits the operator's command into argv. A lone path is
// taken whole so it may contain spaces — the setting is documented as a path,
// and on Windows the default install lives under a user profile directory that
// often has one. Surrounding quotes are dropped first because that is what
// Explorer's "Copy as path" yields. Anything that isn't a path on disk keeps the
// old whitespace split, so "npx codexbar" still works.
func parseConfiguredCommand(s string) []string {
	s = strings.TrimSpace(s)
	quoted := false
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		quoted = true
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return nil
	}
	// Keep a quoted path as one argv item even when it does not exist yet. This
	// preserves the full path in the probe error, instead of splitting a Windows
	// path with spaces into unrelated arguments.
	if quoted {
		return []string{s}
	}
	if info, err := os.Stat(s); err == nil && info.Mode().IsRegular() {
		return []string{s}
	}
	return strings.Fields(s)
}

// withStderr folds a failed command's stderr into its error, so a probe failure
// reads "exit status 1: dyld: Library not loaded" on the Settings card instead
// of a bare exit code. Only the first stderr line is kept — codexbar's failures
// lead with the cause, and the rest is a stack trace the operator can't act on.
func withStderr(err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err
	}
	detail := firstUsefulLine(string(exitErr.Stderr))
	if detail == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, detail)
}

// firstUsefulLine picks the stderr line that names the cause, skipping the
// structured log lines the Win-CodexBar port writes there. A killed run can emit
// nothing but those, so a timeout would otherwise be reported to the operator as
// a cookie-decryption warning.
//
// A line counts as a log line when its first token parses as an RFC3339
// timestamp. The level word is deliberately not matched: the port honours an
// inherited RUST_LOG, so any level can appear. Upstream codexbar's own stderr is
// untouched by this — swift-log writes a "+0000" offset, which RFC3339 rejects.
// When every line is a log line, the first one is still better than nothing.
//
// Color is stripped first. The runner asks for NO_COLOR, but a build that
// ignores it would otherwise wrap the timestamp in escape sequences — hiding it
// from the check, and putting raw escape bytes on the Settings card.
func firstUsefulLine(s string) string {
	s = stripSGR(s)
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == "" || isLogLine(line) {
			continue
		}
		return firstLine(line)
	}
	return firstLine(s)
}

func isLogLine(line string) bool {
	token, _, ok := strings.Cut(strings.TrimSpace(line), " ")
	if !ok {
		return false
	}
	_, err := time.Parse(time.RFC3339, token)
	return err == nil
}

// sgrPattern matches the "select graphic rendition" escapes a colored log line
// is built from (ESC [ ... m) — the only kind codexbar emits.
var sgrPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripSGR(s string) string { return sgrPattern.ReplaceAllString(s, "") }

// firstLine returns the first non-blank line of s, truncated to a length that
// still fits the Settings card.
func firstLine(s string) string {
	const maxLen = 200
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxLen {
			return line[:maxLen] + "…"
		}
		return line
	}
	return ""
}

// --- status webhook -----------------------------------------------------------

// statusJSON serves the codexbar install status from the current snapshot (the
// poll probes codexbar each cycle). Status is always 200; a failed probe is the
// payload, not an error.
func (p *plugin) statusJSON(ctx context.Context, refresh bool) []byte {
	snap := p.snapshotForRead(ctx, refresh)
	return marshalOr(snap.Codexbar, `{"installed":false,"error":"encoding status"}`)
}

// --- providers webhook (Settings page) ----------------------------------------

// ProviderError is one provider codexbar couldn't read (not signed in, no web
// support on this OS, ...), surfaced so the Settings page can list it as
// unavailable rather than silently dropping it.
type ProviderError struct {
	Provider string `json:"provider"`
	// Kind is a stable adapter classification. The agent tool deliberately never
	// exposes Message, which may contain upstream diagnostics or credentials.
	Kind                  string         `json:"kind,omitempty"`
	Message               string         `json:"message"`
	Code                  string         `json:"code,omitempty"`
	Setup                 *providerSetup `json:"setup,omitempty"`
	AccountUsageAvailable bool           `json:"account_usage_available,omitempty"`
}

// AllProvidersReport is the providers-webhook payload rendered by the Settings
// page: utilization for every provider that has usage, plus the ones codexbar
// couldn't read, plus the codexbar install status for setup guidance.
type AllProvidersReport struct {
	DetectedProviders []detectedProvider `json:"detected_providers"`
	GeneratedAt       string             `json:"generated_at"`
	Codexbar          InstallStatus      `json:"codexbar"`
	WarnThreshold     float64            `json:"warn_threshold"`
	HighThreshold     float64            `json:"high_threshold"`
	// StatusBarMode controls the optional global status contribution. It lives in
	// the warm snapshot so every UI surface applies the same operator choice.
	StatusBarMode string `json:"status_bar_mode"`
	// TopBarMode chooses which limits the top-bar button shows and how.
	TopBarMode string `json:"top_bar_mode"`
	// FollowSession asks the UI to show the focused session's provider.
	FollowSession      bool     `json:"follow_session"`
	StatusBarProviders []string `json:"status_bar_providers,omitempty"`
	TabPercentage      bool     `json:"tab_percentage"`
	// PollMinutes is the background refresh interval, echoed so the UI can show
	// "auto-refreshes every N min".
	PollMinutes float64         `json:"poll_minutes"`
	Providers   []ProviderUsage `json:"providers"`
	Unavailable []ProviderError `json:"unavailable"`
	// A failed saved-team check must not resurrect an unverified Cursor value
	// from an earlier poll. Ordinary provider failures may retain their cache.
	cursorVerificationFailed bool
	// Only exposed by the authenticated providers endpoint.
	openCode *openCodeAccounts
	// balanceAsBar keeps CodexBar's percentage where a balance comes with one.
	balanceAsBar bool
}

func (p *plugin) providersJSON(ctx context.Context, refresh bool) []byte {
	type providerWithBalance struct {
		*ProviderUsage
		CodexCreditsRemaining *float64         `json:"codex_credits_remaining,omitempty"`
		Balance               *providerBalance `json:"balance,omitempty"`
		// These can name the accounts behind the omp card.
		Accounts         []string            `json:"accounts,omitempty"`
		AccountProviders []string            `json:"account_providers,omitempty"`
		Resets           []*ResetCredits     `json:"account_reset_credits,omitempty"`
		Windows          []UtilizationWindow `json:"windows"`
	}
	snapshot := p.snapshotForRead(ctx, refresh)
	providers := make([]providerWithBalance, len(snapshot.Providers))
	for i, usage := range snapshot.Providers {
		windows := usage.Windows
		resets := slices.Clone(usage.accountResets)
		for i, credits := range resets {
			resets[i] = credits.remaining(p.now())
		}
		if usage.Provider == providerOmp {
			windows = slices.Clone(windows)
			for i := range windows {
				w := &windows[i]
				w.AccountLabel, w.Label, w.Detail = w.accountLabel, w.privateLabel, cmp.Or(w.accountDetail, w.Detail)
				reached := w.exhausted(w.FetchedAt, p.now())
				w.LimitReached = &reached
			}
		}
		providers[i] = providerWithBalance{ProviderUsage: &usage, CodexCreditsRemaining: usage.codexCreditBalance, Accounts: usage.accountNames, AccountProviders: usage.accountProviders, Resets: resets, Windows: windows}
		balance := usage.balance
		// Win-CodexBar's Poe window stays at 0% when the balance is empty, so a
		// bar would hide that.
		barFits := balance != nil && len(usage.Windows) > 0 &&
			(balance.Status == balanceAvailable || usage.Windows[0].UtilizationPct >= 100)
		if balance != nil && (!snapshot.balanceAsBar || !barFits) {
			// The amount replaces the window and plan CodexBar carries it in.
			providers[i].Balance = balance
			providers[i].Windows = []UtilizationWindow{}
			if balance.repeatsPlan {
				usage.Plan = ""
			}
		}
	}
	report := struct {
		*AllProvidersReport
		Providers []providerWithBalance `json:"providers"`
		OpenCode  *openCodeAccounts     `json:"opencode_accounts,omitempty"`
	}{AllProvidersReport: snapshot, Providers: providers, OpenCode: snapshot.openCode}
	return marshalOr(report, `{"error":"encoding providers report"}`)
}

// OverviewReport adds the session provider hint for legacy webhook clients.
type OverviewReport struct {
	*AllProvidersReport
	CurrentProvider string `json:"current_provider"`
	// PillProviders is the ordered set of providers the top-bar pill should show
	// (icon + %), resolved from the pill_providers config.
	PillProviders []string `json:"pill_providers"`
}

func (p *plugin) overviewJSON(ctx context.Context, taskID, activeSessionID string, refresh bool) []byte {
	snap := p.snapshotForRead(ctx, refresh)
	current := p.resolveProvider(ctx, taskID, activeSessionID)
	report := OverviewReport{
		AllProvidersReport: snap,
		CurrentProvider:    current,
		PillProviders:      p.pillProviders(ctx, snap, current),
	}
	return marshalOr(report, `{"error":"encoding overview report"}`)
}

// pillProviders resolves which providers the pill shows from the pill_providers
// config: "current" -> the session provider, "all" -> every provider, else an
// explicit id. Empty config defaults to the current session's provider. Only
// providers that actually have usage in the snapshot are kept, order preserved,
// de-duplicated.
func (p *plugin) pillProviders(ctx context.Context, snap *AllProvidersReport, current string) []string {
	available := map[string]bool{}
	var allIDs []string
	for _, pr := range snap.Providers {
		available[pr.Provider] = true
		allIDs = append(allIDs, pr.Provider)
	}

	out := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && available[id] && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}

	tokens := p.configuredList(ctx, configKeyPillProviders)
	if len(tokens) == 0 {
		add(current)
		return out
	}
	for _, tok := range tokens {
		switch tok {
		case pillCurrent:
			add(current)
		case pillAll:
			for _, id := range allIDs {
				add(id)
			}
		default:
			add(tok)
		}
	}
	return out
}

// providerAliases canonicalizes legacy provider spellings onto the codexbar
// provider the plugin polls today. `opencode` (codexbar's browser-cookie-only
// id) was replaced by `opencodego` (the Go CLI's local SQLite), so an allowlist
// or pill config saved before the switch keeps polling the right provider.
var providerAliases = map[string]string{
	"opencode": "opencodego",
}

// configuredList parses a comma-separated, lowercased config string into tokens,
// canonicalizing legacy provider ids through providerAliases.
func (p *plugin) configuredList(ctx context.Context, key string) []string {
	raw, _ := p.config(ctx)[key].(string)
	return parseProviderList(raw)
}

func parseProviderList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		s := strings.ToLower(strings.TrimSpace(part))
		if s == "" {
			continue
		}
		if aliased, ok := providerAliases[s]; ok {
			s = aliased
		}
		out = append(out, s)
	}
	return out
}

func showTabPercentages(mode string, providerCount int) bool {
	return mode == "on" || (mode != "off" && providerCount >= 3)
}

// collectProviders probes codexbar, then queries each provider and partitions
// the result into usable utilization vs unavailable providers. When codexbar
// itself can't run, it still tries providers with an independent integration
// before returning the degraded report and setup guidance.
func (p *plugin) collectProviders(ctx context.Context, cfg map[string]any) *AllProvidersReport {
	// Started first: resolving codexbar can spend the whole deadline on a download.
	addOmp := p.startOmp(ctx, cfg)
	statusProviders, _ := cfg[configKeyPillProviders].(string)
	warn, high := p.configuredThresholds(ctx)
	cmd := p.resolveCommand(ctx)
	report := &AllProvidersReport{
		GeneratedAt:        p.now().UTC().Format(time.RFC3339),
		WarnThreshold:      warn,
		HighThreshold:      high,
		StatusBarMode:      p.configuredStatusBarMode(ctx),
		TopBarMode:         configuredTopBarMode(cfg),
		FollowSession:      cfg[configKeyFollowSession] != "off",
		StatusBarProviders: parseProviderList(statusProviders),
		PollMinutes:        p.pollInterval(ctx).Minutes(),
		Providers:          []ProviderUsage{},
		Unavailable:        []ProviderError{},
		balanceAsBar:       cfg[configKeyBalance] == balanceModeBar,
	}
	defer func() {
		addOmp(report)
		report.DetectedProviders = p.discoverProviders(cfg, report)
		providers := report.Providers[:0]
		for _, provider := range report.Providers {
			if !providerDisabled(cfg, provider.Provider) {
				providers = append(providers, provider)
			}
		}
		report.Providers = providers
		unavailable := report.Unavailable[:0]
		for _, provider := range report.Unavailable {
			if !providerDisabled(cfg, provider.Provider) {
				unavailable = append(unavailable, provider)
			}
		}
		report.Unavailable = unavailable
	}()

	// Probe once up front (a fast `--version`): this cleanly separates "codexbar
	// is broken" (degraded report) from "a provider is unavailable" (listed).
	probeCtx, cancelProbe := context.WithTimeout(ctx, probeTimeout)
	status := probeInstall(probeCtx, cmd, p.run)
	cancelProbe()
	report.Codexbar = status
	if !status.Installed {
		log.Printf("codexbar unavailable at %s stage (degraded report): %s — %s",
			status.Stage, status.Error, status.Hint)
		if err := p.enrichCursor(ctx, report); err != nil {
			cursorUnavailable(report, err)
		}
		p.appendAugment(ctx, report)
		var vibe AllProvidersReport
		p.appendMistral(ctx, &vibe)
		mergeMistral(report, vibe)
		return report
	}

	providers := p.providerList(ctx)
	entries := p.queryProviders(ctx, cmd, providers, report)
	for _, e := range entries {
		if u := e.exhaustedUsage(p.now()); u != nil {
			report.Providers = append(report.Providers, *u)
			continue
		}
		if e.Error != nil {
			report.Unavailable = append(report.Unavailable, ProviderError{Provider: e.Provider, Kind: classifyProviderError(e.Error.Kind, e.Error.Message), Message: e.Error.Message})
			continue
		}
		if u := e.toProviderUsage(p.now()); u != nil {
			applyCopilotAllowance(u, cfg)
			report.Providers = append(report.Providers, *u)
		}
	}
	if providers == nil {
		addMissingExtras(cfg, report)
	}
	p.addCopilotSetup(ctx, cmd, report)
	p.addDevinSetup(report)
	// The independent APIs share the report deadline, not each other's
	// latency. Keep their mutable reports separate until both have completed.
	var augment AllProvidersReport
	var mistral AllProvidersReport
	var extras sync.WaitGroup
	extras.Add(2)
	go func() { defer extras.Done(); p.appendAugment(ctx, &augment) }()
	go func() { defer extras.Done(); p.appendMistral(ctx, &mistral) }()
	_ = p.enrichCursor(ctx, report)
	extras.Wait()
	report.Providers = append(report.Providers, augment.Providers...)
	report.Unavailable = append(report.Unavailable, augment.Unavailable...)
	mergeMistral(report, mistral)
	return report
}

// addMissingExtras gives a reason for every extra provider that a full sweep
// left out, such as a mistyped name: the sweep never asks for it by name.
func addMissingExtras(cfg map[string]any, report *AllProvidersReport) {
	reported := map[string]bool{}
	for _, usage := range report.Providers {
		reported[usage.Provider] = true
	}
	for _, failure := range report.Unavailable {
		reported[failure.Provider] = true
	}
	if reported[providersAll] {
		return // the sweep itself failed
	}
	for _, id := range extraProviders(cfg) {
		if !reported[id] {
			reported[id] = true
			report.Unavailable = append(report.Unavailable, ProviderError{Provider: id, Kind: "provider_unavailable", Message: "CodexBar reported no usage for this provider. Check its name."})
		}
	}
}

// extraProviders lists the extra providers that CodexBar is asked for by name.
func extraProviders(cfg map[string]any) []string {
	raw, _ := cfg[configKeyExtra].(string)
	return slices.DeleteFunc(withoutOwnSources(parseProviderList(raw)), func(id string) bool { return id == providersAll })
}

func (p *plugin) cursorUsage(ctx context.Context, base *ProviderUsage) (*ProviderUsage, error) {
	ctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	cfg, err := p.cursorConfig(ctx)
	if err != nil {
		return nil, &cursorTeamSelectionError{err}
	}
	usage, err := p.cursor.fetch(ctx, cfg, base, p.now())
	if err != nil && cursorTeamConfigured(cfg) {
		return nil, &cursorTeamSelectionError{err}
	}
	return usage, err
}

func (p *plugin) enrichCursor(ctx context.Context, report *AllProvidersReport) error {
	if p.cursor == nil || providerDisabled(p.config(ctx), "cursor") {
		return nil
	}
	for i := range report.Providers {
		if report.Providers[i].Provider != "cursor" {
			continue
		}
		if usage, err := p.cursorUsage(ctx, &report.Providers[i]); err == nil {
			report.Providers[i] = *usage
		} else {
			var selectedTeam *cursorTeamSelectionError
			if errors.As(err, &selectedTeam) {
				cursorUnavailable(report, err)
			} else {
				report.Providers[i].DetailWarning = err.Error()
			}
		}
		return nil
	}
	// A local Cursor session can also provide the report when the CLI's Cursor
	// strategy failed. Respect the operator's provider allowlist.
	providers := p.providerList(ctx)
	pollCursor := providers == nil
	for _, provider := range providers {
		pollCursor = pollCursor || provider == "cursor"
	}
	if !pollCursor {
		return nil
	}
	if usage, err := p.cursorUsage(ctx, nil); err == nil {
		report.Providers = append(report.Providers, *usage)
		unavailable := report.Unavailable[:0]
		for _, item := range report.Unavailable {
			if item.Provider != "cursor" {
				unavailable = append(unavailable, item)
			}
		}
		report.Unavailable = unavailable
	} else {
		var selectedTeam *cursorTeamSelectionError
		if errors.As(err, &selectedTeam) {
			cursorUnavailable(report, err)
			return nil
		}
		return err
	}
	return nil
}

func cursorUnavailable(report *AllProvidersReport, err error) {
	failure := ProviderError{Provider: "cursor", Kind: classifyProviderError("", err.Error()), Message: err.Error()}
	var selected *cursorTeamSelectionError
	if errors.As(err, &selected) {
		report.cursorVerificationFailed = true
		failure.Code = "cursor_team_lookup"
	}
	providers := report.Providers[:0]
	for _, usage := range report.Providers {
		if usage.Provider != "cursor" {
			providers = append(providers, usage)
		} else {
			failure.AccountUsageAvailable = true
		}
	}
	report.Providers = providers
	for i := range report.Unavailable {
		if report.Unavailable[i].Provider == "cursor" {
			report.Unavailable[i] = failure
			return
		}
	}
	report.Unavailable = append(report.Unavailable, failure)
}

// classifyProviderError accepts only a small set of stable adapter kinds and
// known upstream messages. Everything else remains unclassified so the agent
// tool never turns arbitrary provider text into a confident routing state.
func classifyProviderError(kind, message string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "not_configured", "not-configured", "not_installed", "not-installed", "not_signed_in", "not-signed-in", "unauthenticated", "authentication":
		return "not_configured"
	case "provider_unavailable", "provider-unavailable", "unavailable":
		return "provider_unavailable"
	case "unsupported", "not_supported", "not-supported":
		return "unsupported"
	}
	message = strings.ToLower(strings.TrimSpace(message))
	for _, marker := range []string{
		"no cursor session found", "not signed in", "not logged in",
		"provider not installed", "auth.json not found", "missing credentials",
		"session cookie is missing",
	} {
		if strings.Contains(message, marker) {
			return "not_configured"
		}
	}
	for _, marker := range []string{"provider unavailable", "service unavailable", "temporarily unavailable", "network unavailable"} {
		if strings.Contains(message, marker) {
			return "provider_unavailable"
		}
	}
	return ""
}

// appendAugment adds Augment usage to the report when an Augment Analytics token
// + email are configured. Augment is fetched over its own API (codexbar can't
// read it on non-macOS hosts), so it lives outside the codexbar provider set.
func (p *plugin) appendAugment(ctx context.Context, report *AllProvidersReport) {
	cfg := p.config(ctx)
	if providerDisabled(cfg, "augment") {
		return
	}
	token := trimmedString(cfg[configKeyAugmentToken])
	email := trimmedString(cfg[configKeyAugmentEmail])
	if token == "" || email == "" {
		return
	}
	resource := augmentResource(cfg[configKeyAugmentResource])
	client := &augmentClient{
		base:          augmentAPIBase,
		token:         token,
		email:         email,
		resource:      resource,
		budget:        positiveFloatOr(cfg[configKeyAugmentBudget], 0),
		defaultBudget: augmentDefaultBudget(resource),
		post:          p.httpPost,
		now:           p.now,
	}
	cctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	usage, err := client.fetchUsage(cctx)
	if err != nil {
		log.Printf("augment usage fetch failed: %v", err)
		report.Unavailable = append(report.Unavailable, ProviderError{Provider: "augment", Kind: "provider_unavailable", Message: err.Error()})
		return
	}
	report.Providers = append(report.Providers, *usage)
}

// appendMistral reads Mistral with the Vibe CLI's login, only when the operator
// turned that on. Like Augment, it calls the billing API itself. Failures never
// block other providers and never produce a measured zero.
func (p *plugin) appendMistral(ctx context.Context, report *AllProvidersReport) {
	if !mistralVibeEnabled(p.config(ctx)) {
		return
	}
	cred := p.mistralResolve()
	if cred.state != mistralCredReady {
		kind := "not_configured"
		message := "no Vibe login found; sign in with `vibe login`"
		switch cred.state {
		case mistralCredReauth:
			message = "Vibe login expired; re-login required (`vibe login`)"
		case mistralCredUnavailable:
			kind = "provider_unavailable"
			message = "Vibe credential store unavailable on this host"
		}
		report.Unavailable = append(report.Unavailable, ProviderError{Provider: "mistral", Kind: kind, Message: message})
		return
	}
	client := &mistralClient{
		base: mistralAPIBase,
		cred: cred,
		get:  p.httpGet,
		now:  p.now,
	}
	cctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	usage, err := client.fetchUsage(cctx)
	if err != nil {
		kind := "provider_unavailable"
		message := err.Error()
		var merr *mistralError
		if errors.As(err, &merr) && merr.state == mistralCredReauth {
			kind = "not_configured"
			message = "Vibe login expired or rejected; re-login required (`vibe login`)"
		}
		log.Printf("mistral usage fetch failed: %v", err)
		report.Unavailable = append(report.Unavailable, ProviderError{Provider: "mistral", Kind: kind, Message: message})
		return
	}
	report.Providers = append(report.Providers, *usage)
}

// codexbarReadsMistral reports whether CodexBar is asked for Mistral, either by
// the operator's list or by the extra providers added to it.
func (p *plugin) codexbarReadsMistral(ctx context.Context) bool {
	names := slices.Concat(p.configuredProviders(ctx), p.configuredList(ctx, configKeyExtra))
	return !providerDisabled(p.config(ctx), "mistral") &&
		slices.ContainsFunc(names, func(id string) bool { return id == "mistral" || id == providersAll })
}

func mistralVibeEnabled(cfg map[string]any) bool {
	return cfg[configKeyMistralVibe] == "on" && !providerDisabled(cfg, "mistral")
}

// mergeMistral keeps one Mistral entry when CodexBar reads it too. The Vibe
// reading wins. Without one, CodexBar's reading stays, and failing that the
// Vibe failure explains why there is none.
func mergeMistral(report *AllProvidersReport, vibe AllProvidersReport) {
	if len(vibe.Providers) == 0 && len(vibe.Unavailable) == 0 {
		return
	}
	isUsage := func(u ProviderUsage) bool { return u.Provider == "mistral" }
	isFailure := func(e ProviderError) bool { return e.Provider == "mistral" }
	report.Unavailable = slices.DeleteFunc(report.Unavailable, isFailure)
	if len(vibe.Providers) == 0 && slices.ContainsFunc(report.Providers, isUsage) {
		return
	}
	report.Providers = append(slices.DeleteFunc(report.Providers, isUsage), vibe.Providers...)
	report.Unavailable = append(report.Unavailable, vibe.Unavailable...)
}

// augmentDefaultBudget is the assumed monthly cap when none is configured. Only
// credits get one (2.5M); a USD default would be meaningless, so it stays 0
// (raw amount, no bar) until the operator sets augment_monthly_budget.
func augmentDefaultBudget(resource string) float64 {
	if resource == augmentResourceUSD {
		return 0
	}
	return defaultAugmentCreditsBudget
}

// augmentResource normalizes the configured resource to "credits" (default) or
// "usd" — any value mentioning USD selects the dollar metric.
func augmentResource(v any) string {
	if s, ok := v.(string); ok && strings.Contains(strings.ToLower(s), "usd") {
		return augmentResourceUSD
	}
	return augmentResourceCredits
}

func trimmedString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// providerList resolves which providers the Settings page queries: the operator
// allowlist, else the curated default set, plus the operator's extra providers.
// The special value "all" opts into codexbar's full (slow) sweep, signalled by a
// nil return. The sweep already covers any extra provider.
func (p *plugin) providerList(ctx context.Context) []string {
	configured := p.configuredProviders(ctx)
	extra := p.configuredList(ctx, configKeyExtra)
	if len(configured) == 1 && configured[0] == providersAll ||
		len(extra) > 0 && slices.Contains(slices.Concat(configured, extra), providersAll) {
		return nil
	}
	if len(configured) == 0 {
		configured = append([]string(nil), defaultProviders...)
		// Devin is opt-in to automatic polling because its connection can be
		// available through CodexBar's browser import or manual settings rather
		// than one of the curated local agent CLIs.
		if p.scanProviders != nil {
			for _, provider := range p.scanProviders(p.config(ctx)) {
				if provider.Provider == "devin" {
					configured = append(configured, "devin")
					break
				}
			}
		}
	}
	for _, id := range extra {
		if !slices.Contains(configured, id) {
			configured = append(configured, id)
		}
	}
	// Augment is fetched via its own Analytics API (appendAugment), not codexbar.
	cfg := p.config(ctx)
	providers := []string{}
	for _, id := range withoutOwnSources(configured) {
		if !providerDisabled(cfg, id) {
			providers = append(providers, id)
		}
	}
	return providers
}

// withoutOwnSources drops the providers that codexbar does not read from a
// codexbar provider list: augment/auggie and omp.
func withoutOwnSources(providers []string) []string {
	out := providers[:0:0]
	for _, p := range providers {
		if p != "augment" && p != "auggie" && p != providerOmp {
			out = append(out, p)
		}
	}
	return out
}

// queryProviders fetches usage for each provider CONCURRENTLY (each in its own
// bounded context), so the report's wall-clock is the slowest single provider
// rather than their sum. A nil list means the codexbar `all` sweep (one call).
// Providers whose run fails outright are recorded as unavailable.
func (p *plugin) queryProviders(ctx context.Context, cmd resolvedCommand, providers []string, report *AllProvidersReport) []cbEntry {
	if providers == nil {
		entries, err := runUsage(ctx, cmd, p.run, providersAll)
		if err != nil {
			report.Unavailable = append(report.Unavailable, ProviderError{Provider: providersAll, Kind: hardProviderFailureKind(err), Message: err.Error()})
		}
		cfg := p.config(ctx)
		if !useAuthJSON(cfg) && !openCodeOAuth(cfg) {
			return entries
		}
		// Replace the sweep's automatic selection with a scoped API read.
		filtered := entries[:0]
		for _, e := range entries {
			if e.Provider != "opencodego" {
				filtered = append(filtered, e)
			}
		}
		if providerDisabled(cfg, "opencodego") {
			return filtered
		}
		extra := p.queryProviders(ctx, cmd, []string{"opencodego"}, report)
		return append(filtered, extra...)
	}

	type result struct {
		entries []cbEntry
		perr    *ProviderError
	}
	results := make([]result, len(providers))
	extra := p.configuredList(ctx, configKeyExtra)
	var wg sync.WaitGroup
	for i, prov := range providers {
		wg.Add(1)
		go func(i int, prov string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, perProviderTimeout)
			defer cancel()
			es, err := p.queryProvider(cctx, cmd, prov)
			if err != nil {
				results[i] = result{perr: &ProviderError{
					Provider: prov,
					Kind:     hardProviderFailureKind(err),
					Message:  providerErrMessage(err, cctx, ctx),
				}}
				return
			}
			// CodexBar reports a name it does not know under its own id, "cli".
			// Show the reason where the operator entered the name.
			if slices.Contains(extra, prov) {
				for j := range es {
					if es[j].Provider == "cli" && es[j].Error != nil {
						es[j].Provider = prov
					}
				}
			}
			results[i] = result{entries: es}
		}(i, prov)
	}
	wg.Wait()

	var entries []cbEntry
	for _, r := range results {
		if r.perr != nil {
			report.Unavailable = append(report.Unavailable, *r.perr)
			continue
		}
		entries = append(entries, r.entries...)
	}
	return entries
}

// hardProviderFailureKind preserves the established unavailable fallback for a
// command failure, while recognizing the stable authentication/setup failures
// that codexbar can only emit on stderr or as non-JSON output.
func hardProviderFailureKind(err error) string {
	if kind := classifyProviderError("", err.Error()); kind != "" {
		return kind
	}
	return "provider_unavailable"
}

// providerErrMessage names what actually went wrong for one provider. A killed
// process reports its exit status rather than the deadline, so a per-provider
// timeout would otherwise reach the operator as "exit status 1" next to whatever
// the CLI last wrote to stderr. Only this provider's own deadline counts: when
// the whole report was cancelled, the run's error is the more useful one.
func providerErrMessage(err error, runCtx, parent context.Context) string {
	if runCtx.Err() != nil && parent.Err() == nil {
		return fmt.Sprintf("codexbar timed out after %s", perProviderTimeout)
	}
	return err.Error()
}

// --- session webhook (chat-bar icon) ------------------------------------------

// SessionUsageReport is the session-webhook payload rendered by the chat-bar
// icon: utilization for the provider that backs the active session.
type SessionUsageReport struct {
	GeneratedAt     string         `json:"generated_at"`
	Codexbar        InstallStatus  `json:"codexbar"`
	KandevSessionID string         `json:"kandev_session_id"`
	Provider        string         `json:"provider"` // resolved codexbar provider, "" if unknown
	WarnThreshold   float64        `json:"warn_threshold"`
	HighThreshold   float64        `json:"high_threshold"`
	Usage           *ProviderUsage `json:"usage"`
	Error           string         `json:"error,omitempty"`
}

const sessionEncodeErr = `{"error":"encoding session report"}`

func (p *plugin) sessionJSON(ctx context.Context, taskID, activeSessionID string, refresh bool) []byte {
	warn, high := p.configuredThresholds(ctx)
	report := SessionUsageReport{
		GeneratedAt:     p.now().UTC().Format(time.RFC3339),
		KandevSessionID: activeSessionID,
		WarnThreshold:   warn,
		HighThreshold:   high,
	}
	report.Provider = p.resolveProvider(ctx, taskID, activeSessionID)

	// The chat-bar icon reads from the same polled snapshot as the Settings
	// page — no per-hover codexbar run.
	snap := p.snapshotForRead(ctx, refresh)
	report.Codexbar = snap.Codexbar
	if providerDisabled(p.config(ctx), report.Provider) {
		report.Error = "Usage is disabled for this provider in plugin settings."
		return marshalOr(report, sessionEncodeErr)
	}
	if report.Provider == "" {
		// Unknown provider — the popover distinguishes "no known agent" from
		// "codexbar missing" via the codexbar status.
		return marshalOr(report, sessionEncodeErr)
	}
	if usage, errMsg, found := sessionFromSnapshot(snap, report.Provider); found {
		report.Usage, report.Error = usage, errMsg
		return marshalOr(report, sessionEncodeErr)
	}

	// Provider outside the polled set (e.g. a narrowed `providers` allowlist):
	// fetch it once and cache it until the next poll or explicit refresh.
	// Every poll already asks omp, which can have nothing to show.
	if !snap.Codexbar.Installed || report.Provider == providerOmp {
		return marshalOr(report, sessionEncodeErr)
	}
	report.Usage, report.Error = p.sessionUsageOnDemand(ctx, snap, report.Provider)
	return marshalOr(report, sessionEncodeErr)
}

// sessionUsageOnDemand shares a provider query independently of the poller.
// Fallbacks belong to one background snapshot and never alter its telemetry.
func (p *plugin) sessionUsageOnDemand(ctx context.Context, snap *AllProvidersReport, provider string) (*ProviderUsage, string) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err.Error()
		}
		p.mu.Lock()
		if current := p.snapshot; current != nil {
			snap = current
		}
		if usage, errMsg, found := sessionFromSnapshot(snap, provider); found {
			p.mu.Unlock()
			return usage, errMsg
		}
		if entry := p.sessionFallbacks[provider]; entry != nil && entry.snapshot == snap {
			p.mu.Unlock()
			select {
			case <-entry.done:
				if entry.aborted {
					continue
				}
				return entry.usage, entry.errMsg
			case <-ctx.Done():
				return nil, ctx.Err().Error()
			}
		}
		entry := &sessionFallback{snapshot: snap, done: make(chan struct{})}
		if p.sessionFallbacks == nil {
			p.sessionFallbacks = make(map[string]*sessionFallback)
		}
		p.sessionFallbacks[provider] = entry
		p.mu.Unlock()
		usage, errMsg := p.fetchSessionUsage(ctx, provider)
		p.mu.Lock()
		entry.usage, entry.errMsg = usage, errMsg
		entry.aborted = ctx.Err() != nil
		if entry.aborted && p.sessionFallbacks[provider] == entry {
			delete(p.sessionFallbacks, provider)
		}
		close(entry.done)
		p.mu.Unlock()
		return usage, errMsg
	}
}

func (p *plugin) fetchSessionUsage(ctx context.Context, provider string) (*ProviderUsage, string) {
	runCtx, cancel := context.WithTimeout(ctx, perProviderTimeout)
	defer cancel()
	entries, err := p.queryProvider(runCtx, p.resolveCommand(runCtx), provider)
	if err != nil {
		log.Printf("codexbar session run failed (degrading): %v", err)
		return nil, providerErrMessage(err, runCtx, ctx)
	}
	usage, errMsg := pickProviderUsage(entries, provider, p.now())
	applyCopilotAllowance(usage, p.config(ctx))
	if provider == "cursor" && p.cursor != nil {
		if enriched, err := p.cursorUsage(runCtx, usage); err == nil {
			usage, errMsg = enriched, ""
		} else {
			var selectedTeam *cursorTeamSelectionError
			if errors.As(err, &selectedTeam) {
				usage, errMsg = nil, err.Error()
			} else if usage != nil {
				usage.DetailWarning = err.Error()
			}
		}
	}
	return usage, errMsg
}

// sessionFromSnapshot returns the snapshot's usage or error for a provider, and
// whether the snapshot covered it at all.
func sessionFromSnapshot(snap *AllProvidersReport, provider string) (*ProviderUsage, string, bool) {
	for i := range snap.Providers {
		if snap.Providers[i].Provider == provider {
			u := snap.Providers[i]
			return &u, "", true
		}
	}
	for _, e := range snap.Unavailable {
		if e.Provider == provider {
			return nil, e.Message, true
		}
	}
	return nil, "", false
}

// pickProviderUsage selects the entry for provider from a codexbar result,
// returning its usage or the provider's error message.
func pickProviderUsage(entries []cbEntry, provider string, now time.Time) (*ProviderUsage, string) {
	for _, e := range entries {
		if e.Provider != "" && e.Provider != provider {
			continue
		}
		if e.Error != nil {
			return nil, e.Error.Message
		}
		return e.toProviderUsage(now), ""
	}
	return nil, ""
}

// resolveProvider maps the active kandev session to a codexbar provider id via
// the Host data API (capability api_read: ["sessions"]). Best-effort: "" when
// the Host is unavailable or the session/agent doesn't match a known provider.
func (p *plugin) resolveProvider(ctx context.Context, taskID, activeSessionID string) string {
	host := p.Host()
	if host == nil || activeSessionID == "" {
		return ""
	}
	filter := pluginsdk.SessionFilter{}
	if taskID != "" {
		filter.TaskIDs = []string{taskID}
	}
	sessions, _, err := host.Sessions().List(ctx, filter, pluginsdk.Page{Limit: 200})
	if err != nil {
		log.Printf("resolving session provider: %v", err)
		return ""
	}
	for _, s := range sessions {
		if s.ID == activeSessionID {
			cfg := p.config(ctx)
			if ompEnabled(cfg) && isOmpSession(s) {
				return providerOmp
			}
			provider := providerForSession(s)
			// A Mistral session resolves only when Mistral is read anyway, so it
			// never starts a CodexBar query nobody asked for.
			if provider == "mistral" && !mistralVibeEnabled(cfg) && !p.codexbarReadsMistral(ctx) {
				return ""
			}
			return provider
		}
	}
	return ""
}

// --- config -------------------------------------------------------------------

func (p *plugin) config(ctx context.Context) map[string]any {
	cfg, _ := p.readConfig(ctx)
	return cfg
}

// readConfig returns an empty config along with any error.
func (p *plugin) readConfig(ctx context.Context) (map[string]any, error) {
	host := p.Host()
	if host == nil {
		return map[string]any{}, nil
	}
	cfg, err := host.GetConfig(ctx)
	if err != nil {
		log.Printf("reading plugin config: %v", err)
		return map[string]any{}, err
	}
	return cfg, nil
}

func (p *plugin) configuredCommand(ctx context.Context) string {
	command, _ := p.config(ctx)[configKeyCommand].(string)
	return strings.TrimSpace(command)
}

// configuredProviders parses the comma-separated provider allowlist. Empty means
// "use the curated default set".
func (p *plugin) configuredProviders(ctx context.Context) []string {
	return p.configuredList(ctx, configKeyProviders)
}

// pollInterval reads the background refresh interval from config (minutes),
// clamped to a sane floor.
func (p *plugin) pollInterval(ctx context.Context) time.Duration {
	m := positiveFloatOr(p.config(ctx)[configKeyPollMinutes], defaultPollMinutes)
	if m < minPollMinutes {
		m = minPollMinutes
	}
	return time.Duration(m * float64(time.Minute))
}

// configuredThresholds reads the amber/red utilization cutoffs from operator
// config, falling back to sane defaults. A configured value only wins when
// positive, and high is clamped to at least warn.
func (p *plugin) configuredThresholds(ctx context.Context) (warn, high float64) {
	cfg := p.config(ctx)
	warn = positiveFloatOr(cfg[configKeyWarnThreshold], defaultWarnThreshold)
	high = positiveFloatOr(cfg[configKeyHighThreshold], defaultHighThreshold)
	if high < warn {
		high = warn
	}
	return warn, high
}

// configuredTopBarMode keeps the single highest percentage unless the operator
// chose to see several limits.
func configuredTopBarMode(cfg map[string]any) string {
	mode, _ := cfg[configKeyTopBarMode].(string)
	switch mode = strings.ToLower(strings.TrimSpace(mode)); mode {
	case topBarModeRings, topBarModePercentages, topBarModeBoth:
		return mode
	default:
		return topBarModeHighest
	}
}

// configuredStatusBarMode defaults global chrome off. The session top-bar
// contribution remains available independently of this setting.
func (p *plugin) configuredStatusBarMode(ctx context.Context) string {
	mode, _ := p.config(ctx)[configKeyStatusBarMode].(string)
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case statusBarModePercentage:
		return statusBarModePercentage
	case statusBarModeMeter:
		return statusBarModeMeter
	case statusBarModeBoth:
		return statusBarModeBoth
	default:
		return statusBarModeOff
	}
}

// positiveFloatOr coerces a JSON config value (numbers arrive as float64) to a
// positive float, or returns the fallback.
func positiveFloatOr(v any, fallback float64) float64 {
	if f, ok := v.(float64); ok && f > 0 {
		return f
	}
	return fallback
}

// --- helpers ------------------------------------------------------------------

func marshalOr(v any, fallback string) []byte {
	body, err := json.Marshal(v)
	if err != nil {
		return []byte(fallback)
	}
	return body
}
