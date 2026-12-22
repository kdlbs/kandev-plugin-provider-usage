---
id: "03-ui-previews"
title: "UI settings, labels, connection states, and previews"
status: implemented
wave: 3
depends_on: ["02-plugin-integration"]
plan: "plan.md"
requirements:
  - REQ-COSTS-MISTRAL-VIBE-003
acceptance_criteria:
  - AC-COSTS-MISTRAL-VIBE-003.1
  - AC-COSTS-MISTRAL-VIBE-003.5
system_design:
  - ../../../../kandev/docs/specs/costs/system-design/mistral-vibe-usage.md
---

# Task 03: UI settings, labels, connection states, and previews

## Summary

Expose Mistral Vibe in the UI: provider label, icon, settings entry,
connection state (connected, re-login required, unavailable, stale), and
separate Vibe Code and API window display on desktop and phone layouts.
Include ASCII desktop and phone previews of the required states, consistent
with the repository's `docs/screenshots/` evidence convention.

## In scope

- `ui/bundle.js`: settings, labels, icon, connection state rendering, and
  window display.
- UI tests under `test/*.test.mjs`.
- ASCII desktop and phone previews for at least: connected (Vibe Code window
  with used/allowance, percentage, reset, EUR currency, PAYG off, plus the
  separate scoped API window), re-login required, and unavailable with stale
  marker where applicable.

## Out of scope

- Plugin wiring and projection (Task 02).
- Credential resolver or billing adapter changes (Task 01).
- Core repository changes.

## Acceptance

- When the Mistral billing API is reachable, the view shows the Vibe Code
  monthly used amount, total allowance, utilization percentage, reset time,
  currency, and pay-as-you-go state (AC-COSTS-MISTRAL-VIBE-003.1).
- Desktop and phone layouts expose the same amounts, reset information, and
  failure states through accessible controls (AC-COSTS-MISTRAL-VIBE-003.5).
- No credential value appears in the UI; failure states render distinctly from
  connected states.

## Verification

```bash
node --test test/*.test.mjs
node --check ui/bundle.js
make check-format
make test
```

## Files likely touched

- `ui/bundle.js` and UI tests under `test/`.
- Optionally `docs/screenshots/` captures following the repository convention.

## Dependencies

- Task 02 (plugin wiring and projection).

## TDD sequence

1. RED: UI test for provider label and connection state rendering; watch it
   fail.
2. GREEN: rendering.
3. RED: test that Vibe Code and API windows render as separate entries with
   reset and currency.
4. GREEN: window rendering.
5. RED: phone layout exposes the same amounts and failure states.
6. GREEN: responsive rendering. Refactor only with tests green.

## Risks

- Desktop and phone layouts must not diverge on amounts or failure states.
- Stale markers must follow the existing freshness policy rather than
  inventing a new one.
