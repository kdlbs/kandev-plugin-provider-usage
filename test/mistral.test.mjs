import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

function bundleSource() {
  return readFileSync(new URL("../ui/bundle.js", import.meta.url), "utf8");
}

// Loads the bundle in a sandbox and exposes the helpers under test.
function loadHelpers() {
  const sandbox = {
    window: { registerKandevPlugin() {} },
    Date,
    Math,
    String,
    isFinite,
  };
  vm.runInNewContext(
    bundleSource() +
      "\nwindow.__mistralTest = {" +
      " providerLabel: typeof providerLabel === 'function' ? providerLabel : null," +
      " providerIconSpec: typeof providerIconSpec === 'function' ? providerIconSpec : null," +
      " settingsConnection: typeof settingsConnection === 'function' ? settingsConnection : null," +
      " cleanWindow: typeof cleanWindow === 'function' ? cleanWindow : null," +
      " providerWindows: typeof providerWindows === 'function' ? providerWindows : null," +
      " settingsProviderEnabled, applySettingsChanges," +
      " };",
    sandbox,
  );
  return sandbox.window.__mistralTest;
}

// Minimal JSX stand-in: elements are plain objects we can walk.
function h(tag, props, ...children) {
  return { tag, props: props || {}, children: children.flat(Infinity).filter((c) => c !== null && c !== undefined && c !== false) };
}

function textOf(node) {
  if (node === null || node === undefined || node === false) return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  return textOf(node.children || []);
}

const helpers = loadHelpers();

test("the card keeps the Mistral name that CodexBar users already see", () => {
  assert.equal(helpers.providerLabel("mistral"), "Mistral");
});

test("mistral has a brand monogram icon", () => {
  const spec = helpers.providerIconSpec("mistral");
  assert.ok(spec, "icon spec exists");
  assert.equal(spec.mono, "Mv");
  assert.match(spec.bg, /^#[0-9a-f]{6}$/i);
});

test("connected mistral reading shows Connected with the plan", () => {
  const connection = helpers.settingsConnection(
    { provider: "mistral", via: "configuration" },
    { provider: "mistral", plan: "vibe-pro", source: "billing", windows: [] },
    null,
    true,
    false,
    {},
  );
  assert.equal(connection.label, "Connected");
  assert.equal(connection.tone, "good");
});

test("expired Vibe login renders Sign-in needed with a vibe login hint", () => {
  const connection = helpers.settingsConnection(
    { provider: "mistral", via: "cli" },
    null,
    { code: "not_configured", message: "Vibe login expired; re-login required (`vibe login`)" },
    true,
    false,
    { mistral_vibe_enabled: "on" },
  );
  assert.equal(connection.label, "Sign-in needed");
  assert.equal(connection.tone, "warning");
  assert.match(connection.hint, /vibe login/);
  assert.doesNotMatch(connection.hint + connection.summary, /sk-test-token-value/);
});

test("billing failure renders Unavailable, distinct from sign-in states", () => {
  const connection = helpers.settingsConnection(
    { provider: "mistral", via: "cli" },
    null,
    { code: "provider_unavailable", message: "mistral: /v1/billing/budget: HTTP 500" },
    true,
    false,
    {},
  );
  assert.equal(connection.label, "Unavailable");
  assert.equal(connection.tone, "warning");
});

test("mistral scoped windows carry a visible separate-allowance marker", () => {
  const tree = helpers.cleanWindow(
    h,
    { label: "API", utilization_pct: 10, scoped: true, detail: "10.00 of 100.00 EUR · PAYG on" },
    70,
    90,
    "",
    false,
    true,
  );
  assert.match(textOf(tree), /separate allowance/i);
});

test("scoped windows without the mistral marker flag carry no note", () => {
  const tree = helpers.cleanWindow(
    h,
    { label: "Team", utilization_pct: 10, scoped: true },
    70,
    90,
    "",
    false,
    false,
  );
  assert.doesNotMatch(textOf(tree), /separate allowance/i);
});

test("unscoped windows carry no separate-allowance marker", () => {
  const tree = helpers.cleanWindow(
    h,
    { label: "Vibe Code", utilization_pct: 37.5, scoped: false },
    70,
    90,
    "",
    false,
  );
  assert.doesNotMatch(textOf(tree), /separate allowance/i);
});

test("providerWindows renders Vibe Code and API as separate rows", () => {
  const rows = helpers.providerWindows(
    h,
    {
      provider: "mistral",
      windows: [
        { label: "Vibe Code", utilization_pct: 37.5, reset_at: "2027-01-01T00:00:00Z", detail: "15.00 of 40.00 EUR · PAYG off" },
        { label: "API", utilization_pct: 10, scoped: true, reset_at: "2027-01-01T00:00:00Z", detail: "10.00 of 100.00 EUR · PAYG on" },
      ],
    },
    70,
    90,
    null,
  );
  assert.equal(rows.length, 2);
  const all = textOf(rows);
  assert.match(all, /Vibe Code/);
  assert.match(all, /API/);
  assert.match(all, /37\.5%|38%/); // percentage rendered
  assert.match(all, /EUR/); // currency detail rendered
});

test("the Vibe login is opt-in and never edits CodexBar's provider list", () => {
  const config = { codexbar_providers: "claude" };
  assert.equal(helpers.settingsProviderEnabled(config, "mistral"), false);

  const on = helpers.applySettingsChanges(config, { mistral_vibe_enabled: "on" });
  assert.equal(helpers.settingsProviderEnabled(on, "mistral"), true);
  const resumed = helpers.applySettingsChanges({ ...on, disabled_providers: "mistral" }, { "enabled:mistral": true });
  assert.equal(resumed.codexbar_providers, "claude");

  // Without the Vibe login, Show usage adds CodexBar's provider as before.
  assert.equal(helpers.applySettingsChanges(config, { "enabled:mistral": true }).codexbar_providers, "claude,mistral");
});
