---
id: "01-credential-billing"
title: "Read-only credential resolver and Mistral billing adapter"
status: implemented
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-COSTS-MISTRAL-VIBE-003
  - REQ-AGENTS-MISTRAL-VIBE-003
acceptance_criteria:
  - AC-AGENTS-MISTRAL-VIBE-003.1
  - AC-AGENTS-MISTRAL-VIBE-003.2
  - AC-AGENTS-MISTRAL-VIBE-003.3
  - AC-COSTS-MISTRAL-VIBE-003.3
  - AC-COSTS-MISTRAL-VIBE-003.4
system_design:
  - ../../../../kandev/docs/specs/costs/system-design/mistral-vibe-usage.md
  - ../../../../kandev/docs/specs/agents/system-design/mistral-vibe-managed.md
---

# Task 01: Read-only credential resolver and Mistral billing adapter

## Summary

Implement the plugin-side read-only Vibe login resolver (process env, keyring
`ai.mistral.vibe` then legacy `vibe`, `$VIBE_HOME/.env`, unexpired OIDC
`ai.mistral.vibe.oidc` entry `cli-oidc:v1:tokens`) and a Mistral billing
adapter with a fakeable GET seam, bounded timeout, and no redirects. The
resolver returns only credential source kind and usability state, never the
value.

## In scope

- New `server/mistral.go` with the resolver and billing client.
- Billing calls: `GET https://api.mistral.ai/v1/billing/subscription` and
  `GET https://api.mistral.ai/v1/billing/budget`.
- Budget mapping: `vibe_budget` to the primary `Vibe Code` monthly window,
  `api_budget` to a separate scoped `API` window; preserve
  `usage_percentage`, `initial_budget`, `currency`, `reset_at`,
  `payg_enabled` per block; use monthly `windows[].used/amount` directly when
  present, percentage-derived amount only as fallback.
- Failure states: missing or expired login, 401/403/404, 429, transport
  failures, malformed JSON, missing budget blocks — all explicit states,
  never measured zero.
- `server/mistral_test.go` with fake keyring, env, and OIDC fixtures plus
  recorded billing responses; no real credential values in test output.

## Out of scope

- Plugin, discovery, and UI wiring (Tasks 02 and 03).
- Writing, rotating, or refreshing credentials or OIDC tokens.
- Core repository changes.

## Acceptance

- The resolver returns the same API key or unexpired OIDC credential source
  kind as the existing Vibe login, following the documented precedence,
  without a separate provider credential (AC-AGENTS-MISTRAL-VIBE-003.1).
- No credential store is written, rotated, or refreshed; no value is logged or
  persisted; expired OIDC produces a re-login-required state
  (AC-AGENTS-MISTRAL-VIBE-003.2).
- An unavailable or unsupported credential store makes only the Mistral
  reading explicitly unavailable (AC-AGENTS-MISTRAL-VIBE-003.3).
- Missing, expired, or forbidden authentication shows an explicit setup,
  re-login, or unavailable state without exposing the credential
  (AC-COSTS-MISTRAL-VIBE-003.3).
- HTTP 401, 403, 404, 429, transport failures, and malformed responses never
  produce a measured zero; rate-limited reads follow the existing backoff and
  bounded-stale policy (AC-COSTS-MISTRAL-VIBE-003.4).

## Verification

```bash
go test ./server/ -run TestMistral -v
go vet ./server/...
```

## Files likely touched

- New `server/mistral.go`, `server/mistral_test.go`.

## Dependencies

None within this repository. The core Task 02 login precedence contract should
be stable before end-to-end proof, but fixture-based adapter work can start
immediately.

## TDD sequence

1. RED: precedence test with fake sources (env beats keyring beats .env beats
   OIDC); watch it fail.
2. GREEN: minimal resolver.
3. RED: billing mapping test with separate Vibe Code and API budgets, EUR
   currency, reset time, PAYG off.
4. GREEN: adapter.
5. RED: expired OIDC returns a re-login state, not a credential.
6. GREEN: expiry handling.
7. RED: 403, 429, and malformed responses never become zero.
8. GREEN: failure states. Refactor only with tests green.

## Risks

- Linux SecretService may require `secret-tool` or a dependency; choose the
  smallest existing-pattern option and test it.
- OIDC billing acceptance and tenant headers need proof; do not refresh tokens
  to obtain it.
- Billing counts for the customer, not one key; do not claim per-key
  attribution.
