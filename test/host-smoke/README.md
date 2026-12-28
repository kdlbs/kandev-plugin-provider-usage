# Built-package host smoke

Use this procedure after `make build` and `make verify-package-host`. Install
the archive into an isolated Kandev host profile and test the installed bundle
in a browser. Do not use a personal Kandev profile, database, credential, or
provider account.

## Local checks

Run the focused provider UI tests and packaging checks from the plugin root:

```sh
node --test test/bundle.test.mjs test/topbar.test.mjs
make check-format vet test verify-package-host
```

Use the packaging-only checkout at the immutable revision in
`.kandev-tools-ref`; the Makefile runs `plugin-pack` from its backend module.
Prepare that checkout as described in the root README. Go compilation and tests
resolve the public SDK without this tooling checkout. Set `NODE` to the selected Node executable if it is not on `PATH`, and
use a task-owned `TMPDIR` for disposable builds.

## Authentication recovery fixture

`auth-recovery.mjs` renders the real bundle with React and a synthetic host API.
It covers Copilot authorization guidance and Cursor selected-team recovery on
desktop and phone viewports. It checks keyboard focus, explicit scope changes,
44px action controls, and document width. It does not access provider accounts
or exercise native macOS Keychain access.

Install the browser dependencies into the ignored build directory:

```sh
npm install --prefix .build/browser-tools --no-save --package-lock=false \
  esbuild@0.25.12 react@19.2.3 react-dom@19.2.3 @playwright/test@1.61.1
.build/browser-tools/node_modules/.bin/playwright install chromium
node test/host-smoke/auth-recovery.mjs
```

The script writes screenshots and a JSON result to `.build/auth-recovery/`.
`BROWSER_DEPS_DIR` selects another dependency directory. `PLUGIN_UI_BUNDLE`
selects a bundle from an extracted package. The phone viewport uses Chromium
touch emulation at 390 × 844 CSS pixels. It is not a physical-device test.

## Provider panel fixture

`provider-panel.mjs` renders the real bundle with React and synthetic provider data.
It checks that provider tabs expand the panel, wrap only on narrow screens, reorder by drag and keyboard, and keep a row height of at least 44 px on touch.
It also checks Antigravity branding, Copilot credit counts, the allowance setting, and the Status drawer.
The desktop viewport uses Chromium at 1280 × 900 CSS pixels.
The phone viewport uses Chromium touch emulation at 390 × 844 CSS pixels.

Run the fixture after the browser dependency installation:

```sh
node test/host-smoke/provider-panel.mjs
```

The script writes screenshots and a JSON result to `.build/provider-panel/`.
It does not access live provider accounts or a personal Kandev profile.

## Disposable host and fixtures

Build and verify the host-platform archive, then upload that exact archive in
**Settings → Plugins → Install plugin → Upload**. Use a disposable host with its
own `HOME`, `KANDEV_HOME_DIR`, data directory, database, ports, and temporary
directory. Keep the archive and host version in the test record. Verify
`/health` reports the tested host version and verify the installed plugin
version before opening the browser.

Configure the plugin for these fixtures:

| Setting | Value |
| --- | --- |
| `codexbar_command` | Absolute path to `test/host-smoke/fake-codexbar.sh` |
| `codexbar_providers` | `all` |
| `display_pill_providers` | `all` |
| `display_status_bar_mode` | `both` |
| Cursor auth cookie | Synthetic value for the fake account only |
| Cursor team | `30677937` (`Provider Usage smoke team`) |

The fake CodexBar command reads only `usage.json`, accepts CodexBar's
`--provider` filter, and makes no account, credential, or network requests. It
returns a deliberately long Codex percentage so the toolbar's text containment
can be checked. The Cursor dashboard fixture
`fake-cursor-dashboard.py` is an HTTPS CONNECT proxy which accepts only
`cursor.com:443` and `api2.cursor.sh:443`. Configure the disposable host to
trust its task-local test CA and route its proxy through that fixture. The
fixture returns fake user `42424242`, two synthetic teams, fake usage/spend,
and one controlled usage event. Its JSONL log omits cookies and authorization
headers. Never route real provider credentials through this fixture.

