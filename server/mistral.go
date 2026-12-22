package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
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
// $VIBE_HOME/.env, then unexpired OIDC tokens from the keyring or Vibe 3.2.7's
// file store. Nothing is written, rotated, or refreshed, and the credential
// value never appears in errors, logs, or retained data — only its source
// kind and usability state are reported.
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
	// mistralTokenStoreEnv is Vibe 3.2.7's store override
	// (vibe/utils/token_store.py: keyring, file, or memory; unset means auto).
	mistralTokenStoreEnv = "VIBE_TOKEN_STORE"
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

// mistralCredential is the resolved login. token is transient: it exists only
// to authorize the billing call and must never be logged, persisted, or
// included in error strings.
type mistralCredential struct {
	kind  mistralCredKind
	state mistralCredState
	token string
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

	if cred := r.resolveOIDC(); cred.state != mistralCredSetup {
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
	dir, ok := r.vibeHomeDir()
	if !ok || r.dirExists == nil {
		return false
	}
	return r.dirExists(dir)
}

// vibeHomeDir resolves $VIBE_HOME, defaulting to ~/.vibe.
func (r *mistralResolver) vibeHomeDir() (string, bool) {
	dir := strings.TrimSpace(r.getenv("VIBE_HOME"))
	if dir != "" {
		return dir, true
	}
	home, err := r.homeDir()
	if err != nil {
		return "", false
	}
	return home + "/.vibe", true
}

// resolveDotEnv reads MISTRAL_API_KEY from $VIBE_HOME/.env (default
// ~/.vibe/.env). VIBE_HOME itself comes from the process environment.
func (r *mistralResolver) resolveDotEnv() (mistralCredential, bool) {
	dir, ok := r.vibeHomeDir()
	if !ok {
		return mistralCredential{}, false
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

// mistralOIDCEntry is the stored cli-oidc:v1:tokens payload. Vibe writes
// OidcTokens.model_dump_json() (vibe/setup/auth/_oidc_credentials.py):
// expires_at is a unix epoch float and no headers are stored — the billing
// call derives the Authorization header from the access token. id_token is
// stored too; its JWT iat claim drives the recency comparison (see
// mistralTokensSupersede). Unknown fields are ignored so additive Vibe
// changes keep parsing.
type mistralOIDCEntry struct {
	Version     *int            `json:"version"`
	AccessToken string          `json:"access_token"`
	IDToken     string          `json:"id_token"`
	ExpiresAt   json.RawMessage `json:"expires_at"`
}

// expiry returns the unix epoch expiry and whether it is a usable number. A
// missing, null, or non-numeric expiry is unproven.
func (e mistralOIDCEntry) expiry() (float64, bool) {
	if len(e.ExpiresAt) == 0 || string(e.ExpiresAt) == "null" {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(e.ExpiresAt), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

// decodeMistralStoredJSON mirrors Vibe's _decode_stored_json: macOS
// security(1) prints legacy entries as hex, so a body not starting with '{'
// is tried as hex before being used as-is.
func decodeMistralStoredJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "{") {
		return raw
	}
	if decoded, err := hex.DecodeString(raw); err == nil && strings.HasPrefix(string(decoded), "{") {
		return string(decoded)
	}
	return raw
}

// parseMistralOIDCEntry decodes one stored payload. An unparseable body, an
// unsupported version, or a missing token means the entry cannot be read.
func parseMistralOIDCEntry(raw string) (mistralOIDCEntry, bool) {
	var entry mistralOIDCEntry
	if err := json.Unmarshal([]byte(decodeMistralStoredJSON(raw)), &entry); err != nil {
		return mistralOIDCEntry{}, false
	}
	if entry.Version != nil && *entry.Version != 1 {
		return mistralOIDCEntry{}, false
	}
	if entry.AccessToken == "" {
		return mistralOIDCEntry{}, false
	}
	return entry, true
}

func mistralExpiryOf(entry mistralOIDCEntry) float64 {
	f, _ := entry.expiry()
	return f
}

// issuedAt returns the iat claim of the entry's id_token and whether it is a
// usable number, mirroring Vibe's _jwt_issued_at: a missing, malformed, or
// non-numeric iat is absent.
func (e mistralOIDCEntry) issuedAt() (float64, bool) {
	parts := strings.Split(e.IDToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		return 0, false
	}
	segment := parts[1] + strings.Repeat("=", (4-len(parts[1])%4)%4)
	raw, err := base64.URLEncoding.DecodeString(segment)
	if err != nil {
		return 0, false
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, false
	}
	iat, ok := payload["iat"].(float64)
	if !ok {
		return 0, false
	}
	return iat, true
}

// mistralTokensSupersede reports whether candidate is strictly newer than
// baseline, mirroring Vibe 3.2.7's _tokens_supersede: the JWT iat decides
// first when both entries carry a readable, differing iat; otherwise
// expires_at decides. Vibe's tenant tie-break is not mirrored — this entry
// struct carries no tenant field.
func mistralTokensSupersede(candidate, baseline mistralOIDCEntry) bool {
	candidateIat, candidateOK := candidate.issuedAt()
	baselineIat, baselineOK := baseline.issuedAt()
	if candidateOK && baselineOK && candidateIat != baselineIat {
		return candidateIat > baselineIat
	}
	return mistralExpiryOf(candidate) > mistralExpiryOf(baseline)
}

// oidcCredFromEntry maps a parsed entry to a credential state: expired, or an
// expiry that cannot be proven, means the login must be re-established.
func (r *mistralResolver) oidcCredFromEntry(entry mistralOIDCEntry) mistralCredential {
	expires, ok := entry.expiry()
	if !ok || float64(r.now().UnixNano())/1e9 >= expires {
		return mistralCredential{kind: mistralCredOIDC, state: mistralCredReauth}
	}
	return mistralCredential{kind: mistralCredOIDC, state: mistralCredReady, token: entry.AccessToken}
}

// resolveOIDC reads the stored OIDC login. A readable keyring entry is
// compared against the file store's :fallback entry and the newer session
// wins, as Vibe 3.2.7 does (_read_keyring_with_linux_fallback); recency
// mirrors Vibe's _tokens_supersede, comparing JWT iat first and expires_at
// second. With no readable keyring entry, the file store at
// $VIBE_HOME/oidc_tokens.json is the auto-mode fallback for hosts without a
// usable keyring backend. Like a corrupt keyring entry, an unreadable store
// reads as "no login found" (setup) in this plugin; a keyring failure other
// than not-found is remembered and, when nothing else yields a login, reads
// as unavailable rather than setup, mirroring how resolve records keyringErr
// for the API-key lookups. The file fallback is read on every platform (Vibe
// restricts its auto fallback to Linux and macOS over SSH; explicit
// VIBE_TOKEN_STORE=file is honored everywhere).
func (r *mistralResolver) resolveOIDC() mistralCredential {
	switch store := strings.ToLower(strings.TrimSpace(r.getenv(mistralTokenStoreEnv))); store {
	case "keyring":
		entry, err := r.readOIDCKeyringEntry()
		if err != nil {
			return mistralCredential{state: mistralCredUnavailable, vibeDetected: r.vibeDetected()}
		}
		if entry == nil {
			return mistralCredential{state: mistralCredSetup}
		}
		return r.oidcCredFromEntry(*entry)
	case "file":
		return r.resolveOIDCFile()
	case "memory":
		// A memory store persists nothing another process can consult.
		return mistralCredential{state: mistralCredUnavailable, vibeDetected: r.vibeDetected()}
	case "":
	default:
		// Vibe raises on an invalid VIBE_TOKEN_STORE; fail closed the same way.
		return mistralCredential{state: mistralCredUnavailable, vibeDetected: r.vibeDetected()}
	}
	entry, keyringErr := r.readOIDCKeyringEntry()
	if entry == nil {
		cred := r.resolveOIDCFile()
		if cred.state == mistralCredSetup && keyringErr != nil {
			return mistralCredential{state: mistralCredUnavailable, vibeDetected: r.vibeDetected()}
		}
		return cred
	}
	if fallback, ok := r.readOIDCFileFallbackEntry(); ok && mistralTokensSupersede(fallback, *entry) {
		return r.oidcCredFromEntry(fallback)
	}
	return r.oidcCredFromEntry(*entry)
}

// readOIDCKeyringEntry returns the parsed cli-oidc:v1:tokens keyring entry,
// or nil when no usable entry exists. A not-found lookup, an empty value, or
// an entry that cannot be read keeps the "no login found" mapping; any other
// lookup failure (an unconsultable or unsupported store) is returned as the
// error so the caller can resolve the login as unavailable, mirroring how
// resolve records keyringErr for the API-key lookups.
func (r *mistralResolver) readOIDCKeyringEntry() (*mistralOIDCEntry, error) {
	raw, err := r.keyring(mistralOIDCService, mistralOIDCAccount)
	if err != nil {
		if errors.Is(err, errMistralKeyringNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	entry, ok := parseMistralOIDCEntry(raw)
	if !ok {
		return nil, nil
	}
	return &entry, nil
}

// readOIDCFileStore reads and validates $VIBE_HOME/oidc_tokens.json
// (FileTokenStore format). ok is false when the file is absent, the home is
// unresolvable, or the file is corrupt or an unsupported version.
func (r *mistralResolver) readOIDCFileStore() (map[string]string, bool) {
	dir, ok := r.vibeHomeDir()
	if !ok {
		return nil, false
	}
	raw, err := r.readFile(dir + "/oidc_tokens.json")
	if err != nil {
		return nil, false
	}
	var store struct {
		Version int               `json:"version"`
		Entries map[string]string `json:"entries"`
	}
	if err := json.Unmarshal(raw, &store); err != nil || store.Version != 1 || store.Entries == nil {
		return nil, false
	}
	return store.Entries, true
}

// readOIDCFileFallbackEntry reads only the :fallback entry of the file store,
// for recency comparison against a readable keyring entry. A missing,
// corrupt, or unreadable store yields ok=false: Vibe ignores an invalid
// fallback file while the keyring is readable.
func (r *mistralResolver) readOIDCFileFallbackEntry() (mistralOIDCEntry, bool) {
	entries, ok := r.readOIDCFileStore()
	if !ok {
		return mistralOIDCEntry{}, false
	}
	return parseMistralOIDCEntry(entries[mistralOIDCAccount+":fallback"])
}

// resolveOIDCFile reads the file store as the login source. When both the
// plain and the :fallback entry parse, the newer entry wins — JWT iat first,
// then expires_at, as Vibe's _tokens_supersede does — and ties favor
// :fallback, as Vibe's auto mode does; unreadable entries read as "no login
// found" in this plugin.
func (r *mistralResolver) resolveOIDCFile() mistralCredential {
	entries, ok := r.readOIDCFileStore()
	if !ok {
		return mistralCredential{state: mistralCredSetup}
	}
	plainEntry, plainOK := parseMistralOIDCEntry(entries[mistralOIDCAccount])
	fallbackEntry, fallbackOK := parseMistralOIDCEntry(entries[mistralOIDCAccount+":fallback"])
	switch {
	case plainOK && fallbackOK:
		if mistralTokensSupersede(plainEntry, fallbackEntry) {
			return r.oidcCredFromEntry(plainEntry)
		}
		return r.oidcCredFromEntry(fallbackEntry)
	case plainOK:
		return r.oidcCredFromEntry(plainEntry)
	case fallbackOK:
		return r.oidcCredFromEntry(fallbackEntry)
	default:
		return mistralCredential{state: mistralCredSetup}
	}
}

// --- billing adapter ------------------------------------------------------------

// jsonGetter GETs url with a bearer token, returning status and body.
// exec-free seam: real HTTP in production (realJSONGet), scripted in tests.
type jsonGetter func(ctx context.Context, url, token string) (int, []byte, error)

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
	status, raw, err := c.get(ctx, c.base+path, c.cred.token)
	if err != nil {
		return &mistralError{state: mistralCredUnavailable, msg: fmt.Sprintf("%s: transport: %v", path, err)}
	}
	if status < 200 || status >= 300 {
		state := mistralCredUnavailable
		if status == 401 {
			state = mistralCredReauth
		}
		msg := fmt.Sprintf("%s: HTTP %d", path, status)
		if status == 403 {
			msg += " (may be a missing see_org_inference_usage permission)"
		}
		return &mistralError{state: state, status: status, msg: msg}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &mistralError{state: mistralCredUnavailable, status: status, msg: fmt.Sprintf("%s: malformed response", path)}
	}
	return nil
}

// mistralWindow maps one budget block to a utilization window. Amounts come
// from the windows[] entry when it supplies an amount; the percentage-derived
// amount is the fallback. PAYG state stays text in Detail.
func mistralWindow(label string, scoped bool, b *mistralBudgetBlock) UtilizationWindow {
	pct := b.UsagePercentage
	used := b.UsagePercentage / 100 * b.InitialBudget
	amount := b.InitialBudget
	if len(b.Windows) > 0 && b.Windows[0].Amount > 0 {
		used = b.Windows[0].Used
		amount = b.Windows[0].Amount
		if pct == 0 {
			pct = used / amount * 100
		}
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

// secretToolLookupArgs builds the secret-tool lookup argv using the
// "username" attribute, the scheme Python keyring's SecretService backend
// writes for the account name; the "account" attribute never matches those
// items.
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
func realJSONGet(ctx context.Context, url, token string) (int, []byte, error) {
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
