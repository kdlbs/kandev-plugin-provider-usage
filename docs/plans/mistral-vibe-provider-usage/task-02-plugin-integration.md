---
id: "02-plugin-integration"
title: "Plugin, discovery, codexbar exclusion, and agent-tool projection"
status: implemented
wave: 2
depends_on: ["01-credential-billing"]
plan: "plan.md"
requirements:
  - REQ-COSTS-MISTRAL-VIBE-003
acceptance_criteria:
  - AC-COSTS-MISTRAL-VIBE-003.2
system_design:
  - ../../../../kandev/docs/specs/costs/system-design/mistral-vibe-usage.md
---

# Task 02: Plugin, discovery, codexbar exclusion, and agent-tool projection

## Summary

Wire the Mistral reading into the plugin beside Augment in both normal and
degraded collection paths, exclude Mistral from the codexbar provider list,
and project the provider windows through discovery, settings, and the agent
tool with independent labels and `Scoped` flags.

## In scope

- `server/plugin.go`: append the Mistral reading beside Augment in both
  collection paths; other providers continue polling when Mistral fails.
- `server/codexbar.go`: exclude Mistral from the codexbar provider list.
- `server/discovery.go`, `server/agent_tool.go`: provider matching, discovery,
  and agent-tool projection.
- `manifest.yaml` updated together with any agent-tool schema addition, plus
  its tests.
- Focused Go tests.

## Out of scope

- UI rendering and previews (Task 03).
- Credential resolver or billing adapter changes (Task 01).
- Core repository changes.

## Acceptance

- When the response contains an API budget, the projection shows it as a
  separate scoped window and never merges it with the Vibe Code window or its
  peak utilization (AC-COSTS-MISTRAL-VIBE-003.2).
- The Mistral reading appears in normal and degraded collection paths and is
  absent from the codexbar provider list.
- A Mistral failure does not block other providers' polling.
- `manifest.yaml` and agent-tool schema tests agree.

## Verification

```bash
go test ./server/...
make test
make sdk-check
```

## Files likely touched

- `server/plugin.go`, `server/codexbar.go`, `server/discovery.go`,
  `server/agent_tool.go`, and focused tests.
- `manifest.yaml` if the agent-tool schema gains a field.

## Dependencies

- Task 01 (resolver and adapter).

## TDD sequence

1. RED: plugin collection test asserting Mistral appears beside Augment in
   both paths and not in the codexbar list; watch it fail.
2. GREEN: wiring.
3. RED: agent-tool projection test for separate Vibe Code and API windows with
   `Scoped` flags.
4. GREEN: projection.
5. RED: Mistral failure does not block other providers.
6. GREEN: isolation. Refactor only with tests green.

## Risks

- Window labels and `Scoped` flags must keep API utilization out of the Vibe
  Code peak.
- Schema additions must keep `manifest.yaml` and its tests in sync.
