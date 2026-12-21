# Mistral Vibe provider-usage states (ASCII previews)

Task 03 evidence for `docs/plans/mistral-vibe-provider-usage`. These are
ASCII renderings of the packaged UI states produced by `ui/bundle.js`
(`settingsConnection`, `providerWindows`, `cleanWindow`) against the recorded
billing fixtures in `server/mistral_test.go` — not pixel captures. The
repository's PNG gallery convention needs a live instance; these previews pin
the text content and layout order until such captures exist. No credential
value appears in any state.

Fixture reading: plan `vibe-pro`, Vibe Code window 15.00 of 40.00 EUR (37.5%,
resets 2027-01-01, PAYG off), scoped API window 10.00 of 100.00 EUR (10%,
resets 2027-01-01, PAYG on).

Rendering notes: reset lines render as a relative countdown from `reset_at`
(`fmtReset`: "resets in Xd Yh"), so the digits depend on render time; the
window label is the plain label ("API") and the scoped marker is the separate
"Scoped to a separate allowance" note line, rendered for Mistral windows only.

## Connected — desktop

```
Provider usage                                          [Refresh usage]

› [Mv] Mistral Vibe  [Connected]                          vibe-pro
       billing · Updated just now
       Vibe Code                                   37% used
       ██████████████░░░░░░░░░░░░░░░░░░░░░░░░░░
       15.00 of 40.00 EUR · PAYG off        resets in 10d 4h
       API                                 10% used
       ███░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
       10.00 of 100.00 EUR · PAYG on       resets in 10d 4h
       Scoped to a separate allowance
```

## Connected — phone (390px stack)

```
Provider usage                              [Refresh]

› [Mv] Mistral Vibe [Connected]
  vibe-pro · Updated just now

  Vibe Code                            37% used
  ██████████████░░░░░░░░░░░░░░░░░░░░░
  15.00 of 40.00 EUR · PAYG off
  resets in 10d 4h

  API                                  10% used
  ███░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
  10.00 of 100.00 EUR · PAYG on
  resets in 10d 4h
  Scoped to a separate allowance
```

The phone layout stacks the same windows with the same amounts, reset times,
currency, and PAYG text as desktop (AC-COSTS-MISTRAL-VIBE-003.5); only the
arrangement changes.

## Re-login required — desktop and phone

```
› [Mv] Mistral Vibe  [Sign-in needed]                    Check your
       Vibe login expired; re-login required             Mistral Vibe sign-in
       Sign in with `vibe login` on the machine running
       Kandev — this plugin reuses that login read-only.
       Then refresh usage.
```

Rendered from failure `{code: "not_configured", message: "Vibe login expired;
re-login required (`vibe login`)`}` — the generic sign-in regex matches
"expired"/"log.in", and the mistral hint branch supplies the `vibe login`
guidance. No credential material is present.

## Unavailable (billing failure) — desktop and phone

```
› [Mv] Mistral Vibe  [Unavailable]                       Usage could not be
       mistral: /v1/billing/budget: HTTP 500              read
       Refresh usage to retry. Check Connection details
       for service, network, or source errors.
```

Rendered from failure `{code: "provider_unavailable", ...}`. Distinct from the
sign-in state by label, tone, and hint. A preserved earlier reading would
additionally show "Refresh failed · Showing earlier usage" with the stale
marker following the existing freshness policy.

## Setup required (operator enabled mistral, no login)

```
› [Mv] Mistral Vibe  [Sign-in needed]
       no Vibe login found; sign in with `vibe login`
       Sign in with `vibe login` on the machine running
       Kandev — this plugin reuses that login read-only.
```

Without an explicit operator opt-in and without any Vibe login, the provider
stays silent instead of nagging (see `appendMistral`).
