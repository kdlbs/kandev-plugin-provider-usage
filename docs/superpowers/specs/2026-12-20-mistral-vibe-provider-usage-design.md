# Mistral Vibe provider-usage design

Date: 2026-12-20
Status: draft for design-package review

## Intent

Add Mistral Vibe Code subscription utilization using the existing Vibe login.
Keep the Vibe Code allowance separate from the Mistral API allowance and keep
credentials out of UI, logs, and retained data.

The owning contract is `REQ-COSTS-MISTRAL-VIBE-003` in Kandev core's costs
system. Login storage and precedence belong to the agents system.

## Current state

- Independent API adapters already bypass codexbar; Augment is the pattern to
  copy.
- The canonical model supports provider windows, scoped windows, reset times,
  spend details, and stale/error states.
- No Mistral or Vibe provider exists in this repository.

## Approaches

### 1. Require a plugin-only Mistral secret

This is isolated but forces a second login and can show a different account from
the Vibe session. Rejected by the user's login-reuse decision.

### 2. Reuse the Vibe login read-only in the plugin (selected)

Resolve the existing API-key or unexpired OIDC credential with Vibe's precedence,
call billing directly, and never write or refresh the login. This satisfies the
requested experience without expanding the core plugin Host API.

### 3. Add a core-hosted credential broker or new Host API

This would centralize credential access but requires a new cross-repository
contract. The existing Host `Usage()` API returns token measurements, not
subscription budget windows, so it is not a drop-in solution. Deferred unless
read-only reuse proves insufficient during implementation.

## Credential contract

Resolve in this order and return only source kind and usability state:

1. `MISTRAL_API_KEY` in the plugin process environment.
2. Vibe keyring service `ai.mistral.vibe`, then legacy `vibe`, for
   `MISTRAL_API_KEY`.
3. `MISTRAL_API_KEY` in `$VIBE_HOME/.env`, defaulting to `~/.vibe/.env`.
4. Unexpired OIDC tokens from keyring service `ai.mistral.vibe.oidc`, entry
   `cli-oidc:v1:tokens`, compared by recency against the `:fallback` entry of
   Vibe 3.2.7's file store `$VIBE_HOME/oidc_tokens.json` (auto-mode fallback
   on hosts without a usable keyring backend; newer session wins, ties favor
   `:fallback`). The stored payload is Vibe's `OidcTokens` JSON: `expires_at`
   is a unix epoch float and no headers are stored — the billing call derives
   the Authorization header from the access token. `VIBE_TOKEN_STORE`
   (keyring/file/memory) is honored.

The plugin must not log or persist credential values, write credential stores,
or refresh/rotate OIDC tokens. Expired OIDC credentials produce
`re-login required`. Unsupported keyring platforms produce an explicit setup or
unavailable state rather than a silent fallback to another account.

## Billing contract

Call with a bounded timeout and no redirects:

- `GET https://api.mistral.ai/v1/billing/subscription`
- `GET https://api.mistral.ai/v1/billing/budget`

Map `vibe_budget` to the primary `Vibe Code` monthly window and `api_budget` to
a separate scoped `API` window. Preserve each block's `usage_percentage`,
`initial_budget`, `currency`, `reset_at`, and `payg_enabled`. When the monthly
`windows` entry supplies `used` and `amount`, use those values directly; compute
used amount from percentage only as a fallback.

`plan_name` supplies the plan label. PAYG state remains text/detail unless the
existing schema gains a native field. Any agent-tool schema addition must update
`manifest.yaml` and its tests together.

## Integration points

- Add `server/mistral.go` with a fakeable GET seam and credential resolver.
- Append the reading beside Augment in `server/plugin.go`, in both normal and
  degraded collection paths, and exclude Mistral from the codexbar provider
  list.
- Add provider matching, discovery, settings, labels, icon, connection state,
  and agent-tool projection in the existing registries.
- Preserve independent window labels and `Scoped` flags so API utilization does
  not become the Vibe Code peak.

## Failure behavior

- Missing/expired login: setup or re-login state, never zero usage.
- 401/403/404: unavailable or permission-specific state; 403 may explain the
  missing `see_org_inference_usage` permission without exposing response secrets.
- 429 and transport failures: existing backoff and bounded-stale policy.
- Malformed JSON or missing budget blocks: unavailable/unknown, never measured
  zero.
- Other providers continue polling when Mistral fails.

## Files likely touched

- `server/mistral.go`, `server/mistral_test.go`.
- `server/plugin.go`, `server/codexbar.go`, `server/discovery.go`,
  `server/agent_tool.go`, and focused tests.
- `manifest.yaml` and `ui/bundle.js` for settings, labels, connection state, and
  any required schema field.
- `docs/plans/mistral-vibe-provider-usage/plan.md` and work orders.

## Verification

```bash
go test ./server/...
go test ./server/ -run TestMistral -v
go vet ./server/...
make check-format
node --test test/*.test.mjs
node --check ui/bundle.js
make test
make sdk-check
go mod tidy && git diff --exit-code -- go.mod go.sum
```

End-to-end proof uses a fixture Vibe login and recorded billing responses for
separate Vibe Code/API budgets, EUR currency, reset time, PAYG off, expired
login, 403, 429, and malformed responses. No real credential appears in test
output.

## Risks and exclusions

- Linux SecretService access may require `secret-tool` or a new dependency;
  implementation must choose the smallest existing-pattern option and test it.
- OIDC billing acceptance requires a live or recorded proof; the plugin must
  not refresh tokens to obtain it.
- Invoice reconciliation, currency conversion, automatic OIDC refresh, remote
  credential sharing, and merging API with Vibe Code usage are out of scope.
