package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Mistral Vibe Code subscription utilization, read with the existing Vibe
// login. The resolver follows Vibe's own credential precedence read-only:
// process env, then the keyring (current then legacy service), then
// $VIBE_HOME/.env, then unexpired OIDC tokens. Nothing is written, rotated,
// or refreshed, and the credential value never appears in errors, logs, or
// retained data — only its source kind and usability state are reported.
//
// Billing endpoints (GET, Bearer token, bounded timeout, no redirects):
//   - /v1/billing/subscription → plan name
//   - /v1/billing/budget       → vibe_budget (primary Vibe Code window) and
//     api_budget (separate scoped API window)

const mistralAPIBase = "https://api.mistral.ai"

const (
	mistralKeyringService       = "ai.mistral.vibe"
	mistralKeyringLegacyService = "vibe"
	mistralKeyringAccount       = "MISTRAL_API_KEY"
	mistralOIDCService          = "ai.mistral.vibe.oidc"
	mistralOIDCAccount          = "cli-oidc:v1:tokens"
	mistralEnvKey               = "MISTRAL_API_KEY"
)

// mistralCredKind identifies where a credential came from. It is safe to
// report; the credential value itself is never reported.
type mistralCredKind string

const (
	mistralCredEnv     mistralCredKind = "env"
	mistralCredKeyring mistralCredKind = "keyring"
	mistralCredDotEnv  mistralCredKind = "dotenv"
	mistralCredOIDC    mistralCredKind = "oidc"
)

// mistralCredState is the usability state projected to the UI.
type mistralCredState string

const (
	mistralCredReady       mistralCredState = "ready"
	mistralCredSetup       mistralCredState = "setup_required"
	mistralCredReauth      mistralCredState = "reauth_required"
	mistralCredUnavailable mistralCredState = "unavailable"
)

var (
	errMistralKeyringNotFound      = errors.New("mistral: keyring entry not found")
	errMistralKeyringUnconsultable = errors.New("mistral: keyring store unconsultable")
	errMistralKeyringUnsupported   = errors.New("mistral: keyring unsupported on this platform")
)

// mistralCredential is the resolved login. token and headers are transient:
// they exist only to authorize the billing call and must never be logged,
// persisted, or included in error strings.
type mistralCredential struct {
	kind    mistralCredKind
	state   mistralCredState
	token   string
	headers map[string]string
	// vibeDetected reports whether a Vibe presence is visible on this host
	// (VIBE_HOME set or the Vibe home directory present). Unavailable states
	// surface only to operators who opted in or actually use Vibe.
	vibeDetected bool
}

// mistralResolver resolves the existing Vibe login read-only. Every source is
// a seam so tests can script them without touching the real environment.
type mistralResolver struct {
	getenv    func(string) string
	keyring   func(service, account string) (string, error)
	readFile  func(path string) ([]byte, error)
	homeDir   func() (string, error)
	dirExists func(path string) bool
	now       func() time.Time
}

// resolve walks Vibe's precedence and returns the first usable credential.
// A keyring failure other than not-found is remembered: when nothing else
// yields a credential, an unconsultable store means "unavailable" rather than
// a silent "setup required".
func (r *mistralResolver) resolve() mistralCredential {
	if v := strings.TrimSpace(r.getenv(mistralEnvKey)); v != "" {
		return mistralCredential{kind: mistralCredEnv, state: mistralCredReady, token: v}
	}

	keyringErr := error(nil)
	for _, service := range []string{mistralKeyringService, mistralKeyringLegacyService} {
		v, err := r.keyring(service, mistralKeyringAccount)
		if err == nil && strings.TrimSpace(v) != "" {
			return mistralCredential{kind: mistralCredKeyring, state: mistralCredReady, token: strings.TrimSpace(v)}
		}
		if err != nil && !errors.Is(err, errMistralKeyringNotFound) {
			keyringErr = err
		}
	}

	if cred, ok := r.resolveDotEnv(); ok {
		return cred
	}

	if cred := r.resolveOIDC(); cred.state == mistralCredReady || cred.state == mistralCredReauth {
		return cred
	}

	if keyringErr != nil {
		return mistralCredential{state: mistralCredUnavailable, vibeDetected: r.vibeDetected()}
	}
	return mistralCredential{state: mistralCredSetup, vibeDetected: r.vibeDetected()}
}

// vibeDetected reports whether a Vibe presence is visible on this host:
// VIBE_HOME set in the environment or the Vibe home directory present. A
// keyring failure says nothing about users who never had Vibe, so callers use
// this to keep unavailable states silent for them.
func (r *mistralResolver) vibeDetected() bool {
	if strings.TrimSpace(r.getenv("VIBE_HOME")) != "" {
		return true
	}
	home, err := r.homeDir()
	if err != nil || r.dirExists == nil {
		return false
	}
	return r.dirExists(home + "/.vibe")
}

