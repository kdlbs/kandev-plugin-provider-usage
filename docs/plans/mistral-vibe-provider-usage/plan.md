---
created: 2026-12-20
status: draft
requirements:
  - REQ-COSTS-MISTRAL-VIBE-003
  - REQ-AGENTS-MISTRAL-VIBE-003
system_design:
  - ../../../../kandev/docs/specs/costs/system-design/mistral-vibe-usage.md
  - ../../../../kandev/docs/specs/agents/system-design/mistral-vibe-managed.md
legacy_specs: []
---

# Implementation Plan: Mistral Vibe provider-usage support

## Overview

Add Mistral Vibe Code subscription utilization using the existing Vibe login,
keeping the Vibe Code allowance separate from the Mistral API allowance and
keeping credentials out of UI, logs, and retained data. The authoritative
contracts are
[REQ-COSTS-MISTRAL-VIBE-003](../../../../kandev/docs/specs/costs/requirements/mistral-vibe-usage.md)
and
[REQ-AGENTS-MISTRAL-VIBE-003](../../../../kandev/docs/specs/agents/requirements/mistral-vibe-managed.md),
with the [core costs design](../../../../kandev/docs/specs/costs/system-design/mistral-vibe-usage.md)
and [core agents design](../../../../kandev/docs/specs/agents/system-design/mistral-vibe-managed.md)
owned in the `kandev` repository. The plugin-local credential, billing, and UI
approach is recorded in the
[plugin design doc](../../superpowers/specs/2026-12-20-mistral-vibe-provider-usage-design.md).
This package owns implementation sequence and verification, not a second
product contract.

## Scope

### In scope

- Read-only Vibe login resolution following the core precedence contract:
  process `MISTRAL_API_KEY`, keyring `ai.mistral.vibe` then legacy `vibe`,
  `$VIBE_HOME/.env`, unexpired OIDC `ai.mistral.vibe.oidc` entry
  `cli-oidc:v1:tokens`.
- Mistral billing adapter calling `/v1/billing/subscription` and
  `/v1/billing/budget` with a bounded timeout and no redirects.
- Separate primary `Vibe Code` and scoped `API` windows preserving
  percentage, allowance, currency, reset time, and PAYG state.
- Plugin, discovery, codexbar exclusion, agent-tool projection, settings,
  labels, icon, and connection states.
- Explicit setup, re-login, unavailable, and stale states; failures never
  produce measured zero.

### Out of scope

- Core repository changes (built-in agent, identity mapping, reference login
  resolver) — owned by the
  [core plan](../../../../kandev/docs/plans/mistral-vibe-managed/plan.md).
- Writing, rotating, or refreshing Vibe credentials or OIDC tokens.
- A new plugin Host API or credential broker.
- Invoice reconciliation, currency conversion, or merging API with Vibe Code
  usage.

## Repository and dependency contract

The core plan's Task 02 owns the login precedence contract and the reference
resolver. This plugin implements its own resolver following the same
precedence, because plugins cannot import core internal packages; it verifies
the same acceptance criteria on the plugin side. Core Task 02 is not a
blocking dependency for fixture-based adapter work (Task 01), but end-to-end
proof requires the core contract to be stable.

## Technical approach

Follow the existing independent-adapter pattern (Augment): a fakeable GET seam
in `server/mistral.go`, readings appended beside Augment in `server/plugin.go`
in both normal and degraded paths, Mistral excluded from the codexbar provider
list, and provider matching, discovery, settings, labels, icon, connection
state, and agent-tool projection in the existing registries. Any agent-tool
schema addition updates `manifest.yaml` and its tests together.

## Work orders

- [x] [Task 01: Read-only credential resolver and Mistral billing adapter](task-01-credential-billing.md)
- [x] [Task 02: Plugin, discovery, codexbar exclusion, and agent-tool projection](task-02-plugin-integration.md)
- [x] [Task 03: UI settings, labels, connection states, and previews](task-03-ui-previews.md)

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

End-to-end proof uses a fixture Vibe login and recorded billing responses:
separate Vibe Code and API budgets, EUR currency, reset time, PAYG off,
expired login, 403, 429, and malformed responses. No real credential appears
in test output. Task 03 includes ASCII desktop and phone previews of the UI
states, consistent with the repository's `docs/screenshots/` evidence
convention.

## Risks

- Linux SecretService access may require `secret-tool` or a new dependency;
  choose the smallest existing-pattern option and test it.
- OIDC billing acceptance and tenant headers require proof; the plugin must
  not refresh tokens to obtain it.
- Billing counts for the customer, not one key; the plugin must not claim
  per-key attribution.
- UI schema additions must keep `manifest.yaml` and agent-tool tests in sync.

## Delivery boundary

This change set started as the design package only: plugin design doc, this
plan, and its work orders. Production code, commits, pushes, and PR
publication required a separate explicit request, which was given; the
implementation now ships on this branch and the work-order statuses below
record what was delivered.
