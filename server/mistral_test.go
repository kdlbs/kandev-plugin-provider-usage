package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// --- fake seams ---------------------------------------------------------------

type fakeKeyring struct {
	entries map[string]string // service + "\x00" + account -> value
	err     error             // non-nil: every lookup fails with this error
	// serviceErrs scripts per-service lookup failures, checked before err.
	serviceErrs map[string]error
}

func (f *fakeKeyring) lookup(service, account string) (string, error) {
	if err, ok := f.serviceErrs[service]; ok {
		return "", err
	}
	if f.err != nil {
		return "", f.err
	}
	v, ok := f.entries[service+"\x00"+account]
	if !ok {
		return "", errMistralKeyringNotFound
	}
	return v, nil
}

func keyringKey(service, account string) string { return service + "\x00" + account }

// fakeResolver builds a resolver whose every source is scripted. The Vibe
// home directory is reported as absent unless dirExists says otherwise.
func fakeResolver(env map[string]string, kr *fakeKeyring, dotenv string, home string, now time.Time) *mistralResolver {
	return fakeResolverWithDirExists(env, kr, dotenv, home, now, func(string) bool { return false })
}

func fakeResolverWithDirExists(env map[string]string, kr *fakeKeyring, dotenv string, home string, now time.Time, dirExists func(string) bool) *mistralResolver {
	return &mistralResolver{
		getenv:  func(k string) string { return env[k] },
		keyring: kr.lookup,
		readFile: func(path string) ([]byte, error) {
			if path == home+"/.vibe/.env" && dotenv != "" {
				return []byte(dotenv), nil
			}
			return nil, errors.New("not found")
		},
		homeDir:   func() (string, error) { return home, nil },
		dirExists: dirExists,
		now:       func() time.Time { return now },
	}
}

var mistralTestNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

const mistralTestToken = "sk-test-token-value"

func TestMistralResolver_EnvBeatsEverything(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe", "MISTRAL_API_KEY"): "keyring-token",
	}}
	r := fakeResolver(
		map[string]string{"MISTRAL_API_KEY": mistralTestToken},
		kr,
		"MISTRAL_API_KEY=dotenv-token\n",
		"/home/u",
		mistralTestNow,
	)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredEnv, cred.kind)
	require.Equal(t, mistralTestToken, cred.token)
}

func TestMistralResolver_KeyringBeatsDotEnv(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe", "MISTRAL_API_KEY"): "keyring-token",
	}}
	r := fakeResolver(nil, kr, "MISTRAL_API_KEY=dotenv-token\n", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredKeyring, cred.kind)
	require.Equal(t, "keyring-token", cred.token)
}

func TestMistralResolver_LegacyKeyringService(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("vibe", "MISTRAL_API_KEY"): "legacy-token",
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredKeyring, cred.kind)
	require.Equal(t, "legacy-token", cred.token)
}

