# kandev-provider-usage

A [kandev](https://github.com/kdlbs/kandev) plugin that shows **subscription
utilization** for your agent providers — how much of each rate-limit window
(5-hour / weekly / monthly …) is used, with reset times — in the shared page-wide
and session top bars and, when enabled, Kandev's global status bar. Data comes from the
[codexbar](https://github.com/steipete/codexbar) CLI (covers ~60 providers:
Claude, Codex/OpenAI, Antigravity, Copilot, Cursor, Devin, Grok, OpenCode, …),
plus Augment's own Analytics API and, when you turn them on, the Mistral billing
API with your existing Vibe login and the omp CLI's `omp usage`.

## Screenshots

**Settings → Plugins → Provider Usage** groups the providers detected on the
Kandev host. Each section shows its connection, plan or team, and percentage
used. Expand it for quota/reset details and its configuration controls.

![Installed provider settings with usage summaries, quota resets and connection guidance](docs/screenshots/installed-provider-settings-rich-desktop.png)

<details>
<summary>Augment settings and phone layout</summary>

Augment keeps its API token, account email, budget and plan unit alongside
monthly consumption:

![Installed Augment settings in the light theme](docs/screenshots/installed-provider-settings-rich-augment.png)

The same provider sections adapt to the phone layout:

<img src="docs/screenshots/installed-provider-settings-rich-mobile.png" alt="Provider settings on a phone, with Codex quotas and Cursor's selected team" width="390">

</details>

These settings captures show version 0.8.2 installed in an isolated Kandev
instance, using synthetic accounts and usage. See the
[screenshot gallery and verification notes](docs/screenshots/README.md).

A button in the shared top bar (`main-top-bar` slot) and the chat top bar
(`chat-top-bar` slot) shows the selected provider. An earlier layout appears below.

![Top-bar pill](https://raw.githubusercontent.com/kdlbs/kandev-plugin-provider-usage/0cbed6cfb38b0e642a26158392b71f44170e686d/topbar-pill.png)

Hover over the button to open the usage panel. Select a provider by name.
The browser saves your selection. If that provider is unavailable, the panel
shows the first available provider.

![Provider panel — Claude](https://raw.githubusercontent.com/kdlbs/kandev-plugin-provider-usage/0cbed6cfb38b0e642a26158392b71f44170e686d/panel-claude.png)

Augment shows month-to-date consumption against a budget, plus average/day and
a projected month-end total:

![Provider panel — Augment](https://raw.githubusercontent.com/kdlbs/kandev-plugin-provider-usage/0cbed6cfb38b0e642a26158392b71f44170e686d/panel-augment.png)

## What it does

### MCP agent tool

The plugin exposes the read-only MCP tool
`kandev_kandev_provider_usage_get_provider_usage` on Kanban, Office, approved
automation, bound phase-2 coordinator, and external MCP surfaces. The declaration
uses `invocation_scope: instance`, so the tool works without a task identity.
The tool returns the shared background snapshot for the Kandev instance.
Usage is not scoped to individual users. Kandev supplies the workspace identity
when the invocation has a workspace. Callers cannot select a workspace, account,
session, or credential.

External MCP calls carry no task, session, or workspace identity, so their
`scope.invocation_workspace_id` is the empty string. Automation calls need the
existing saved approval for this tool. Coordinator calls need the conversation's
exact version-2 plugin binding. Configuration surfaces never receive the tool.

The declaration requires Kandev 0.111.0 or later. The manifest sets
`min_kandev_version: "0.111.0"` to prevent installation on older hosts.

Calls never run codexbar or contact provider APIs. They return cached telemetry
with generation time, age, and a stale flag (at twice the configured polling
interval); before the first poll, the tool returns a well-formed partial
response. Availability values distinguish available, quota exhaustion, stale
telemetry, unavailable providers, missing configuration, unsupported providers,
and unknown errors. The structured result contains only normalized metadata and
never raw provider errors, account identifiers, or credentials.

A limit counts as reached until its reset time passes. A provider is
`quota_exhausted` while a limit on the whole account is reached. Narrower limits,
such as Claude's Sonnet or Opus limit, only add a warning. `reason.reset_at` is
when the last of the reached account limits resets. It is left out when one of
them has no known reset time. An outdated reading is `telemetry_stale`, whatever
it says about limits.

Providers with a recognized account balance have no usage windows in the result.
Their availability is `available`, or `quota_exhausted` when the balance is empty
or cannot be used. The amount itself is not included.

For coordinators and external clients, use a polling interval at least as long
as the configured interval. For a fresh provider read, use the UI Refresh action.

- **Provider settings**: one section per detected provider, with connection
  status, plan/team and usage summaries, quota resets, source and freshness.
  Local discovery loads independently of remote usage, so slow providers do
  not block configuration. Pause each provider with **Show usage**, select a
  named Cursor team, or configure Augment in its own section.
- Both top bars show the selected provider's icon and percent used when quota
  data is available. The button changes color at the warning threshold.
  Hosts with `host.ui.Action` use that control. Older hosts use
  `host.ui.Button`. Right-click the desktop toolbar button and choose **Plugin
  settings** to open Provider Usage settings.
- **Top bar usage** (`display_top_bar_mode`) can show more than the highest
  limit. **Rings** draws the shorter limit, such as 5-hour, as the outer ring and
  the longer one, such as weekly, as the inner ring. **Percentages** labels each
  limit, for example `5h 80%  wk 28%`. **Rings and percentages** shows both.
  Each limit turns amber and coral at the warning thresholds on its own. In the
  ring modes, a dot beside the limit's name in the usage panel shows its color.
  - A provider with one limit gets one ring. It is gray when the limit has no
    known time window, as for Cursor and Copilot.
  - Rings show at most two limits and percentages at most three: always the
    shortest, then the most used of the others.
  - For Antigravity and omp, the limits belong to the most used quota group or
    account.
  - Limits for one model or feature stay in the usage panel. Prepaid balances
    still show the amount.
- The usage panel widens to fit every provider tab, wrapping only when the
  viewport is too narrow. Drag a provider tab to reorder it (or use
  <kbd>Alt</kbd>+<kbd>←</kbd>/<kbd>→</kbd>), and the browser remembers the order.
  Quota windows are listed shortest first for every provider.
- On a phone, open the listing menu. Tap the provider button to expand usage.
  Provider tabs and **Refresh** have touch targets of at least 44 px.
- **Global status display (opt-in)**: `display_status_bar_mode` chooses `off`
  (default), `percentage`, `meter`, or `both`. The contribution in
  `app-status-bar-right` shows usage in the 24 px status bar and phone Status
  drawer. It shows the selected provider by default. Settings can specify
  several providers or all providers. Hover over the bar to open the usage panel.
- **Follow the active session** is on by default. The top bar and status bar show
  the provider of the agent session you have open. Set `display_follow_session`
  to `off` to use your saved provider. Built-in agents are matched by their
  agent ID. For other agents the provider comes from the agent's name, then the
  profile name, then the model. A tab you pick stays until you switch sessions.
  When the session's provider is unknown or has no usage, your saved provider
  stays.
- The Action migration covers the single selected-provider top-bar trigger.
  The optional status bar stays a read-only multi-provider strip with reset
  details and a phone drawer. The trigger continues to open the existing
  provider panel; its rich content is not rendered inside the Action.
- Each provider's panel shows its rate-limit windows as thin bars (calm indigo
  normally, warming to amber/coral only when high — never a hard red), a
  reset countdown, plan/source badges, and codexbar's pace summary
  ("48% in reserve"). Copilot labels its primary window Premium interactions;
  when CodexBar omits pace but supplies its monthly reset, the plugin derives
  reserve or deficit against linear calendar-month consumption.
- **Codex pace**: each quota shows "X% in reserve", "X% in deficit", or
  "On pace". When CodexBar omits the summary, the plugin compares percentage
  used with percentage of the reported window elapsed at the usage snapshot.
  Reserve means usage is below that pace; deficit means it is above.
  This is distinct from the quota remaining. The phone Status drawer shows
  pace for its displayed quota, too. Derived pace stays hidden when the
  usage percentage, duration, or reset is unknown, the window has expired,
  or less than 3% has elapsed. Scoped extra quotas use their own window data.
- **Cursor details**: Total, Auto and API usage show the percentage used, with
  bars that fill as usage increases, reset times and extra spend.
  The backend supplements CodexBar with Cursor's dashboard endpoints,
  including Enterprise request allowances and personal spending
  caps. Missing metrics say "Not reported"; a failed optional lookup keeps
  the available quota visible. Shared team spend is explicitly labelled.
  When Cursor reports only `overallSpendCents`, it is shown as Total spend
  rather than being mislabeled as on-demand Extra Usage. Token-based Enterprise
  teams also show total spend against the effective member limit as a usage bar,
  with reserve or deficit calculated from the team's reported billing cycle.
- **Codex credits remaining** shows the purchased balance in the provider
  popover when CodexBar reports an amount. A confirmed zero stays visible.
  Win-CodexBar's legacy credit output can confirm positive balances only.
- **Account balances**: providers paid from a prepaid balance show the amount
  left, such as `$6.14`, instead of a percentage bar. The panel and provider
  settings also list the breakdown CodexBar reports, such as paid and granted
  credit. An empty or unusable balance is marked in red. Set **Account
  balances** to **Usage bar** to keep CodexBar's percentage bar. The amount is
  still shown when CodexBar reports no percentage, or 0% for an empty balance.
  Supported in money: DeepSeek, Moonshot, DeepInfra, Atlas Cloud, fal, FLORA,
  Linkup, LithosAI, Parallel, Sail Research, SiliconFlow, Vercel AI Gateway and
  X API. Supported in points or credits: Poe, Charm Hyper, Sofya, TinyApi, Lumo,
  Tripo, Meshy and Higgsfield. SiliconFlow, Lumo, Tripo, Meshy and Higgsfield
  need a newer CodexBar than 0.83.0; the managed download includes them.
  Some providers can report a balance or a quota. OpenRouter, Venice, OpenCode
  Zen, Neuralwatt, Morse, Xiaomi MiMo, Soniox and abliteration.ai show the
  balance unless they report a key limit, allowance, budget or plan quota, which
  is shown instead. xAI, Replicate, Claude Platform and BigModel (z.ai in China)
  do the same, but never show a zero balance as empty, because they can also bill
  by invoice or plan. ai& reports only that its credits have run out. On Windows,
  only OpenRouter, Venice and ai& from this group are supported.
  A balance in a format the plugin does not recognize keeps CodexBar's display.
  The supported providers are not polled by default. To check them, enter their
  names, such as `deepseek, openrouter`, in **Shared settings → Advanced → Also
  check these providers**, and set up each one in CodexBar, for example with its
  API key. A provider that is not set up shows as unavailable in its section.
- **Codex manual resets**: the provider panel and phone Status drawer show
  available reset credits separately from the scheduled quota countdowns.
  A compact summary shows the available count and nearest expiry. Click, tap,
  or use the keyboard to expand the inventory, sorted soonest first, with
  calendar dates and exact local timestamps. Redeemed, expired, and
  unknown-status credits are excluded. Credits without an expiry show
  "Expiry not reported". Count-only reports stay count-only; Win-CodexBar
  supplies a summary and the next expiry.
  Missing reset data leaves the section hidden, while a reported zero is shown
  as zero. This is display-only; the plugin does not redeem credits.
- **Antigravity** replaces Gemini in the default provider list. Local discovery
  detects `agy`, Antigravity ACP, and the desktop app. Usage comes from CodexBar's
  Antigravity provider, with automatic selection of the signed-in CLI source.
  The panel groups limits under Gemini and Claude + GPT. Each group shows the
  percentage used for each reported weekly and five-hour limit. Older sources
  can report one shared balance for a group. **Models included** lists the names
  that CodexBar supplies.
  Explicit Gemini provider settings remain available for enterprise and API-key accounts.
- **Devin** shows its daily and weekly account quotas. Devin sessions use Devin's
  quota even when the session runs a Claude, GPT, or Fusion model. The default
  provider list includes Devin when its CLI, CodexBar setup, or supported
  environment credentials are detected.
- **Copilot AI credits** show exact consumption, such as `3,313 / 25,000 AI credits`,
  in the provider panel, Settings, and the phone Status drawer.
  The plugin reads numeric credit counters from CodexBar without estimates from rounded percentages.
  The total comes from CodexBar. The optional **Copilot → Included AI credits** setting
  fills a missing total, including for providers fetched on demand.
  Without a total, the plugin shows only consumed credits. The configured allowance controls
  the display and does not change a GitHub billing limit. Existing quota percentages remain independent.
- **Provider tabs** fade at edges with hidden tabs. The horizontal scrollbar
  appears on hover or keyboard focus without a change in row height.
- **Augment** is a special case: codexbar can't read it off macOS, so it's
  fetched directly from Augment's Analytics API. Shows month-to-date
  consumption as a used-of-budget bar (defaulting to a 2.5M-credit budget for
  credit plans so it always renders a bar), plus average-per-day and a
  projected month-end total.
- **Mistral** comes from CodexBar: add `mistral` to `codexbar_providers`, with
  every other provider you want. If you sign in with the Vibe CLI, you can also
  turn on **Mistral: use Vibe login** (`mistral_vibe_enabled`, off by default).
  The plugin then reuses that login (environment, keyring, `$VIBE_HOME/.env`, or
  OIDC tokens, never written or refreshed) and reads the Vibe Code plan window
  and the separate API budget from Mistral's billing API. There is only ever one
  Mistral card: the Vibe reading wins, and CodexBar's is shown when Vibe cannot
  be read.
- **A background poller** refreshes a single snapshot of every provider every
  few minutes (configurable); the pill and panel reuse it without running a
  provider command on every hover. The first usage request after startup can
  wait for the initial poll; settings remain usable while it runs. An explicit
  **Refresh** rebuilds the snapshot. Providers outside the polled list, including
  legacy Gemini sessions, use a separate session cache. A new background snapshot
  invalidates that cache, including after a failed poll. Empty results stay empty;
  they do not become provider failures in Settings or the agent tool.
  Each refresh tries CodexBar's fast `oauth` source first, then uses its
  automatic source when OAuth has no usage. Antigravity and Devin use automatic
  source selection directly; the `all` sweep remains a single automatic-source call.
- **Local sign-in**: OAuth providers reuse credentials on the machine running
  Kandev (`~/.claude`, `~/.codex`, …). Cursor can use its Desktop session,
  Cursor Agent CLI login, or a configured dashboard cookie; Augment uses an
  Analytics token.

## codexbar distribution

codexbar ships per-platform release binaries (no npm/npx). The plugin resolves
the CLI in this order:

1. the **codexbar command** you set in Settings (a path, e.g.
   `/usr/local/bin/codexbar`);
2. a `codexbar` binary on `PATH`;
3. otherwise it **downloads a pinned build once**, verifies it against a
   bundled SHA-256, and caches it under `~/.config/kandev-provider-usage`.
   Linux uses upstream's fully static musl builds so it does not depend on the
   host's glibc version. macOS uses the native builds.

Upstream codexbar publishes no Windows CLI. Windows instead downloads the CLI
from [Win-CodexBar](https://github.com/nesszer/Win-CodexBar), a third-party port
that publishes a compatible `codexbar-cli.exe`; it is pinned and SHA-256 verified
the same way, and versioned separately because that port cuts its own releases.
The CLI ZIP is currently unsigned, so the pinned checksum does not replace code
signing or the need to trust the release publisher.
Nothing has to be installed by hand on any platform.

To update a managed CLI:

1. Open **Settings → Plugins → Provider Usage**.
2. Expand **Shared settings → Advanced** and click **Update CodexBar**.
3. Wait for the version and success message to appear (up to two minutes).

This explicitly opts into the latest stable release from the platform's release
repository. The plugin verifies the archive against GitHub's SHA-256 asset digest
and checks `--version` before selecting it. The selected version persists across
plugin restarts; normal refreshes reuse it without checking GitHub. The original
pinned build remains the default until you update. Previous binaries stay on disk,
and a failed download, verification, startup check, or selection write keeps the
previous version selected. **Re-check** refreshes status and usage; it does not
upgrade the CLI.

For a CLI configured in settings or found on `PATH`, update it with its existing
installation method. The plugin does not replace externally managed binaries.

When that fails, **Shared settings → Advanced → Usage connection**
shows which of those three paths was tried, the raw
cause (including the failed command's first stderr line), and a hint naming the
fix — no outbound access to github.com, a checksum mismatch, an unwritable
cache directory, an unsupported platform, or a configured path that isn't
executable. The download is retried on every refresh, so a transient failure
clears itself on the next poll or on **re-check**.

## Settings

**Settings → Plugins → Provider Usage** shows one expandable section per detected
provider. Detection uses installed CLIs/apps, local credential files, configured
connections and successful usage scans. A failed speculative probe does not add
a section. Installed providers with an expired login remain visible with their
connection error. A local-only scan renders the configuration independently of
remote usage checks, including after a plugin restart. **Rescan** updates the
local provider list without running usage commands or discarding your edits;
**Refresh usage** checks provider usage in the background. Slow or unavailable
providers do not prevent editing and saving settings.

Collapsed sections show the connection status, plan, selected team when relevant,
and a summary of the highest overall quota with a bar that grows as usage rises.
Expanded sections show each reported quota and reset time, the data source and
freshness, plus setup guidance and expandable diagnostics for unavailable usage.
Each section retains its **Show usage** switch and provider controls. Cursor's
named team picker and session cookie live inside **Cursor**. Augment's token,
email, budget and plan unit live inside **Augment**, when detected or configured.
Copilot requires separate CodexBar authorization, described below. Paused connections
retain their section so they can be enabled again.

Devin's quota connection is managed in CodexBar. On macOS, sign in to Devin in a
supported Chromium browser and open the organization's **Usage & Limits** page;
CodexBar imports the browser session. CodexBar's browser import is macOS-only.
On Linux, configure manual Devin authentication in the CodexBar configuration
used by Kandev. Set `cookieSource` to `manual` even when the token comes from
`DEVIN_BEARER_TOKEN` or `DEVIN_AUTHORIZATION`. You can omit `cookieHeader` when
you use one of those environment variables. Set the organization in
`workspaceID`, `DEVIN_ORGANIZATION`, or `DEVIN_ORG`. The plugin resolves that
CodexBar configuration through `CODEXBAR_CONFIG`, XDG, or the legacy location.

On Windows, the pinned [Win-CodexBar v0.56.8 Devin adapter](https://github.com/nesszer/Win-CodexBar/blob/v0.56.8/rust/src/providers/devin/mod.rs)
accepts a bearer token from `DEVIN_BEARER_TOKEN` or `DEVIN_API_KEY` and
requires `DEVIN_ORG` for the organization ID. The pinned [`usage` command](https://github.com/nesszer/Win-CodexBar/blob/v0.56.8/rust/src/cli/usage.rs)
does not pass the `workspace_id` provider extra to the adapter. Configure these
for the same Windows user and environment that runs Kandev. Setup details for
upstream CodexBar are in its [Devin provider guide](https://github.com/steipete/CodexBar/blob/v0.83.0/docs/devin.md).

**Shared settings → Providers shown** is a dropdown that filters every detected
provider from one place. Clearing a provider has the same effect as turning off
its **Show usage** switch: it is paused for all users and leaves every panel.

**Shared settings** also holds the refresh interval and status-bar presentation.
Expand **Status bar providers** to choose the selected provider, several named
providers, or all providers. An empty setting follows the selected provider.
Existing selections remain editable even when a provider is not detected.
Its **Advanced** disclosure contains usage color thresholds, **Also check these
providers**, the CLI path and CodexBar maintenance. **Save settings** applies
edited fields while preserving other provider settings and masked credentials.
**Discard changes** restores the saved values. The team picker has its own
**Save team** action.

Configuration keys (retained for compatibility with existing installations):

| Key                       | Meaning                                                                                                     |
| -------------------------- | ------------------------------------------------------------------------------------------------------------ |
| `augment_api_token`        | Augment Analytics service-account token (stored as a secret — masked in the UI). Enables the Augment card. Create one at [app.augmentcode.com/settings/personal-api-tokens](https://app.augmentcode.com/settings/personal-api-tokens). |
| `augment_email`             | Your Augment org email, used to filter Analytics to your usage.                                             |
| `augment_monthly_budget`    | Budget for the used-of-budget %. Empty = a per-user Analytics override, else a 2,500,000-credit default.   |
| `augment_resource`          | `credits` (default) or `usd` — which metric your Augment plan bills.                                        |
| `cursor_cookie_header`      | Optional Cursor dashboard Cookie request header, stored as a secret. Overrides automatic Desktop and Agent CLI authentication; must match the account shown by CodexBar. Useful for a remote Kandev host. |
| `cursor_agent_keychain`     | `off` (default) or `on`. On macOS, opt in to reading the access token saved by `agent login`; Keychain may ask once. Linux and Windows Agent auth files are read automatically. |
| `cursor_desktop_keychain`   | `off` (default) or `on`. On macOS, permit noninteractive access to `Cursor Safe Storage` / `Cursor` for encrypted Desktop sessions. This setting is independent of Agent CLI Keychain. |
| `codexbar_command`          | Explicit codexbar command. Empty = auto-detect / auto-download.                                             |
| `codexbar_poll_minutes`     | Background refresh interval (default 5, minimum 1).                                                          |
| `codexbar_providers`        | Comma-separated provider ids to poll. Empty = curated local-credential set, plus Devin when its CLI, CodexBar setup, or supported environment credentials are detected; `"all"` = full sweep (slower).  |
| `codexbar_extra_providers`  | **Also check these providers**: comma-separated provider ids, such as `deepseek, openrouter`, polled in addition to `codexbar_providers` or, when that is empty, the automatic set. `"all"` = full sweep. Empty by default. **Show usage** can still pause them. |
| `opencodego_login` | `auto` (default), `v2_oauth` for shared OAuth switching, or `auth_json` for OpenCode v1 usage. |
| `disabled_providers`        | Paused provider IDs, managed by **Providers shown** and each section's Show usage switch. Their usage stays out of every panel. |
| `omp_usage_enabled`         | `off` (default) or `on`. Show the accounts signed in to the omp CLI as their own provider. |
| `omp_usage_command`         | Explicit omp path. Empty = `omp` on PATH. The plugin never downloads omp. |
| `display_pill_providers`    | Comma-separated provider IDs for the optional status bar. Use `all` to show all providers. An empty value or `current` follows the selected provider. |
| `display_tab_percentage`    | **Provider tab labels** defaults to **Automatic**. Icons appear with names for two providers and usage percentages for three or more. Choose **Provider name** or **Usage percentage** to override it. |
| `display_balance`           | `amount` (default) shows account balances as the money or credits left. `bar` keeps CodexBar's percentage bar where it reports one, such as for DeepSeek. |
| `display_follow_session`    | `on` (default) or `off`. Show the provider of the agent session you have open. |
| `display_top_bar_mode`      | **Top bar usage**: `highest` (default) shows the most used limit, `rings` one ring per limit (up to two), `percentages` up to three labelled limits, `both` rings and percentages. |
| `display_status_bar_mode`   | `off` (default) keeps usage in the top bars only. `percentage` adds icon + percentage to global status; `meter` adds icon + meter without percentage; `both` adds meter + percentage. Enabled modes also appear in the phone Status drawer. Requires a Kandev host with app-status-bar slots. |
| `display_threshold_warn`    | A window at/above this % turns amber (default 75).                                                            |
| `display_threshold_high`    | A window at/above this % turns red/coral (default 90).                                                        |

Saving settings restarts the plugin, so changes take effect immediately; the
panel also has a **Refresh** button for an on-demand update.

Expand **Shared settings → Advanced** to see whether CodexBar resolved, its
version and the binary in use. Each provider's section shows its own connection
status. The editor renders inline via the host's `plugin-settings` slot.

The manifest schema remains the validation and secret-masking contract. On
hosts that also render the generic schema form, a stylesheet scoped to this
plugin's detail page hides that fallback only after the custom editor loads.
The fallback stays available if configuration/discovery cannot load or the
editor unmounts. A usage-fetch failure leaves the custom controls usable. Config
saves use the host's authenticated config API and merge edits into a fresh
masked config; the plugin does not maintain a second credential store.

When codexbar isn't working the card explains why: `missing` when no binary
could be resolved (download blocked, unsupported platform, checksum mismatch),
`not working` when one was found but wouldn't run. Both show the raw error plus
the next step to take. The same reason also appears in the hover panel, so a
blank pill explains itself without a trip to Settings.

### omp

omp is a provider with its own card, off by default. Turn it on with **Show
usage** in the **omp** section, which appears when omp is installed on the
machine running Kandev. If omp is installed but not detected, enter its path
under **Shared settings → Advanced → omp CLI path** first. Each refresh then runs `omp usage --json`.

- The card lists every account signed in to omp, whichever provider it belongs
  to, each in its own box with the provider's icon and a heading such as
  "Claude · you@example.com · Team". The top bar
  shows the highest usage among them.
- The Claude, Codex and other cards are not affected. An account signed in to
  both omp and that provider's own CLI appears on both cards.
- An account's saved resets appear below its limits, as on the Codex card, with
  when each expires. Like omp, the count includes resets that cannot be used yet.
- An account without a percentage shows its balance or what it used, or that omp
  reported no limits for it.
- The panels show omp's own names for accounts and limits. The MCP tool and the
  `session` and `overview` webhooks never do. They say "Account 1 · Claude weekly" or
  "Account 2 · Claude limit 3 · weekly", and leave out the provider's name when
  an omp extension added it.
- As for other providers, the top bar shows the provider you saved, also in a chat
  run by the omp agent. The `session` webhook reports omp for such a chat.
- The MCP tool reports exhausted quota for omp only when every account is known
  to be exhausted. It follows omp's own verdict. A spent plan that paid usage
  can continue is not exhausted.
- When omp fails, its last reading stays with its age, as for other providers.
  The MCP tool then calls it stale, not exhausted.
- `codexbar_providers` selects CodexBar's providers and does not apply to omp.

### Switching OpenCode Go accounts

#### OpenCode v2 OAuth

**Enable switching only on a trusted installation.** Every authenticated Kandev
user can see saved OAuth labels and change the active login when this option is
enabled. The selection applies to the host account store, including other clients
that share it. Running sessions may keep their previous credentials. Remote
executors with separate stores are outside its scope.

1. Connect each subscription once with `/connect` in OpenCode on the plugin
   host. Use OAuth and give each account a distinct label. The plugin host needs
   the v2 `opencode` executable on PATH and access to the same database as CodexBar.
2. In **Settings → Plugins → Provider Usage → OpenCode**, enable **Show usage**,
   set **Login source** to **OpenCode v2 OAuth** and save.
3. With two or more saved OAuth accounts, choose **Shared account** beside
   **Login source** in settings or expand **Advanced** below the quota bars
   in the top bar. With fewer accounts, both views hide the selector.
   The change takes effect on selection. Choosing another saved login switches
   back. To disable switching, restore **Automatic** and save.

![Shared OpenCode account selector with sample subscription limits](docs/screenshots/opencode-oauth.png)

The plugin reads account metadata from the local v2 credential table in read-only
mode. It uses `opencode auth switch opencode <credential-id> --standalone` for
activation, checks the active ID and refreshes the subscription quota. Account
IDs and labels appear only in the authenticated providers response. OpenCode
retains the tokens. Adding or renewing logins still uses OpenCode.

If quota is unavailable, click **Refresh**. Check for an expired OAuth session,
a separate active `opencode-go` login, `OPENCODE_API_KEY`, or a CodexBar API key
override. These can prevent the plugin from verifying the selected subscription.
The plugin leaves the quota unavailable until it can verify a fresh reading.

#### OpenCode v1 usage reporting

If OpenCode v1 updates `~/.local/share/opencode/auth.json` while a v2 credential
table still exists in SQLite, Automatic can report a different account. In the
OpenCode provider settings, set **Login source** to **OpenCode Go (auth.json)**
and save. Switch the `opencode-go` login as the same OS user running the plugin,
then click **Refresh** or wait for the next poll.

This mode uses CodexBar 0.83.0 API mode with database lookup isolated to an
empty directory. It requires a CLI quota response and discards stale readings
on failure. Remove separate CodexBar API key overrides. The auth.json option only affects usage reporting.

### Copilot authorization

Copilot CLI sign-in and CodexBar authorization are separate. An installed Copilot
CLI does not prove that CodexBar can read usage.

If Copilot needs authorization, expand **GitHub Copilot** in the plugin settings.
Use the command in that section. The command targets the effective CLI, including
a managed executable outside PATH. The plugin checks command support through
read-only CLI help. Older or unsupported CLIs show upgrade instructions.

For a supported installation on PATH, the command is:

```sh
codexbar config login --provider copilot
```

1. Run the displayed command on the machine that runs Kandev.
2. Use the same operating-system user and CodexBar environment as Kandev, including `CODEXBAR_CONFIG` or `XDG_CONFIG_HOME` overrides.
3. Complete GitHub's device authorization.
4. Click **Refresh usage**.

The plugin confirms recovery from returned usage. It does not start authorization
during background polling. Service, network, and unsupported-source errors retain
their diagnostics. No plugin reinstall is necessary after authorization.

See the [CodexBar device-login documentation](https://github.com/steipete/CodexBar/blob/v0.83.0/docs/cli-configuration.md#copilot-device-login).

### Cursor setup and data

![Cursor usage details showing Total, Auto and API percentage used and extra spend](docs/screenshots/cursor-details-light.png)

This panel preview uses synthetic data; a narrower allowance can be exhausted
while Total Usage remains available. See the
[phone view and capture notes](docs/screenshots/README.md#cursor-details).

Leave `codexbar_providers` empty (Cursor is included), or include `cursor` in
your allowlist. The Cursor panel always preserves the CLI's Total, Auto and API
windows when available. Its compact pill uses Total Usage; a narrower exhausted
API allowance is shown as "Limit reached" in the panel.

**Daily Usage** shows today's reported usage cost in USD, from midnight UTC
through the latest refresh, in both the provider panel and phone Status drawer.
It sums Cursor's paginated dashboard events, preferring `chargedCents` (which
already includes Cursor fees), or `tokenUsage.totalCents` plus `cursorTokenFee`
when the charged amount is absent. Reported plan-covered costs are included;
this is not necessarily an additional bill. The label explicitly says **Today · UTC**.
Selected-team requests filter to that team and your member ID. Missing costs,
failed or incomplete history, and unavailable member identity show **Not reported**;
an explicitly empty day shows **$0.00**. Fetches are limited to 2,000 events and
five seconds, and yesterday's cached amount is hidden after midnight UTC.
The existing refresh interval also applies to Daily Usage.

If you belong to multiple Cursor teams, expand **Cursor** in
Settings → Plugins → Provider Usage, choose a **Team** by name and click
**Save team**. **Reload teams** refreshes the list from your signed-in account.
Teams with the same name include their IDs to distinguish them. The panel
shows the selected team's name and ID. The plugin checks the session's team
memberships, requests that team's spending data, and selects your member row.
A failed team lookup reports an error; it never falls back to CodexBar's
unscoped quota or to the first team in the list.

Account usage can succeed while authentication for the selected team lookup
fails. This error does not prove that Cursor Desktop is signed out. The error
details distinguish encrypted storage, denied access, rejected sessions, and
unavailable teams where the evidence permits.

If team enumeration fails, choose **Account usage (automatic)** and click
**Save team** to use account-wide usage. If the request fails before the saved
selection returns, use **Save account usage (automatic)**. Both actions explicitly
change the saved scope. The plugin does not change the selection after an error.

With a team selected, included requests use that member's reported request
count and the selected team's per-seat allowance. Extra Usage shows your
spending and personal limit for that team. Auto/API quotas and reset dates are
included only when Cursor's summary identifies the same team; otherwise those
fields remain unreported. An unavailable allowance never becomes a 0% reading.
Choose **Account usage (automatic)** for the default account usage. Team changes
save separately and refresh usage immediately; other settings and credentials
are preserved. The choice survives restarts and plugin upgrades. Existing
`cursor_team_id` values are migrated automatically, without selecting the first
team in the list. A missing team stays visibly unavailable until you choose
another team or account usage.

Detailed data is fetched on the background poll and **Refresh**, then shared by
the top-bar panel, status-bar panel and phone Status drawer. Authentication is
resolved on the machine running the plugin, in this order:

1. **Cursor · Session cookie** in Kandev's plugin settings, if supplied.
2. Cursor's manual cookie in the resolved CodexBar configuration:
   `CODEXBAR_CONFIG`, an absolute `XDG_CONFIG_HOME/codexbar/config.json`,
   `~/.config/codexbar/config.json`, or the existing legacy
   `~/.codexbar/config.json`. An explicit `cookieSource: "off"` disables
   automatic details; an empty/invalid manual cookie does not select another
   account.
3. Cursor Agent CLI's explicit `CURSOR_AUTH_TOKEN`, when inherited by the
   plugin process.
4. Cursor Desktop's local `User/globalStorage/state.vscdb`: under
   `~/Library/Application Support/Cursor` on macOS, `$XDG_CONFIG_HOME/Cursor`
   (default `~/.config/Cursor`) on Linux, or `%APPDATA%\Cursor` on Windows.
5. The session saved by `agent login`: when **Cursor · Agent CLI Keychain** is
   enabled, the `cursor-access-token` item for account `cursor-user` in macOS
   login Keychain;
   `$XDG_CONFIG_HOME/cursor/auth.json` (default `~/.config/cursor/auth.json`)
   on Linux, or `%APPDATA%\Cursor\auth.json` on Windows. A macOS Agent
   configured with `AGENT_CLI_CREDENTIAL_STORE=file` uses
   `~/.cursor/auth.json`.

With both automatic local sessions available, the plugin tries Desktop first.
Agent CLI remains a fallback after session rejection, with the existing account
identity checks. Explicit cookie and token overrides remain authoritative.

Encrypted macOS Desktop tokens require **Cursor · Desktop Safe Storage**.
Save this setting before you reload teams. This setting permits read-only access
to the `Cursor Safe Storage` service in Keychain. The plugin tries the `Cursor Key`
account, then the legacy `Cursor` account only if the first item is absent.
Denied or unavailable access stops the lookup. The plugin disables interaction
before the lookup and limits each helper to five seconds.
Background reads never prompt. A locked, denied, or unavailable Keychain produces
an actionable error. Use **Cursor · Session cookie** as an alternative, or
explicitly save **Account usage (automatic)** to retain available CodexBar usage.

**Cursor · Agent CLI Keychain** controls the separate `cursor-access-token`
credential. Its existing opt-in access policy remains unchanged. It does not
decrypt Desktop tokens. Plain Desktop JWTs and Linux/Windows Agent auth files
remain automatic. Encrypted Desktop storage on other platforms reports an
unsupported-storage error.

For a remote host, sign into `cursor.com` in your browser, open DevTools →
Network, select a dashboard request and copy its **Cookie** request header into
**Cursor · Session cookie**. Save and refresh. Existing CodexBar manual cookies
are reused, so no duplicate configuration is needed. Credentials stay in the
backend and are never sent to the plugin UI. The account identity is checked
before combining dashboard data with CodexBar's quota.

The plugin reads local Cursor sessions without modifying their database,
credential file or Keychain item, and it never reads the Agent CLI refresh
token. Keep Cursor Desktop or Agent CLI signed in; run `agent login` again or
renew a manually supplied cookie when it expires. A setup/authentication
problem appears beneath the available Cursor quota.

Cursor account types expose different fields. Enterprise request allowances
remain the Total Usage metric, with Auto/API percentages added separately when
reported. Personal on-demand spend takes precedence over a team aggregate,
including a reported personal zero. Shared allowances/spend are labelled as
team data. Dollar values from the dashboard are converted from cents once.

Sources: [OpenUsage's Cursor integration](https://github.com/robinebers/openusage/blob/main/docs/providers/cursor.md)
and [CodexBar's Cursor provider](https://github.com/steipete/CodexBar/blob/v0.83.0/docs/cursor.md).
The integration uses `/api/usage-summary`, `/api/usage`,
and `DashboardService/GetCurrentPeriodUsage`. Failed
optional endpoints do not discard working provider data.
Explicit team selection uses `/api/dashboard/teams`, `/api/dashboard/team`
and `/api/dashboard/get-team-spend`, following the
[Cursor Usage extension's team requests](https://github.com/YossiSaadi/cursor-usage-vscode-extension/blob/master/src/api.ts)
and the [per-seat quota mapping in cursor-usage-mcp](https://github.com/udah1/cursor-usage-mcp/blob/master/src/usage.ts).
It does not assume that the account summary or RPC accepts a team query parameter.

## Layout

- `manifest.yaml` — usage, discovery, account and team selection, and CLI maintenance
  webhooks, the UI bundle, the `api_read: ["sessions"]` capability (to resolve
  the current session's agent → provider server-side), persistent plugin state
  for the selected Cursor team, and the validation/secret-masking schema.
  Every webhook sets `access: authenticated`: when Kandev authentication is on,
  callers must be signed in. Scripts can use a Kandev personal access token.
- `server/` — Go backend half (`pluginsdk.Plugin`), spawned by kandev over the
  gRPC plugin contract. Runs a background poller that shells out to codexbar
  and supplements it with Cursor's dashboard and Augment's Analytics API.
  Usage webhooks share the cached snapshot; discovery scans local connections
  without waiting for that poll.
- `ui/bundle.js` — hand-written, no-build ES module using the shared host React
  instance and `host.ui` components, plus inlined real brand-mark SVGs
  (monochrome). It registers shared and compatibility chat top-bar, plugin
  settings, and opt-in global status-right components, and only renders backend payloads.

## Develop

Use Go 1.26.0 and Node 24. The Go dependency is the public
`github.com/kdlbs/kandev/pluginsdk v0.11.0`, with no local replacement. The SDK
has its own version, independent of this plugin and the host. Its published
`sdk-release.json` declares minimum Kandev `0.111.0` and API versions `[1, 2]`;
this plugin retains API v1 and declares that SDK-wide minimum host.

The hand-written `ui/bundle.js` has no npm dependencies or build step. The Node
tests use built-in modules. There is no frontend SDK package or lockfile to
migrate, and no separate frontend typecheck command.

Compilation and tests work in a standalone checkout without Kandev sources:

```sh
go mod download
go mod tidy
git diff --exit-code -- go.mod go.sum
make sdk-check
make check-format vet test build
```

`make sdk-check` runs the installed-dependency compatibility checker:

```sh
go run github.com/kdlbs/kandev/pluginsdk/cmd/kandev-sdk-check@v0.11.0 \
  --manifest manifest.yaml
```

Keep SDK pins exact and upgrade deliberately. Install the selected public
version, regenerate `go.sum`, read its SDK release record, update the manifest
minimum if necessary, and rerun compatibility, tests, packaging, and a smoke
test on the declared minimum host before committing an upgrade. If a future
frontend adopts the SDK, pin `@kdlbs/plugin-sdk` exactly to the shared SDK
version, commit the generated lockfile, and pass its installed path to the
checker as `--frontend-sdk node_modules/@kdlbs/plugin-sdk`.

Packaging separately requires backend-owned `plugin-pack`. `.kandev-tools-ref`
pins its source; it is not the plugin's SDK dependency. The default tooling
location is ignored `.build/kandev-tools`. Prepare it only for packaging:

```sh
git clone --filter=blob:none --no-checkout \
  https://github.com/kdlbs/kandev.git .build/kandev-tools
git -C .build/kandev-tools sparse-checkout set apps/backend pluginsdk
TOOLS_REF="$(cat .kandev-tools-ref)"
git -C .build/kandev-tools fetch origin "$TOOLS_REF"
git -C .build/kandev-tools checkout --detach "$TOOLS_REF"
make verify-package-host
make verify-package
```

Both `apps/backend` and root `pluginsdk` are required by the tooling's module.
`plugin-pack` runs inside that backend module so its dependencies remain
separate from this plugin's `go.sum`. To use another checkout of the pinned
revision, pass `KANDEV_TOOLS=/absolute/path/to/kandev` to the package targets.
CI keeps this tooling checkout in package/release jobs; the test job installs
only public dependencies. SDK compilation is checkout-free; packaging still
needs that explicit tooling source.

For a disposable built-package check, follow
[`test/host-smoke/README.md`](test/host-smoke/README.md). Older Button fallback
coverage remains useful as a UI contract test, but this SDK build requires
Kandev 0.111.0 or later.

Install the tarball via **Settings → Plugins → Install plugin → Upload**.
For filesystem sideloading, copy the archive directly into the running host's
`$KANDEV_HOME_DIR/plugins` directory (normally `~/.kandev/plugins`), then click
**Settings → Plugins → Sync** in your authenticated browser. Merely copying
the archive or restarting Kandev does not activate it. Use an archive containing
the target platform's binary; `make package-host` on Linux cannot run on a Mac.

The equivalent HTTP install, when the instance's authentication is disabled, is:

```sh
curl -F package=@kandev-provider-usage-0.32.0.tar.gz \
  http://localhost:8080/api/plugins/install
```

Authenticated instances require a valid Kandev session or personal access token
for this endpoint; the signed-in Upload/Sync flow supplies that authentication.
Keep the installed version's directory and config intact when upgrading so
the host can preserve credentials and the selected Cursor team.

## Release

In **Actions → release**, run the workflow from `main` and choose a
patch, minor, or major bump. The workflow serializes releases and checks the
tag, manifest, Makefile and built package versions. It runs format, vet, test
and package checks before it commits metadata or pushes a tag. Pushed tags run
the same checks before the workflow publishes the archive and `checksums.txt`
as a GitHub Release, which the Kandev marketplace resolves. The checksum file
includes the archive's SHA-256 alongside its internal file hashes.