// resolveDotEnv reads MISTRAL_API_KEY from $VIBE_HOME/.env (default
// ~/.vibe/.env). VIBE_HOME itself comes from the process environment.
func (r *mistralResolver) resolveDotEnv() (mistralCredential, bool) {
	dir := strings.TrimSpace(r.getenv("VIBE_HOME"))
	if dir == "" {
		home, err := r.homeDir()
		if err != nil {
			return mistralCredential{}, false
		}
		dir = home + "/.vibe"
	}
	raw, err := r.readFile(dir + "/.env")
	if err != nil {
		return mistralCredential{}, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != mistralEnvKey {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" {
			return mistralCredential{}, false
		}
		return mistralCredential{kind: mistralCredDotEnv, state: mistralCredReady, token: v}, true
	}
	return mistralCredential{}, false
}

// mistralOIDCEntry is the cli-oidc:v1:tokens keyring payload. The exact shape
// is owned by the core login contract; the resolver reads it defensively:
// unparseable JSON or a missing token means no entry, while an unparseable
// expiry means the login must be re-established.
type mistralOIDCEntry struct {
	AccessToken string            `json:"access_token"`
	ExpiresAt   string            `json:"expires_at"`
	Headers     map[string]string `json:"headers"`
}

// resolveOIDC returns the OIDC credential when unexpired, a reauth state when
// expired or when the expiry cannot be parsed, and a setup state when no
// usable entry exists.
func (r *mistralResolver) resolveOIDC() mistralCredential {
	raw, err := r.keyring(mistralOIDCService, mistralOIDCAccount)
	if err != nil || strings.TrimSpace(raw) == "" {
		return mistralCredential{state: mistralCredSetup}
	}
	var entry mistralOIDCEntry
	if err := json.Unmarshal([]byte(raw), &entry); err != nil || entry.AccessToken == "" {
		return mistralCredential{state: mistralCredSetup}
	}
	expires, err := time.Parse(time.RFC3339, entry.ExpiresAt)
	if err != nil {
		// The entry exists with a token but its validity cannot be proven:
		// the login needs to be re-established, not set up from scratch.
		return mistralCredential{kind: mistralCredOIDC, state: mistralCredReauth}
	}
	if !expires.After(r.now()) {
		return mistralCredential{kind: mistralCredOIDC, state: mistralCredReauth}
	}
	return mistralCredential{
		kind:    mistralCredOIDC,
		state:   mistralCredReady,
		token:   entry.AccessToken,
		headers: entry.Headers,
	}
}

// --- billing adapter ------------------------------------------------------------

// jsonGetter GETs url with a bearer token and extra headers, returning status
// and body. exec-free seam: real HTTP in production (realJSONGet), scripted in
// tests.
type jsonGetter func(ctx context.Context, url, token string, headers map[string]string) (int, []byte, error)

// mistralError is a typed failure state. msg never contains credential
// material; status is the HTTP status when one was received.
type mistralError struct {
	state  mistralCredState
	status int
	msg    string
}

func (e *mistralError) Error() string { return "mistral: " + e.msg }

type mistralClient struct {
	base string
	cred mistralCredential
	get  jsonGetter
	now  func() time.Time
}

// Wire types for the billing API. Field names follow the billing contract;
// unknown fields are ignored so additive API changes keep parsing.
type mistralSubscriptionResp struct {
	PlanName string `json:"plan_name"`
}

type mistralBudgetResp struct {
	VibeBudget *mistralBudgetBlock `json:"vibe_budget"`
	APIBudget  *mistralBudgetBlock `json:"api_budget"`
}

type mistralBudgetBlock struct {
	UsagePercentage float64 `json:"usage_percentage"`
	InitialBudget   float64 `json:"initial_budget"`
	Currency        string  `json:"currency"`
	ResetAt         string  `json:"reset_at"`
	PaygEnabled     bool    `json:"payg_enabled"`
	Windows         []struct {
		Used   float64 `json:"used"`
		Amount float64 `json:"amount"`
	} `json:"windows"`
}

// fetchUsage returns the subscription reading, or a typed error. Every
// failure path returns nil usage: a failed read is never a measured zero.
func (c *mistralClient) fetchUsage(ctx context.Context) (*ProviderUsage, error) {
	if c.cred.state != mistralCredReady || c.cred.token == "" {
		state := c.cred.state
		if state == "" {
			state = mistralCredSetup
		}
		return nil, &mistralError{state: state, msg: "no usable Vibe login (" + string(state) + ")"}
	}

	var sub mistralSubscriptionResp
	if err := c.call(ctx, "/v1/billing/subscription", &sub); err != nil {
		return nil, err
	}
	var budget mistralBudgetResp
	if err := c.call(ctx, "/v1/billing/budget", &budget); err != nil {
		return nil, err
	}
	if budget.VibeBudget == nil {
		return nil, &mistralError{state: mistralCredUnavailable, msg: "budget response missing vibe_budget"}
	}

	pu := &ProviderUsage{
		Provider:  "mistral",
		Source:    "billing",
		Plan:      sub.PlanName,
		FetchedAt: c.now().UTC(),
	}
	pu.Windows = append(pu.Windows, mistralWindow("Vibe Code", false, budget.VibeBudget))
	if budget.APIBudget != nil {
		pu.Windows = append(pu.Windows, mistralWindow("API", true, budget.APIBudget))
	}
	return pu, nil
}