func TestMistralResolver_DotEnvBeatsOIDC(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("oidc-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolver(nil, kr, "MISTRAL_API_KEY=dotenv-token\n", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredDotEnv, cred.kind)
	require.Equal(t, "dotenv-token", cred.token)
}

func TestMistralResolver_OIDCLastResort(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("oidc-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredOIDC, cred.kind)
	require.Equal(t, "oidc-token", cred.token)
}

func TestMistralResolver_ExpiredOIDCRequiresReauth(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("oidc-token", mistralEpoch(mistralTestNow.Add(-time.Hour))),
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReauth, cred.state)
	require.Empty(t, cred.token, "expired credential must not be returned")
}

func TestMistralResolver_NothingFoundIsSetup(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_UnsupportedKeyringIsUnavailable(t *testing.T) {
	kr := &fakeKeyring{err: errMistralKeyringUnsupported}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredUnavailable, cred.state)
	require.Empty(t, cred.token)
}

// --- billing fixtures -----------------------------------------------------------

const mistralSubscriptionSample = `{"plan_name":"vibe-pro"}`

const mistralBudgetSample = `{
  "vibe_budget": {
    "usage_percentage": 37.5,
    "initial_budget": 40.0,
    "currency": "EUR",
    "reset_at": "2027-01-01T00:00:00Z",
    "payg_enabled": false,
    "windows": [{"used": 15.0, "amount": 40.0}]
  },
  "api_budget": {
    "usage_percentage": 10.0,
    "initial_budget": 100.0,
    "currency": "EUR",
    "reset_at": "2027-01-01T00:00:00Z",
    "payg_enabled": true,
    "windows": [{"used": 10.0, "amount": 100.0}]
  }
}`

// fakeGetter answers by URL suffix; unmatched paths 404.
func fakeGetter(calls *int, byPath map[string]postResp) jsonGetter {
	return func(_ context.Context, url, _ string) (int, []byte, error) {
		if calls != nil {
			*calls++
		}
		for path, r := range byPath {
			if strings.HasSuffix(url, path) {
				return r.status, []byte(r.body), nil
			}
		}
		return 404, []byte(`{}`), nil
	}
}

func newMistralClient(getter jsonGetter) *mistralClient {
	return &mistralClient{
		base: mistralAPIBase,
		cred: mistralCredential{state: mistralCredReady, kind: mistralCredEnv, token: mistralTestToken},
		get:  getter,
		now:  func() time.Time { return mistralTestNow },
	}
}

func TestMistralBilling_VibeCodeAndAPIWindows(t *testing.T) {
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, mistralBudgetSample},
	}))
	u, err := c.fetchUsage(context.Background())
	require.NoError(t, err)
	require.Equal(t, "mistral", u.Provider)
	require.Equal(t, "billing", u.Source)
	require.Equal(t, "vibe-pro", u.Plan)
	require.Len(t, u.Windows, 2)

	vibe := u.Windows[0]
	require.Equal(t, "Vibe Code", vibe.Label)
	require.False(t, vibe.Scoped, "Vibe Code is the primary window")
	require.InDelta(t, 37.5, vibe.UtilizationPct, 0.001)
	require.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), vibe.ResetAt)
	require.Contains(t, vibe.Detail, "EUR")

	api := u.Windows[1]
	require.Equal(t, "API", api.Label)
	require.True(t, api.Scoped, "API budget must stay a separate scoped window")
	require.InDelta(t, 10.0, api.UtilizationPct, 0.001)
}

func TestMistralBilling_PercentageFallbackAmount(t *testing.T) {
	// No windows[] entry: used amount derives from percentage x initial budget.
	budget := `{
	  "vibe_budget": {
	    "usage_percentage": 25.0,
	    "initial_budget": 40.0,
	    "currency": "EUR",
	    "reset_at": "2027-01-01T00:00:00Z",
	    "payg_enabled": false
	  }
	}`
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, budget},
	}))
	u, err := c.fetchUsage(context.Background())
	require.NoError(t, err)
	require.Len(t, u.Windows, 1)
	require.InDelta(t, 25.0, u.Windows[0].UtilizationPct, 0.001)
	require.Contains(t, u.Windows[0].Detail, "10", "25% of 40 EUR = 10 EUR used")
}

func TestMistralBilling_AuthFailuresAreExplicit(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		c := newMistralClient(fakeGetter(nil, map[string]postResp{
			"/v1/billing/subscription": {status, `{"message":"no"}`},
			"/v1/billing/budget":       {status, `{"message":"no"}`},
		}))
		u, err := c.fetchUsage(context.Background())
		require.Error(t, err, "HTTP %d must fail", status)
		require.Nil(t, u, "HTTP %d must never produce a reading", status)
		var merr *mistralError
		require.True(t, errors.As(err, &merr), "typed error expected for HTTP %d", status)
		require.Equal(t, status, merr.status)
	}
}

func TestMistralBilling_RateLimitedIsExplicit(t *testing.T) {
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {429, `{"message":"slow down"}`},
	}))
	u, err := c.fetchUsage(context.Background())
	require.Error(t, err)
	require.Nil(t, u)
	var merr *mistralError
	require.True(t, errors.As(err, &merr))
	require.Equal(t, 429, merr.status)
	require.Equal(t, mistralCredUnavailable, merr.state)
}

func TestMistralBilling_MalformedJSONNeverZero(t *testing.T) {
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, `not json`},
	}))
	u, err := c.fetchUsage(context.Background())
	require.Error(t, err)
	require.Nil(t, u, "malformed JSON must never produce a measured zero")
}