Start the fixture from the repository root with task-local certificate and
log files. The leaf certificate must trust the task-local CA and include both
Cursor hostnames as DNS SANs. Do not commit certificate or key files.

```sh
# Choose one unused, task-owned path and use the same value in both terminals.
SMOKE_ROOT=/var/tmp/kpu-provider-usage-smoke
mkdir -p "$SMOKE_ROOT/fake-cursor" "$SMOKE_ROOT/profile" "$SMOKE_ROOT/home" "$SMOKE_ROOT/tmp"
openssl req -x509 -newkey rsa:2048 -nodes \
  -keyout "$SMOKE_ROOT/fake-cursor/ca.key" \
  -out "$SMOKE_ROOT/fake-cursor/ca.pem" -days 2 \
  -subj '/CN=Provider Usage disposable test CA' \
  -addext 'basicConstraints=critical,CA:TRUE' \
  -addext 'keyUsage=critical,keyCertSign,cRLSign'
openssl req -new -newkey rsa:2048 -nodes \
  -keyout "$SMOKE_ROOT/fake-cursor/server.key" \
  -out "$SMOKE_ROOT/fake-cursor/server.csr" -subj '/CN=cursor.com'
printf '%s\n' \
  'subjectAltName=DNS:cursor.com,DNS:api2.cursor.sh' \
  'extendedKeyUsage=serverAuth' \
  > "$SMOKE_ROOT/fake-cursor/server.ext"
openssl x509 -req -in "$SMOKE_ROOT/fake-cursor/server.csr" \
  -CA "$SMOKE_ROOT/fake-cursor/ca.pem" \
  -CAkey "$SMOKE_ROOT/fake-cursor/ca.key" -CAcreateserial \
  -out "$SMOKE_ROOT/fake-cursor/server.crt" -days 2 -sha256 \
  -extfile "$SMOKE_ROOT/fake-cursor/server.ext"
printf '%s\n' default > "$SMOKE_ROOT/fake-cursor/mode"
python3 test/host-smoke/fake-cursor-dashboard.py \
  --bind 127.0.0.1 --port 43972 \
  --cert "$SMOKE_ROOT/fake-cursor/server.crt" \
  --key "$SMOKE_ROOT/fake-cursor/server.key" \
  --mode-file "$SMOKE_ROOT/fake-cursor/mode" \
  --log "$SMOKE_ROOT/fake-cursor/requests.jsonl"
```

In a second terminal, run the released host with only task-owned profile paths
and the fake HTTPS proxy. `KANDEV_BIN` must point to the tested runtime binary.

```sh
SMOKE_ROOT=/var/tmp/kpu-provider-usage-smoke
KANDEV_BIN=/path/to/the/tested/kandev
env HOME="$SMOKE_ROOT/home" \
  KANDEV_HOME_DIR="$SMOKE_ROOT/profile" \
  TMPDIR="$SMOKE_ROOT/tmp" \
  HTTPS_PROXY=http://127.0.0.1:43972 \
  SSL_CERT_FILE="$SMOKE_ROOT/fake-cursor/ca.pem" \
  "$KANDEV_BIN" run --headless --port 43971 --verbose
```

The fixture rejects CONNECT requests for every host except the two Cursor
dashboard hosts above, so external provider traffic cannot reach a real
account. Verify the host's `/health` version and the uploaded package before
the browser smoke.

The mode file accepts `default`, `daily-503`, `excessive-events`,
`mismatch-team`, and `mismatch-user`. Change it between explicit **Refresh
usage** actions. The optional daily-spend request must remain bounded to page
1, page size 100, the selected team, and the current fake user. A failed,
oversized, or mismatched response must leave the quota visible and show daily
spend as unreported. The selected team must show only the current fake user's
spend, not another synthetic member's spend. Check the daily amount expires at
00:00 UTC and is not presented as today's amount after midnight.

## Browser coverage

Use desktop Chromium and a phone-sized browser context with a coarse pointer,
touch enabled, and a 390 × 844 CSS-pixel viewport. Use one E2E worker. Record
the browser version and whether the phone context is emulated; do not describe
emulation as a physical-device test.

