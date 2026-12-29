# Changelog

## [0.32.0] - 2026-12-29

### Changed

- Show rings or percentages for several usage limits (#67) (d34e97d)


## [0.31.0] - 2026-12-29

### Changed

- Refine provider usage controls and defaults (#66) (53af942)


## [0.30.0] - 2026-12-28

### Changed

- Improve provider usage popover layout, reordering, and limit ordering (#65) (7eb46b2)


## [0.29.0] - 2026-12-28

### Changed

- feat: check extra providers without replacing automatic detection (#64) (112a7ae)
- fix!: require sign-in on every usage webhook (#63) (7fd76dd)
- fix: tell agents when any provider's quota is really exhausted (#62) (5ac1771)


## [0.28.0] - 2026-12-28

### Changed

- feat: Mistral Vibe provider usage collector (read-only) (#54) (c66dc3e)
- feat!: match a session's provider by its agent ID (#61) (36d231f)
- feat: follow the focused session's provider (#60) (65a10c3)
- feat: add omp as a usage provider (#55) (85f4c91)


## [0.27.0] - 2026-12-28

### Changed

- feat: show prepaid balances of providers that can also report a quota (#59) (ccf844c)
- feat: show account balances as amounts (#56) (d386fbd)


## [0.26.0] - 2026-12-27

### Changed

- feat: expose provider usage across MCP contexts (#37) (50bf354)


## [0.25.0] - 2026-12-27

### Changed

- Bump CodexBar to 0.88.3 for Grok usage (#58) (5dcd942)


## [0.24.0] - 2026-12-26

### Changed

- Show refresh progress in provider usage (#57) (723287c)


## [0.23.0] - 2026-12-19

### Changed

- Switch OpenCode v2 OAuth accounts from Provider Usage (#53) (bfba6a7)


## [Unreleased]

### Changed

- The `session`, `overview`, `status` and `update` webhooks now need a signed-in Kandev user, like the others. A script that calls them without signing in stops working, unless it sends a Kandev personal access token.
- Require Kandev 0.111.0 or later, and match the provider of a built-in agent's session by its agent ID instead of its names.
- Update managed CodexBar downloads to 0.88.3 (including Win-CodexBar) so Grok quota can be read from the Grok CLI `usage` command when the billing RPC is unavailable.

### Added

- Optionally show the provider of the agent session you have open. Off by default.
- omp as a provider: its card lists the limits of every account signed in to the omp CLI. This provider is off by default.
- Choose which providers to show from one dropdown in Shared settings.
- Optionally read Mistral usage with the Vibe CLI's login: Vibe Code plan and API budget windows. Off by default.
- Switch shared OpenCode v2 OAuth accounts from the usage panel or settings and refresh subscription limits. This option is off by default.
- Show account balances, such as DeepSeek's, as an amount instead of a usage bar. Set **Account balances** to **Usage bar** to keep the bar.
- Show the prepaid balance of more providers, such as OpenRouter, Venice and OpenCode Zen, when they report no quota or key limit.
- Check more providers, such as DeepSeek, without replacing automatic detection. Enter them in **Shared settings → Advanced → Also check these providers**.
- Widen the usage panel to fit every provider tab, and drag provider tabs (or use <kbd>Alt</kbd>+<kbd>←</kbd>/<kbd>→</kbd>) to save a preferred order.
- Show shorter quota windows first (such as 5-hour before weekly/monthly) for every provider, including Antigravity.

### Changed

- The agent tool reports a provider with an account balance as available or exhausted, without a usage percentage.

### Fixed

- Stop telling agents that a quota is exhausted after its reset time has passed, or when only Claude's Sonnet or Opus limit is reached.
- Tell agents when an exhausted quota is usable again, instead of when its first limit resets. When a reached limit has no known reset time, no time is given.

## [0.22.0] - 2026-12-17

### Changed

- Support OpenCode Go account switches via auth.json (#52) (b71621f)


## [0.21.0] - 2026-12-17

### Changed

- feat: show remaining Codex credits in provider usage (#51) (f4cc9da)


## [0.20.0] - 2026-12-15

### Changed

- Show percentages for three or more providers and move refresh to the footer (#50) (41f008f)


## [0.19.2] - 2026-12-07

### Changed

- fix: retain the last Antigravity usage percentage (#49) (f3e66d0)


## [0.19.1] - 2026-12-06

### Changed

- fix: mark partial Antigravity quota reports (#48) (0ade062)


## [0.19.0] - 2026-12-06

### Changed

- fix(settings): prioritize rescanning empty provider usage (#47) (9d8a9de)


## [0.18.0] - 2026-11-30

### Changed

- fix: unify provider usage percentages and restore tab labels (#45) (277aba5)


## [0.17.0] - 2026-11-30

### Changed

- fix: restore provider usage toolbar percentages (#44) (69fd108)


## [0.16.0] - 2026-11-30

### Changed

- Simplify Antigravity subscription usage (#43) (fbb5d75)


## [0.15.1] - 2026-11-25

### Changed

- Fix provider usage controls and tab overflow (#42) (f84b4a3)


## [0.15.0] - 2026-11-25

### Changed

- Add Devin account quotas to Provider Usage (#41) (fe990bf)


## [0.14.0] - 2026-11-24

### Changed

- Add percentage labels for provider tabs (#40) (1c9a260)


## [0.13.0] - 2026-11-20

### Changed

- fix: end the codexbar process tree so Windows timeouts leave no orphan conhost (#39) (37832f8)
- chore: migrate provider usage to public plugin SDK v0.1.0 (#38) (fba546a)


## [0.12.0] - 2026-11-03

### Changed

- Improve provider tabs, Antigravity support, and Copilot credits (#36) (278aee4)
- feat: expose cached provider usage to agents (#29) (2ea7e61)
- chore(deps): bump google.golang.org/grpc from 1.83.1 to 1.83.2 (#21) (6810b9b)


## [0.11.0] - 2026-11-03

### Changed

- Fix Cursor team authentication and Copilot setup guidance (#35) (86ae157)


## [0.10.1] - 2026-11-03

### Fixed

- Read encrypted macOS Cursor Desktop sessions through optional, noninteractive Safe Storage access.
- Preserve selected-team boundaries and permit explicit account-mode recovery after team lookup errors.
- Show Copilot authorization commands for the effective CLI, with upgrade guidance for unsupported versions.
- Update managed macOS/Linux CodexBar to 0.83.0 with verified official asset checksums.

## [0.10.0] - 2026-10-05

### Changed

- feat: use host Action for provider usage topbar (#30) (66269a7)


## [0.9.5] - 2026-09-30

### Changed

- Include release archive hashes in checksums (#33) (623c0d0)


## [0.9.4] - 2026-09-30

### Changed

- Show Codex reserve and deficit percentages (#32) (574e3f8)


## [0.9.3] - 2026-09-17

### Changed

- Use Cursor Agent CLI authentication (#28) (3615180)


## [0.9.2] - 2026-09-17

### Changed

- Keep Cursor usage available without CodexBar (#27) (698b31d)


## [0.9.1] - 2026-09-16

### Changed

- Fix Cursor team usage and improve pace details (#26) (2ce5529)


## [0.9.0] - 2026-09-16

### Changed

- Add provider settings, named Cursor teams, and detailed usage (#25) (39a6f8d)
- feat: add managed CodexBar CLI updates (6412dbc)


## [0.8.0] - 2026-09-14

### Changed

- feat: show provider usage in the shared top bar (#23) (c3838f1)


## [0.7.0] - 2026-09-09

### Changed

- feat: show Codex manual reset credits (#22) (3b48b18)


## [0.6.0] - 2026-09-08

### Changed

- feat: download the codexbar CLI on Windows too, so nothing has to be installed by hand (#20) (b06482a)


## [0.5.0] - 2026-08-31

### Changed

- fix: accept the Win-CodexBar CLI's JSON, and stop one failed provider discarding the whole report (#18) (f073405)


## [0.4.1] - 2026-08-17

### Changed

- Use static CodexBar builds on Linux (#17) (b663356)


## [0.4.0] - 2026-08-16

### Changed

- feat: explain codexbar install failures in plugin settings (#14) (2cba93f)


## [0.3.1] - 2026-08-07

### Changed

- fix: use real opencode brand mark for provider icon (#13) (54966f0)


## [0.3.0] - 2026-08-07

### Changed

- feat: support opencode via codexbar opencodego provider (#12) (eaada7e)


## [0.2.9] - 2026-08-01

### Changed

- chore(security): bump x/net & x/text, pin CI actions to commit SHA (#11) (ab2d5e6)


## [0.2.8] - 2026-08-01

### Changed

- fix: align provider usage topbar control (#10) (a2e20b6)


## [0.2.7] - 2026-07-28

### Changed

- ci: consolidate release workflow (365bde9)
- ci: publish releases directly from actions (6656eb1)
- ci: add release preparation workflow (4e81b53)
- fix: select provider tabs only on click (c7013e0)