func TestMistralBilling_MissingBudgetBlockNeverZero(t *testing.T) {
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, `{}`},
	}))
	u, err := c.fetchUsage(context.Background())
	require.Error(t, err)
	require.Nil(t, u, "missing vibe_budget must never produce a measured zero")
}

func TestMistralBilling_NoCredentialNoCall(t *testing.T) {
	calls := 0
	c := newMistralClient(fakeGetter(&calls, map[string]postResp{}))
	c.cred = mistralCredential{state: mistralCredSetup}
	u, err := c.fetchUsage(context.Background())
	require.Error(t, err)
	require.Nil(t, u)
	require.Equal(t, 0, calls, "no HTTP call may happen without a credential")
	var merr *mistralError
	require.True(t, errors.As(err, &merr))
	require.Equal(t, mistralCredSetup, merr.state)
}

// --- credential hygiene ----------------------------------------------------------

func TestMistralBilling_NeverLeaksCredential(t *testing.T) {
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {403, `{"message":"forbidden"}`},
		"/v1/billing/budget":       {403, `{"message":"forbidden"}`},
	}))
	_, err := c.fetchUsage(context.Background())
	require.Error(t, err)
	require.NotContains(t, err.Error(), mistralTestToken, "credential value must never appear in errors")

	c2 := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, mistralBudgetSample},
	}))
	u, err := c2.fetchUsage(context.Background())
	require.NoError(t, err)
	require.NotContains(t, u.Detail, mistralTestToken)
	for _, w := range u.Windows {
		require.NotContains(t, w.Detail, mistralTestToken)
		require.NotContains(t, w.Label, mistralTestToken)
	}
}

func TestClassifySecretToolError_SilentExitIsNotFound(t *testing.T) {
	err := classifySecretToolError(&exec.ExitError{})
	require.ErrorIs(t, err, errMistralKeyringNotFound)
}

func TestClassifySecretToolError_StderrMessageIsUnconsultable(t *testing.T) {
	err := classifySecretToolError(&exec.ExitError{Stderr: []byte("Cannot autolaunch D-Bus without X11 $DISPLAY")})
	require.ErrorIs(t, err, errMistralKeyringUnconsultable)
}

func TestClassifySecretToolError_MissingBinaryIsUnsupported(t *testing.T) {
	err := classifySecretToolError(&exec.Error{Name: "secret-tool", Err: exec.ErrNotFound})
	require.ErrorIs(t, err, errMistralKeyringUnsupported)
}

func TestMistralResolver_UnconsultableKeyringIsUnavailable(t *testing.T) {
	kr := &fakeKeyring{err: errMistralKeyringUnconsultable}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredUnavailable, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_NonNumericExpiryRequiresReauth(t *testing.T) {
	// A present but non-numeric expiry cannot be proven: the login must be
	// re-established (reauth), not treated as absent.
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): `{"access_token":"oidc-token","expires_at":"not-a-date"}`,
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReauth, cred.state)
	require.Empty(t, cred.token)
}

func TestSecretToolLookupArgsUsesUsernameAttribute(t *testing.T) {
	args := secretToolLookupArgs("ai.mistral.vibe", "MISTRAL_API_KEY")
	require.Equal(t, []string{"lookup", "service", "ai.mistral.vibe", "username", "MISTRAL_API_KEY"}, args)
}

func TestMistralResolver_VibeDetectedWhenHomeExists(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithDirExists(nil, kr, "", "/home/u", mistralTestNow, func(path string) bool {
		return path == "/home/u/.vibe"
	})
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
	require.True(t, cred.vibeDetected, "a present Vibe home directory marks the host as a Vibe host")
}