// call GETs one billing path and decodes the response. Non-2xx statuses and
// malformed bodies are typed errors; neither ever yields a zero reading.
func (c *mistralClient) call(ctx context.Context, path string, out any) error {
	status, raw, err := c.get(ctx, c.base+path, c.cred.token, c.cred.headers)
	if err != nil {
		return &mistralError{state: mistralCredUnavailable, msg: fmt.Sprintf("%s: transport: %v", path, err)}
	}
	if status < 200 || status >= 300 {
		state := mistralCredUnavailable
		if status == 401 {
			state = mistralCredReauth
		}
		return &mistralError{state: state, status: status, msg: fmt.Sprintf("%s: HTTP %d", path, status)}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &mistralError{state: mistralCredUnavailable, status: status, msg: fmt.Sprintf("%s: malformed response", path)}
	}
	return nil
}

// mistralWindow maps one budget block to a utilization window. Amounts come
// from the monthly windows[] entry when present; the percentage-derived
// amount is only a fallback. PAYG state stays text in Detail.
func mistralWindow(label string, scoped bool, b *mistralBudgetBlock) UtilizationWindow {
	pct := b.UsagePercentage
	used, amount := 0.0, b.InitialBudget
	if len(b.Windows) > 0 {
		used = b.Windows[0].Used
		amount = b.Windows[0].Amount
		if pct == 0 && amount > 0 {
			pct = used / amount * 100
		}
	} else if b.InitialBudget > 0 {
		used = b.UsagePercentage / 100 * b.InitialBudget
	}

	payg := "PAYG off"
	if b.PaygEnabled {
		payg = "PAYG on"
	}
	detail := strconv.FormatFloat(used, 'f', 2, 64) + " of " +
		strconv.FormatFloat(amount, 'f', 2, 64) + " " + b.Currency + " · " + payg

	w := UtilizationWindow{
		Label:          label,
		UtilizationPct: pct,
		Scoped:         scoped,
		Detail:         detail,
	}
	if reset, err := time.Parse(time.RFC3339, b.ResetAt); err == nil {
		w.ResetAt = reset
		w.ResetDescription = "resets " + reset.Format("Jan 2")
	}
	return w
}

// --- production seams -----------------------------------------------------------

// defaultMistralResolver wires the resolver to the real process environment.
// The keyring seam uses secret-tool (libsecret) on Linux; platforms without it
// report the store as unsupported rather than silently skipping it.
func defaultMistralResolver() *mistralResolver {
	return &mistralResolver{
		getenv:   os.Getenv,
		keyring:  secretToolLookup,
		readFile: os.ReadFile,
		homeDir:  os.UserHomeDir,
		dirExists: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.IsDir()
		},
		now: time.Now,
	}
}

// secretToolLookup reads one SecretService entry via secret-tool. A missing
// binary or a failing lookup service maps to errMistralKeyringUnsupported; an
// empty result maps to errMistralKeyringNotFound.
func secretToolLookup(service, account string) (string, error) {
	out, err := exec.Command("secret-tool", secretToolLookupArgs(service, account)...).Output()
	if err != nil {
		return "", classifySecretToolError(err)
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", errMistralKeyringNotFound
	}
	return v, nil
}

// secretToolLookupArgs builds the secret-tool lookup argv. Python keyring's
// SecretService backend stores the account name under the "username"
// attribute (the default scheme in keyring's backend.py), which is what
// `vibe login` writes on Linux; looking up "account" never matches those
// items, so keyring-only logins were missed.
func secretToolLookupArgs(service, account string) []string {
	return []string{"lookup", "service", service, "username", account}
}

// classifySecretToolError maps a secret-tool failure to a keyring error. A
// nonzero exit with no stderr message means the entry does not exist; a
// nonzero exit that reports on stderr (locked collection, unreachable
// SecretService) means the store itself could not be consulted; any other
// failure (missing binary) means the platform has no SecretService support.
func classifySecretToolError(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if len(bytes.TrimSpace(exitErr.Stderr)) == 0 {
			return errMistralKeyringNotFound
		}
		return errMistralKeyringUnconsultable
	}
	return errMistralKeyringUnsupported
}

// realJSONGet is the production jsonGetter: bounded timeout, no redirects.
func realJSONGet(ctx context.Context, url, token string, headers map[string]string) (int, []byte, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, raw, nil
}