Check all of these on the actual installed archive:

- The main top bar and a task session's `chat-top-bar` each register one
  trigger. The Action host renders the host Action; the supported older host
  renders the legacy Button fallback. The localized label is registered from
  plugin-local English and pt-PT resources, with a safe English fallback when
  host i18n is absent.
- On the Action host, the trigger fits host-owned geometry, has a 44px minimum
  touch target in the mobile Plugins menu, and contains the long metric without
  page or toolbar horizontal overflow. Keyboard focus opens the existing rich
  panel; Space closes it and Enter opens it. Touch activation opens the same
  panel. The Action has an empty tooltip so it does not duplicate that panel.
- The rich panel retains provider order, selected-provider state, thresholds,
  reset details, and Codex reserve/deficit values. Verify provider absent,
  loading, error, and long-value states.
- Select the fake Cursor team. Verify selected-team quota and daily-spend copy
  in the top bar, settings details, and host Status drawer; exercise the
  optional daily-spend failure modes and UTC-midnight expiry above.
- Disable the plugin in **Settings → Plugins**. Its Action and contributed
  metric disappear. Re-enable it and verify exactly one Action returns.
- Enable the host app Status bar and check the existing `app-status-bar-right`
  multi-provider strip and phone Status drawer. These remain read-only rich
  status surfaces; they are not migrated into Actions.

## Historical release validation record

Stable-host validation has been completed against the released Kandev `v0.97.0`
runtime, tag commit
`e43881c7555372897b57ec51c705f1e05da43c40`. The published Linux x64 full
runtime archive was checked against its release checksum, reports `v0.97.0`
from `--version`, and reports `v0.97.0` from `/health`. That release is 194
commits after the plugin's immutable SDK/API source pin
`570600439036e81f8e9e1c63f15c4abce8a6c846`; it contains the Action API but is
not an exact-pin runtime test. The SDK source pin and existing minimum-host
compatibility policy remain unchanged.

The v0.97.0 smoke used desktop Chromium 154.0.8037.97 and Chromium emulation
at 390 × 844 CSS pixels with touch and coarse-pointer enabled. The latter is
not a physical handset test. The older-host Button fallback was separately
checked on the released `v0.96.0` runtime. Exact PR head/base, runtime asset
and installed plugin archive digests, commands, CI results, and remaining
limits are recorded in the validation notes on PR #30. The stable-host
validation condition is satisfied for that recorded head and package; the PR
remains a draft pending an explicit merge instruction.


## Public SDK migration

Builds using public SDK v0.11.0 declare minimum host 0.111.0, as required by the
published SDK release record. The earlier host checks above apply to the
previous local-SDK build, not to the migrated package. Run the migrated package
on released Kandev 0.111.0 or later. See
[`docs/sdk-migration-validation.md`](../../docs/sdk-migration-validation.md)
for the migration's commands, package evidence, and coverage limits.


### Automated public SDK smoke

Install the built package into released Kandev 0.111.0 in a disposable profile,
configure the fake CodexBar fixture above, and enable the plugin. With browser
dependencies installed as described above, run:

```sh
SMOKE_BASE_URL=http://127.0.0.1:43981 node test/host-smoke/sdk-migration.mjs
```

The test checks the reported minimum host, backend webhooks and validation,
Host state writes, installed desktop top bar, custom settings on desktop and
390 × 844 touch emulation, and disable/re-enable with a page reload. It stores
its JSON result and screenshots under `.build/sdk-migration/`. It marks
first-run onboarding complete in the test browser's local storage.

For the declared agent tool, start a mock task agent on the disposable host,
then use that task's agentctl MCP endpoint (not the global host MCP endpoint):

```sh
SMOKE_MCP_URL=http://127.0.0.1:PORT/mcp python3 test/host-smoke/sdk-mcp.py
```

This checks MCP initialize, plugin tool discovery, successful structured
serialization, and rejection of caller-selected workspace arguments. It stores
`.build/sdk-migration/mcp-result.json`. Use the pinned packaging source's
`cmd/mock-agent` with the released host's `KANDEV_MOCK_AGENT=only` setting for
this synthetic local test. It does not require a real model or provider account.