func TestMistralResolver_VibeDetectedFromEnv(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolver(map[string]string{"VIBE_HOME": "/custom/vibe"}, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
	require.True(t, cred.vibeDetected, "VIBE_HOME in the environment marks the host as a Vibe host")
}

func TestMistralResolver_NoVibePresenceNotDetected(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
	require.False(t, cred.vibeDetected)
}

func TestMistralBilling_EmptyWindowsEntryFallsBackToPercentage(t *testing.T) {
	// A windows[] entry that supplies no amount must not zero the reading:
	// the used amount derives from percentage x initial budget instead.
	budget := `{
	  "vibe_budget": {
	    "usage_percentage": 25.0,
	    "initial_budget": 40.0,
	    "currency": "EUR",
	    "reset_at": "2027-01-01T00:00:00Z",
	    "payg_enabled": false,
	    "windows": [{"used": 0, "amount": 0}]
	  }
	}`
	c := newMistralClient(fakeGetter(nil, map[string]postResp{
		"/v1/billing/subscription": {200, mistralSubscriptionSample},
		"/v1/billing/budget":       {200, budget},
	}))
	u, err := c.fetchUsage(context.Background())
	require.NoError(t, err)
	require.Len(t, u.Windows, 1)
	require.InDelta(t, 25.0, u.Windows[0].UtilizationPct, 0.001)
	require.Contains(t, u.Windows[0].Detail, "10", "25% of 40 EUR = 10 EUR used")
	require.Contains(t, u.Windows[0].Detail, "40", "initial budget 40 EUR")
}

// --- real Vibe payload shape (verified against the mistral-vibe 3.1.4 and
// 3.2.7 source distributions: OidcTokens.model_dump_json() stores expires_at
// as a unix epoch float and no headers) -------------------------------------

func mistralEpoch(t time.Time) float64 { return float64(t.Unix()) }

// mistralEpochJSON renders a unix epoch float the way pydantic serializes
// it: integral floats keep a trailing ".0".
func mistralEpochJSON(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func mistralOIDCPayload(token string, expiresAt float64) string {
	return mistralOIDCPayloadWithIDToken(token, expiresAt, "idt")
}

func mistralOIDCPayloadWithIDToken(token string, expiresAt float64, idToken string) string {
	return `{"version":1,"issuer":"https://auth.mistral.ai","client_id":"cid","audience":"aud","subject":"u1","access_token":` +
		strconv.Quote(token) + `,"refresh_token":"rt","id_token":` + strconv.Quote(idToken) + `,"expires_at":` +
		mistralEpochJSON(expiresAt) + `,"nonce":null,"id_token_expires_at":null,"tenant":null,"session_id":"s1"}`
}

// mistralIDToken builds a JWT-shaped id_token whose payload carries the given
// iat, the claim Vibe 3.2.7's _tokens_supersede compares before expires_at.
func mistralIDToken(iat float64) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"iat":` + mistralEpochJSON(iat) + `}`))
	return header + "." + payload + ".sig"
}

func mistralTokenStoreFile(entries map[string]string) string {
	quoted := make([]string, 0, len(entries))
	for k, v := range entries {
		quoted = append(quoted, strconv.Quote(k)+":"+strconv.Quote(v))
	}
	return `{"version":1,"entries":{` + strings.Join(quoted, ",") + `}}`
}

// fakeResolverWithFiles adds scripted files (e.g. oidc_tokens.json) on top of
// the standard fake resolver.
func fakeResolverWithFiles(env map[string]string, kr *fakeKeyring, dotenv string, files map[string]string, home string, now time.Time) *mistralResolver {
	r := fakeResolver(env, kr, dotenv, home, now)
	base := r.readFile
	r.readFile = func(path string) ([]byte, error) {
		if v, ok := files[path]; ok {
			return []byte(v), nil
		}
		return base(path)
	}
	return r
}

func TestMistralResolver_RealVibePayloadParses(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("oidc-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredOIDC, cred.kind)
	require.Equal(t, "oidc-token", cred.token)
}

func TestMistralResolver_RealVibePayload314Shape(t *testing.T) {
	// 3.1.4 predates the session_id field; the payload must still parse.
	payload := `{"version":1,"issuer":"https://auth.mistral.ai","client_id":"cid","audience":"aud","subject":"u1","access_token":"oidc-token","refresh_token":"rt","id_token":"idt","expires_at":` +
		mistralEpochJSON(mistralEpoch(mistralTestNow.Add(time.Hour))) + `,"nonce":null,"id_token_expires_at":null,"tenant":null}`
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): payload,
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "oidc-token", cred.token)
}

func TestMistralResolver_MissingExpiryIsReauth(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): `{"version":1,"access_token":"oidc-token"}`,
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReauth, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_OIDCFileStoreFallback(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayload("file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, mistralCredOIDC, cred.kind)
	require.Equal(t, "file-token", cred.token)
}

func TestMistralResolver_FileStoreFallbackEntryWinsTie(t *testing.T) {
	expiry := mistralEpoch(mistralTestNow.Add(time.Hour))
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens":          mistralOIDCPayload("plain-token", expiry),
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayload("fallback-token", expiry),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, "fallback-token", cred.token, "Vibe's auto mode prefers :fallback on ties")
}

func TestMistralResolver_FileStoreNewerPlainEntryWins(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens":          mistralOIDCPayload("plain-token", mistralEpoch(mistralTestNow.Add(2*time.Hour))),
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayload("fallback-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, "plain-token", cred.token)
}

func TestMistralResolver_TokenStoreEnvFileSkipsKeyring(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("keyring-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolverWithFiles(map[string]string{"VIBE_TOKEN_STORE": "file"}, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayload("file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, "file-token", cred.token)
}

func TestMistralResolver_TokenStoreEnvKeyringSkipsFile(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(map[string]string{"VIBE_TOKEN_STORE": "keyring"}, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayload("file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
}

func TestMistralResolver_TokenStoreEnvMemoryIsUnavailable(t *testing.T) {
	// A memory store persists nothing another process can consult, so the
	// store is unconsultable rather than empty.
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("keyring-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolver(map[string]string{"VIBE_TOKEN_STORE": "memory"}, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredUnavailable, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_NewerFileFallbackSupersedesExpiredKeyring(t *testing.T) {
	// Vibe 3.2.7 writes the file :fallback entry when a keyring write fails
	// during refresh, so it can hold a newer session than the keyring entry.
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("stale-keyring-token", mistralEpoch(mistralTestNow.Add(-time.Hour))),
	}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayload("fresh-file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "fresh-file-token", cred.token)
}

func TestMistralResolver_OlderFileFallbackDoesNotSupersedeKeyring(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("keyring-token", mistralEpoch(mistralTestNow.Add(2*time.Hour))),
	}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayload("older-file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, "keyring-token", cred.token)
}

func TestMistralResolver_InvalidTokenStoreEnvIsUnavailable(t *testing.T) {
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayload("keyring-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
	}}
	r := fakeResolver(map[string]string{"VIBE_TOKEN_STORE": "bogus"}, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredUnavailable, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_CorruptTokenStoreFileIsSetup(t *testing.T) {
	// This plugin maps an unreadable entry to "no login found", as it does
	// for a corrupt keyring entry.
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": "not-json",
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredSetup, cred.state)
	require.Empty(t, cred.token)
}

func TestMistralResolver_HexEncodedLegacyEntryParses(t *testing.T) {
	payload := mistralOIDCPayload("oidc-token", mistralEpoch(mistralTestNow.Add(time.Hour)))
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): hex.EncodeToString([]byte(payload)),
	}}
	r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "oidc-token", cred.token)
}

// --- keyring error classification: an unconsultable OIDC keyring must not
// read as "no login found" -----------------------------------------------------

func TestMistralResolver_OIDCKeyringErrorIsUnavailable(t *testing.T) {
	for _, keyringErr := range []error{errMistralKeyringUnconsultable, errMistralKeyringUnsupported} {
		kr := &fakeKeyring{
			entries:     map[string]string{},
			serviceErrs: map[string]error{"ai.mistral.vibe.oidc": keyringErr},
		}
		r := fakeResolver(nil, kr, "", "/home/u", mistralTestNow)
		cred := r.resolve()
		require.Equal(t, mistralCredUnavailable, cred.state, "keyring error %v must not read as setup_required", keyringErr)
		require.Empty(t, cred.token)
	}
}

func TestMistralResolver_TokenStoreEnvKeyringErrorIsUnavailable(t *testing.T) {
	for _, keyringErr := range []error{errMistralKeyringUnconsultable, errMistralKeyringUnsupported} {
		kr := &fakeKeyring{
			entries:     map[string]string{},
			serviceErrs: map[string]error{"ai.mistral.vibe.oidc": keyringErr},
		}
		r := fakeResolver(map[string]string{"VIBE_TOKEN_STORE": "keyring"}, kr, "", "/home/u", mistralTestNow)
		cred := r.resolve()
		require.Equal(t, mistralCredUnavailable, cred.state, "keyring error %v must not read as setup_required", keyringErr)
		require.Empty(t, cred.token)
	}
}

func TestMistralResolver_OIDCKeyringErrorKeepsFileFallback(t *testing.T) {
	// A keyring error must not mask a readable file store: the fallback is
	// preserved exactly, only the nothing-found classification changes.
	kr := &fakeKeyring{
		entries:     map[string]string{},
		serviceErrs: map[string]error{"ai.mistral.vibe.oidc": errMistralKeyringUnconsultable},
	}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayload("file-token", mistralEpoch(mistralTestNow.Add(time.Hour))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "file-token", cred.token)
}

// --- recency matches Vibe 3.2.7's _tokens_supersede: JWT iat first, then
// expires_at -------------------------------------------------------------------

func TestMistralResolver_FileFallbackNewerIatSupersedesKeyring(t *testing.T) {
	// The file :fallback entry has the older expires_at but the newer JWT
	// iat; Vibe compares iat first, so the fallback wins.
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayloadWithIDToken(
			"keyring-token", mistralEpoch(mistralTestNow.Add(2*time.Hour)),
			mistralIDToken(mistralEpoch(mistralTestNow.Add(-2*time.Hour)))),
	}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayloadWithIDToken(
				"file-token", mistralEpoch(mistralTestNow.Add(time.Hour)),
				mistralIDToken(mistralEpoch(mistralTestNow))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "file-token", cred.token, "newer iat must win over newer expires_at")
}

func TestMistralResolver_KeyringNewerIatBeatsFileFallbackNewerExpiry(t *testing.T) {
	// Reverse direction: the keyring entry has the older expires_at but the
	// newer iat, so the file fallback must not supersede it.
	kr := &fakeKeyring{entries: map[string]string{
		keyringKey("ai.mistral.vibe.oidc", "cli-oidc:v1:tokens"): mistralOIDCPayloadWithIDToken(
			"keyring-token", mistralEpoch(mistralTestNow.Add(time.Hour)),
			mistralIDToken(mistralEpoch(mistralTestNow))),
	}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayloadWithIDToken(
				"file-token", mistralEpoch(mistralTestNow.Add(2*time.Hour)),
				mistralIDToken(mistralEpoch(mistralTestNow.Add(-2*time.Hour)))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "keyring-token", cred.token, "newer iat must win over newer expires_at")
}

func TestMistralResolver_FileStoreIatDecidesPlainVsFallback(t *testing.T) {
	// Inside the file store Vibe also compares plain vs :fallback with
	// _tokens_supersede: the fallback's newer iat beats the plain entry's
	// newer expires_at.
	kr := &fakeKeyring{entries: map[string]string{}}
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayloadWithIDToken(
				"plain-token", mistralEpoch(mistralTestNow.Add(2*time.Hour)),
				mistralIDToken(mistralEpoch(mistralTestNow.Add(-2*time.Hour)))),
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayloadWithIDToken(
				"fallback-token", mistralEpoch(mistralTestNow.Add(time.Hour)),
				mistralIDToken(mistralEpoch(mistralTestNow))),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, mistralCredReady, cred.state)
	require.Equal(t, "fallback-token", cred.token, "newer iat must win over newer expires_at")
}

func TestMistralResolver_EqualIatFallsBackToExpiry(t *testing.T) {
	// With equal iat claims the expires_at comparison decides, as before.
	kr := &fakeKeyring{entries: map[string]string{}}
	iat := mistralEpoch(mistralTestNow.Add(-time.Hour))
	r := fakeResolverWithFiles(nil, kr, "", map[string]string{
		"/home/u/.vibe/oidc_tokens.json": mistralTokenStoreFile(map[string]string{
			"cli-oidc:v1:tokens": mistralOIDCPayloadWithIDToken(
				"plain-token", mistralEpoch(mistralTestNow.Add(2*time.Hour)), mistralIDToken(iat)),
			"cli-oidc:v1:tokens:fallback": mistralOIDCPayloadWithIDToken(
				"fallback-token", mistralEpoch(mistralTestNow.Add(time.Hour)), mistralIDToken(iat)),
		}),
	}, "/home/u", mistralTestNow)
	cred := r.resolve()
	require.Equal(t, "plain-token", cred.token, "equal iat must fall back to the expires_at comparison")
}
